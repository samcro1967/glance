package glance

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

func configEditorWritableFile(root string, source configEditSource) bool {
	file, err := openConfigEditFile(root, source)
	if err != nil {
		return false
	}
	file.close()
	return true
}

func (editor *configEditor) openRecovery(active *application) (*configEditRecovery, error) {
	return openConfigEditorRecovery(editor.path, &active.Config)
}

func openConfigEditorRecovery(path string, c *config) (*configEditRecovery, error) {
	root, err := filepath.Abs(path)
	if err != nil {
		return nil, errConfigEditFilesystem
	}
	dir := filepath.Dir(root)
	protected := []string{dir, c.Server.AssetsPath, c.Server.PersonalState.Path}
	return openConfigEditRecovery(c.Server.ConfigInspector.Editor.Recovery, protected...)
}

func (editor *configEditor) initialize(active *application) {
	editor.initialized = false
	if editor.blocked || !active.Config.Server.ConfigInspector.Editor.Enabled ||
		active.Config.Server.Proxied && len(active.trustedProxyPrefixes) == 0 {
		return
	}
	recovery, err := editor.openRecovery(active)
	if err != nil {
		return
	}
	defer recovery.close()
	record, err := recovery.read(configEditPending)
	if err != nil || recovery.checkShadow() != nil {
		editor.blocked = true
		return
	}
	if record != nil {
		editor.initialized = editor.reconcile(active, recovery)
		return
	}
	_, err = recovery.read(configEditPrevious)
	editor.initialized = err == nil
}

func (editor *configEditor) reconcile(active *application, recovery *configEditRecovery) bool {
	state := active.configInspector.Load()
	document, err := readConfigEditDocument(editor.path)
	if err == nil && state != nil && state.Revision != "" && !state.Rejected && state.digest == configEditorSourceDigest(document.parsed) {
		inputs, err := freezeConfigEditInputs(document)
		if err == nil {
			compiled, err := inputs.compile("", nil)
			if err == nil && compiled.config.editSemanticDigest == active.Config.editSemanticDigest {
				outcome, err := recovery.reconcile(inputs)
				if err == nil {
					slog.Info("Configuration editor recovery reconciled", "image", outcome)
					return true
				}
				if outcome == "partial" {
					slog.Warn("Configuration editor recovery found a verified partial transaction; restore or complete it under the coordination lock")
				}
			}
		}
	}
	editor.blocked = true
	slog.Warn("Configuration editor recovery requires operator review")
	return false
}

func (editor *configEditor) commit(active *application, request *http.Request, candidate *configEditCandidate, revision, id string) (int, configEditorStatus) {
	status := configEditorStatus{ID: id, Outcome: "rejected"}
	authorize := func() int {
		app, session, _, _, denied := editor.access(request, true)
		if denied == 0 && !app.canUseConfigEditorPrivilege(session, candidate.privilege) {
			return http.StatusForbidden
		}
		return denied
	}
	if candidate.privilege != 0 {
		if denied := authorize(); denied != 0 {
			return denied, status
		}
	}
	recovery, err := editor.openRecovery(active)
	if err != nil {
		if errors.Is(err, errConfigEditConflict) {
			status.Outcome = "conflict"
			return http.StatusConflict, status
		}
		return http.StatusServiceUnavailable, status
	}
	defer recovery.close()
	if request.Context().Err() != nil {
		return http.StatusRequestTimeout, status
	}
	if !candidate.hasChanges() {
		if !candidate.inputs.sourcesCurrent(configEditSource{}) {
			status.Outcome = "conflict"
			return http.StatusConflict, status
		}
		status.Outcome, status.Revision = "no-change", revision
		return http.StatusOK, status
	}

	generation := editor.generation
	prepared, err := generation.prepare(candidate.compiled.config, active.configDiagnostics, active.profilingDiagnostics, true)
	if err != nil {
		return http.StatusUnprocessableEntity, status
	}
	defer prepared.discard()
	next := prepared.runtime.app
	next.acceptInspectorSource(candidate.compiled.source, nil)
	nextState := next.configInspector.Load()
	if nextState == nil || nextState.Revision == "" || nextState.Unavailable {
		return http.StatusUnprocessableEntity, status
	}
	if request.Context().Err() != nil {
		return http.StatusRequestTimeout, status
	}
	if denied := authorize(); denied != 0 {
		return denied, status
	}
	if !editor.ready(active) || !candidate.matchesAccepted(active, revision) {
		status.Outcome = "conflict"
		return http.StatusConflict, status
	}
	deniedAtRename := 0
	record, err := persistConfigEdit(recovery, id, candidate, func() error {
		if err := request.Context().Err(); err != nil {
			deniedAtRename = http.StatusRequestTimeout
			return err
		}
		if denied := authorize(); denied != 0 {
			deniedAtRename = denied
			return errConfigEditConflict
		}
		if !editor.ready(active) || !recovery.current() {
			return errConfigEditConflict
		}
		return nil
	})
	switch {
	case deniedAtRename != 0 && !errors.Is(err, errConfigEditUncertain):
		return deniedAtRename, status
	case errors.Is(err, errConfigEditConflict):
		status.Outcome = "conflict"
		return http.StatusConflict, status
	case errors.Is(err, errConfigEditPersistedInactive):
		editor.blocked, editor.holdObservation, editor.persistedDigest = true, true, nextState.digest
		if len(candidate.changes) != 0 {
			editor.persistedDigest = ""
		}
		status.Outcome = "persisted-inactive"
		return http.StatusServiceUnavailable, status
	case errors.Is(err, errConfigEditUncertain):
		editor.blocked, editor.holdObservation, editor.persistedDigest = true, true, ""
		status.Outcome = "uncertain"
		return http.StatusServiceUnavailable, status
	case err != nil:
		return http.StatusServiceUnavailable, status
	}

	previous, err := generation.publish(editor.server, prepared)
	if err != nil {
		editor.blocked, editor.holdObservation, editor.persistedDigest = true, true, nextState.digest
		if len(candidate.changes) != 0 {
			editor.persistedDigest = ""
		}
		status.Outcome = "persisted-inactive"
		return http.StatusServiceUnavailable, status
	}
	editor.published = func(observed *parsedYAMLConfig) bool {
		return nextState.digest == configEditorSourceDigest(observed) && candidate.sourcesPersisted()
	}
	now := time.Now()
	if next.configDiagnostics != nil {
		next.configDiagnostics.recordReloadAttempt(now)
		next.configDiagnostics.recordReloadAccepted(now)
	}
	generation.completeReload(previous)
	if err := recovery.finish(record, true); err != nil {
		editor.blocked, editor.holdObservation, editor.persistedDigest = true, true, nextState.digest
		status.Outcome, status.Revision = "uncertain", nextState.Revision
		return http.StatusServiceUnavailable, status
	}
	status.Outcome, status.Revision = "activated", nextState.Revision
	return http.StatusOK, status
}

// Before starting a runtime, resolve a fully evidenced batch journal.
// A mixed source graph may be syntactically valid but canonically invalid;
// in that case read only the operator's recovery policy from bounded captured
// YAML. Nothing is written until BOTH complete images pass the existing
// canonical compiler and all changed names/identities/bytes are verified.
func recoverConfigEditStartup(path string, parsed *parsedYAMLConfig, configuration *config) (*parsedYAMLConfig, *config, error, bool) {
	if configuration != nil && !configuration.Server.ConfigInspector.Editor.Enabled {
		return nil, nil, nil, false
	}
	if parsed == nil || configuration == nil && !bytes.Contains(parsed.Contents, []byte("config-inspector")) {
		return nil, nil, nil, false
	}
	// On invalid startup the editor policy still belongs to the operator's
	// configuration, not to an HTTP request. Decode only the needed settings.
	if configuration == nil {
		document, err := readConfigEditDocument(path)
		if err != nil {
			return nil, nil, nil, false
		}
		inputs, err := freezeConfigEditInputs(document)
		if err != nil {
			return nil, nil, nil, false
		}
		expanded, err := expandConfigVariables(document.parsed, configVariableReads{
			maxExpandedBytes: configInspectorMaxYAMLBytes,
			lookupEnv:        func(name string) (string, bool) { v, ok := inputs.env[name]; return v, ok },
			readFile: func(name string) ([]byte, error) {
				v, ok := inputs.variables[name]
				if !ok {
					return nil, errConfigEditInputs
				}
				return v, nil
			},
		})
		if err != nil {
			return nil, nil, nil, false
		}
		var policy struct {
			Server struct {
				ConfigInspector struct {
					Enabled bool                 `yaml:"enabled"`
					Editor  configEditorSettings `yaml:"editor"`
				} `yaml:"config-inspector"`
				AssetsPath    string `yaml:"assets-path"`
				PersonalState struct {
					Path string `yaml:"path"`
				} `yaml:"personal-state"`
			} `yaml:"server"`
		}
		if yaml.Unmarshal(expanded.Contents, &policy) != nil || !policy.Server.ConfigInspector.Enabled || !policy.Server.ConfigInspector.Editor.Enabled || policy.Server.ConfigInspector.Editor.Coordination != "cooperative" {
			return nil, nil, nil, false
		}
		configuration = &config{}
		configuration.Server.ConfigInspector.Enabled = true
		configuration.Server.ConfigInspector.Editor = policy.Server.ConfigInspector.Editor
		configuration.Server.AssetsPath = policy.Server.AssetsPath
		configuration.Server.PersonalState.Path = policy.Server.PersonalState.Path
	}
	fail := func() (*parsedYAMLConfig, *config, error, bool) {
		return nil, nil, errConfigEditStartupRecovery, true
	}
	recovery, err := openConfigEditorRecovery(path, configuration)
	if err != nil {
		// A valid YAML image can still be a mixture of a batch's preimages
		// and postimages. Without the configured lock and journal, startup
		// has no evidence that it can activate the image.
		return fail()
	}
	defer recovery.close()
	record, err := recovery.read(configEditPending)
	if err != nil || recovery.checkShadow() != nil || !recovery.current() {
		return fail()
	}
	if record == nil || !record.batch() {
		// The first startup read happened before acquiring the lock. A
		// cooperating writer may have completed its batch in the meantime.
		fresh, err := parseYAMLIncludesWithSources(path)
		if err != nil {
			return nil, nil, err, true
		}
		captured, candidate, err := compileRuntimeConfig(path, fresh)
		if err == nil && (!recovery.current() || candidate.Server.ConfigInspector.Editor.Enabled &&
			candidate.Server.ConfigInspector.Editor.Recovery != configuration.Server.ConfigInspector.Editor.Recovery) {
			return fail()
		}
		return captured, candidate, err, true
	}
	document, err := readConfigEditDocument(path)
	if err != nil {
		return fail()
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		return fail()
	}
	outcome, err := recovery.reconcileBatchImages(inputs, record, true)
	if err != nil {
		return fail()
	}
	captured, err := readInspectorIncludes(path)
	if err != nil {
		return fail()
	}
	compiled, err := newConfigFromParsedYAML(captured)
	wantGraph, wantSemantic := record.BeforeGraph, *record.BeforeSemantic
	if outcome == "postimage" {
		wantGraph, wantSemantic = record.AfterGraph, *record.AfterSemantic
	}
	if err != nil || len(configValidationIssues(compiled)) != 0 || configEditorSourceDigest(captured) != wantGraph || compiled.editSemanticDigest != wantSemantic {
		return fail()
	}
	slog.Info("Configuration editor startup batch recovery reconciled", "image", outcome)
	return captured, compiled, nil, true
}
