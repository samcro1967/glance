package glance

import (
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"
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
	root, err := filepath.Abs(editor.path)
	if err != nil {
		return nil, errConfigEditFilesystem
	}
	dir := filepath.Dir(root)
	protected := []string{dir, active.Config.Server.AssetsPath, active.Config.Server.PersonalState.Path}
	return openConfigEditRecovery(active.Config.Server.ConfigInspector.Editor.Recovery, protected...)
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
			}
		}
	}
	editor.blocked = true
	slog.Warn("Configuration editor recovery requires operator review")
	return false
}

func (editor *configEditor) commit(active *application, request *http.Request, candidate *configEditCandidate, revision, id string) (int, configEditorStatus) {
	status := configEditorStatus{ID: id, Outcome: "rejected"}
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
	if candidate.post == nil {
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
	if _, _, _, _, denied := editor.access(request, true); denied != 0 {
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
		if _, _, _, _, denied := editor.access(request, true); denied != 0 {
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
		status.Outcome = "persisted-inactive"
		return http.StatusServiceUnavailable, status
	case errors.Is(err, errConfigEditUncertain):
		editor.blocked, editor.holdObservation = true, true
		status.Outcome = "uncertain"
		return http.StatusServiceUnavailable, status
	case err != nil:
		return http.StatusServiceUnavailable, status
	}

	previous, err := generation.publish(editor.server, prepared)
	if err != nil {
		editor.blocked, editor.holdObservation, editor.persistedDigest = true, true, nextState.digest
		status.Outcome = "persisted-inactive"
		return http.StatusServiceUnavailable, status
	}
	editor.published = func(observed *parsedYAMLConfig) bool {
		return nextState.digest == configEditorSourceDigest(observed) && candidate.inputs.sourcesCurrent(candidate.persisted)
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
