package glance

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var editorHTTPFixturePasswordHash = newTestFixturePasswordHash("synthetic-password")

func configEditorHTTPFixture(t *testing.T) (*configEditor, string, string) {
	t.Helper()
	return configEditorHTTPFixtureWithContent(t, editPersistenceFixture)
}

func configEditorHTTPFixtureWithContent(t *testing.T, content string, additional ...map[string]string) (*configEditor, string, string) {
	t.Helper()
	return configEditorHTTPFixturePolicy(t, content, false, additional...)
}

func configEditorHTTPFixturePolicy(t *testing.T, content string, restrictedTemplates bool, additional ...map[string]string) (*configEditor, string, string) {
	t.Helper()
	return configEditorHTTPFixtureWithSourceTransform(t, content, restrictedTemplates, nil, additional...)
}

func configEditorHTTPFixtureWithSourceTransform(t *testing.T, content string, restrictedTemplates bool, transform func(string) string, additional ...map[string]string) (*configEditor, string, string) {
	t.Helper()
	root, configDir, recoveryDir := configEditDiskFixture(t)
	secret := base64.StdEncoding.EncodeToString(make([]byte, AUTH_SECRET_KEY_LENGTH))
	passwordHash := editorHTTPFixturePasswordHash(t)
	source := fmt.Sprintf(`
server:
  host: 127.0.0.1
  port: 0
  config-inspector:
    enabled: true
    editor:
      enabled: true
      origin: https://editor.example
      recovery-directory: %s
      coordination: cooperative
      restricted-templates: %t
auth:
  secret-key: %s
  users:
    writer: {password-hash: %q}
    second: {password-hash: %q}
    reader: {password-hash: %q}
  config-inspector: {local-users: [writer, reader]}
  config-inspector-writers: {local-users: [writer, second]}
`, recoveryDir, restrictedTemplates, secret, passwordHash, passwordHash, passwordHash) + content
	if transform != nil {
		source = transform(source)
	}
	writeEditSourceFixture(t, configDir, "glance.yml", source)
	for _, files := range additional {
		for name, image := range files {
			writeEditSourceFixture(t, configDir, name, image)
		}
	}
	parsed, configuration, err := readStartupConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	active, err := newApplication(configuration)
	if err != nil {
		t.Fatal(err)
	}
	active.acceptInspectorSource(parsed, nil)
	generation := &runtimeGeneration{config: &active.Config}
	editor := newConfigEditor(root, generation)
	active.configEditor = editor
	generation.runtime = active.newRuntime()
	server, err := newProcessServer("127.0.0.1", 0, generation.runtime.handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.listener.Close() })
	t.Cleanup(func() { generation.runtime.stop() })
	server.setActiveApplication(active)
	editor.server = server
	editor.initialize(active)
	editor.watching.Store(true)
	return editor, root, source
}

func editorTestCookie(t *testing.T, editor *configEditor, username string, now time.Time) string {
	t.Helper()
	token, err := generateSessionTokenV4(authMethodLocal, username, username, "local:"+username,
		editor.generation.runtime.app.authSecretKey, now)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestProjectAnnouncementEditorActivation(t *testing.T) {
	editor, root, baseline := configEditorHTTPFixtureWithContent(t,
		"branding:\n  hide-footer: false # keep comment\n"+projectTestPage)
	handler := editor.server.handler
	token := editorTestCookie(t, editor, "writer", time.Now())
	cache := editor.generation.runtime.app.projectAnnouncements
	cache.next = time.Now().Add(time.Hour)
	for index, operation := range []struct {
		payload string
		enabled bool
	}{
		{`"value":false`, false}, {`"value":true`, true}, {`"reset":true`, true},
	} {
		snapshot := configEditorTestRequest(handler, http.MethodGet, configInspectorPath+"/snapshot", token, "", "")
		if snapshot.Code != http.StatusOK || !strings.Contains(snapshot.Body.String(), "show-announcements") {
			t.Fatalf("announcement option absent from inspector: %d", snapshot.Code)
		}
		capability := requestTestEditorCapability(t, handler, token)
		var field configEditorField
		for _, item := range capability.Fields {
			if item.Property == "branding.show-announcements" {
				field = item
				break
			}
		}
		if field.Handle == "" || field.Kind != "boolean" {
			t.Fatal("missing writable announcement option")
		}
		body := fmt.Sprintf(`{"requestId":"announcement-setting-%d","baseRevision":%q,"operations":[{"handle":%q,%s}]}`,
			index, capability.Revision, field.Handle, operation.payload)
		response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", token, capability.CSRF, body)
		var result configEditorStatus
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Outcome != "activated" {
			t.Fatalf("configuration editor did not activate setting change: %d %s", response.Code, response.Body.String())
		}
		active := editor.generation.runtime.app
		if active.Config.Branding.ShowAnnouncements != operation.enabled || active.projectAnnouncements != cache {
			t.Fatal("activation changed the effective setting or lost the shared cache")
		}
		expected := http.StatusNotFound
		if operation.enabled {
			expected = http.StatusOK
		}
		if got := configEditorTestRequest(handler, http.MethodGet, "/api/project-announcements", token, "", ""); got.Code != expected {
			t.Fatalf("announcement API after activation: %d, expected %d", got.Code, expected)
		}
	}
	if source, err := os.ReadFile(root); err != nil || string(source) != baseline {
		t.Fatalf("reset did not restore exact source bytes: %v", err)
	}
}

func configEditorTestRequest(handler http.Handler, method, path, token, csrf, body string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "https://editor.example"+path, strings.NewReader(body))
	if token != "" {
		request.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
	}
	if method == http.MethodPost {
		request.Header.Set("Origin", "https://editor.example")
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Glance-Config-CSRF", csrf)
	}
	for i := 0; i < len(headers); i += 2 {
		request.Header.Add(headers[i], headers[i+1])
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func requestTestEditorCapability(t *testing.T, handler http.Handler, token string) configEditorCapability {
	t.Helper()
	response := configEditorTestRequest(handler, http.MethodGet, configEditorPath, token, "", "")
	var capability configEditorCapability
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &capability) != nil || len(capability.Fields) == 0 {
		t.Fatalf("unexpected editor capability: %d", response.Code)
	}
	return capability
}

// Resolve the exact direct page field, independent of capability ordering.
// Optional parent mappings can introduce global and nested controls before it.
func requireTestEditorPageField(t *testing.T, capability configEditorCapability, page int, property string) configEditorField {
	t.Helper()
	var result configEditorField
	for _, field := range capability.Fields {
		if field.Page == page && field.Scope == "" && field.Region == "" && len(field.Widgets) == 0 && field.Property == property {
			if result.Handle != "" {
				t.Fatalf("duplicate page capability for %s", property)
			}
			result = field
		}
	}
	if result.Handle == "" {
		t.Fatalf("missing direct page capability for %s", property)
	}
	return result
}

func TestConfigEditorMenuAvailabilityAndWriterOnlyConfiguration(t *testing.T) {
	editor, root, source := configEditorHTTPFixture(t)
	// The compiler also accepts an inspector with only writer grants.
	writeEditSourceFixture(t, filepath.Dir(root), "glance.yml",
		strings.Replace(source, "  config-inspector: {local-users: [writer, reader]}\n", "", 1))
	if _, _, err := readStartupConfig(root); err != nil {
		t.Fatalf("writer-only config rejected: %v", err)
	}
	writeEditSourceFixture(t, filepath.Dir(root), "glance.yml", source)
	active := editor.generation.runtime.app
	now := time.Now()
	writer := editorTestCookie(t, editor, "second", now)
	reader := editorTestCookie(t, editor, "reader", now)
	handler := editor.server.handler
	for _, tc := range []struct {
		token string
		code  int
	}{{writer, 200}, {reader, 403}, {"", 401}} {
		rec := configEditorTestRequest(handler, http.MethodGet, configEditorPath+"/availability", tc.token, "", "")
		if rec.Code != tc.code {
			t.Fatalf("menu check returned %d, want %d", rec.Code, tc.code)
		}
		if tc.code == 200 {
			var got configEditorAvailability
			if json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Writable <= 1 || strings.Contains(rec.Body.String(), "csrf") {
				t.Fatal("menu check did not return the bounded summary")
			}
		}
	}
	if len(editor.contexts) != 0 {
		t.Fatal("menu checks allocated editor contexts")
	}
	if err := os.Chmod(root, 0444); err != nil {
		t.Fatal(err)
	}
	_, cached := editor.menuAvailability(active, now)
	_, expired := editor.menuAvailability(active, now.Add(configEditorAvailabilityTTL+time.Second))
	if cached.(configEditorAvailability).Writable <= 1 || expired.(configEditorAvailability).Writable != 0 {
		t.Fatal("menu eligibility did not reuse and then expire the per-revision summary")
	}
	rec := configEditorTestRequest(handler, http.MethodGet, configEditorPath, writer, "", "")
	var unavailable configEditorCapability
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &unavailable) != nil ||
		len(unavailable.Fields) != 0 || unavailable.SourceProven != cached.(configEditorAvailability).Writable {
		t.Fatal("missing source eligibility diagnostic for a read-only file")
	}
}

// Sharing presentation must not give an inspector-only session access to
// writable controls, capability handles, or the writer's valid transaction.
func TestConfigEditorSharedWorkspacePermissions(t *testing.T) {
	editor, root, original := configEditorHTTPFixture(t)
	handler := editor.server.handler
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	reader := editorTestCookie(t, editor, "reader", now)
	workspace := configInspectorPath + "/workspace?dashboard=0&page=0"
	for _, tc := range []struct {
		token    string
		writable bool
	}{{writer, true}, {reader, false}} {
		rec := configEditorTestRequest(handler, http.MethodGet, workspace, tc.token, "", "", "Sec-Fetch-Site", "same-origin")
		html := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(html, "data-config-workspace") ||
			!strings.Contains(html, "data-inspector-expand-tree") || !strings.Contains(html, "data-inspector-property-search") ||
			!strings.Contains(html, "data-inspector-divider") || !strings.Contains(html, "data-inspector-side") {
			t.Fatalf("shared workspace presentation unavailable: %d", rec.Code)
		}
		for _, marker := range []string{"data-config-editor=", "data-inspector-edit-bar", "data-inspector-review-submit"} {
			if strings.Contains(html, marker) != tc.writable {
				t.Errorf("unexpected writable marker %s for writable=%v", marker, tc.writable)
			}
		}
	}
	if rec := configEditorTestRequest(handler, http.MethodGet, configInspectorPath+"/snapshot", reader, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("read-only snapshot denied: %d", rec.Code)
	}
	for _, path := range []string{configEditorPath, configEditorPath + "/availability", configEditorPath + "/transactions/opaque-client-request-id"} {
		if rec := configEditorTestRequest(handler, http.MethodGet, path, reader, "", ""); rec.Code != http.StatusForbidden {
			t.Errorf("reader acquired editor data at %s: %d", path, rec.Code)
		}
	}
	capability := requestTestEditorCapability(t, handler, writer)
	field := requireTestEditorPageField(t, capability, 0, "center-vertically")
	body := fmt.Sprintf(`{"requestId":"opaque-client-request-id","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`, capability.Revision, field.Handle)
	if rec := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", reader, capability.CSRF, body); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only session submitted a valid writer transaction: %d", rec.Code)
	}
	if current, err := os.ReadFile(root); err != nil || string(current) != original {
		t.Fatal("reader changed the configuration")
	}
}

func TestConfigEditorHTTPPublishesOnceAndReplaysByOwner(t *testing.T) {
	editor, root, source := configEditorHTTPFixture(t)
	active := editor.generation.runtime.app
	parsed, err := readInspectorIncludes(root)
	if err != nil {
		t.Fatal(err)
	}
	acknowledged := make(chan struct{}, 1)
	watcherErrors := make(chan error, 8)
	stop, err := watchConfigFiles(root, parsed, func(*parsedYAMLConfig) error { return nil }, func(err error) {
		select {
		case watcherErrors <- err:
		default:
		}
	}, configWatchOptions{
		inspect: func() bool { return true }, coordinate: editor.generation.coordinate, watchStatus: editor.watching.Store,
		consume: func(observed *parsedYAMLConfig) (configWatchConsumption, *parsedYAMLConfig) {
			consumed, source := editor.observe(observed)
			if consumed == configWatchPublished {
				select {
				case acknowledged <- struct{}{}:
				default:
				}
			}
			return consumed, source
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stop() })
	handler := editor.server.handler
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	second := editorTestCookie(t, editor, "second", now)
	reader := editorTestCookie(t, editor, "reader", now)
	for _, check := range []struct {
		token string
		code  int
	}{{"", 401}, {reader, 403}, {second, 200}} {
		if response := configEditorTestRequest(handler, http.MethodGet, configEditorPath, check.token, "", ""); response.Code != check.code {
			t.Fatalf("unexpected capability authorization: %d, want %d", response.Code, check.code)
		}
	}
	capability := requestTestEditorCapability(t, handler, writer)
	field := requireTestEditorPageField(t, capability, 0, "center-vertically")
	if field.Kind != "boolean" || field.State != "configured" || field.Value != false || capability.SnapshotRevision == "" {
		t.Fatal("capability did not describe the explicit current property")
	}
	const requestID = "opaque-client-request-id"
	body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`,
		requestID, capability.Revision, field.Handle)
	path := configEditorPath + "/transactions"
	if response := configEditorTestRequest(handler, http.MethodPost, path, writer, "wrong", body); response.Code != 403 {
		t.Fatalf("invalid CSRF token returned %d", response.Code)
	}
	rotated := editorTestCookie(t, editor, "writer", now.Add(-time.Second))
	if response := configEditorTestRequest(handler, http.MethodPost, path, rotated, capability.CSRF, body); response.Code != 409 {
		t.Fatalf("draft survived replacement of its session cookie: %d", response.Code)
	}

	results := make([]*httptest.ResponseRecorder, 2)
	var group sync.WaitGroup
	for index := range results {
		group.Go(func() {
			results[index] = configEditorTestRequest(handler, http.MethodPost, path, writer, capability.CSRF, body)
		})
	}
	group.Wait()
	var status configEditorStatus
	if results[0].Code != 200 || results[1].Code != 200 || results[0].Body.String() != results[1].Body.String() ||
		json.Unmarshal(results[0].Body.Bytes(), &status) != nil || status.Outcome != "activated" {
		t.Fatalf("duplicate requests did not share one activated outcome: %d, %d", results[0].Code, results[1].Code)
	}
	changed := editor.generation.runtime.app
	if active == changed || !changed.Config.Pages[0].CenterVertically || status.Revision != changed.configInspector.Load().Revision {
		t.Fatal("accepted application differs from the prepared candidate")
	}
	data, err := os.ReadFile(root)
	if err != nil || string(data) != strings.Replace(source, "center-vertically: false", "center-vertically: true", 1) {
		t.Fatal("publication modified unrelated source bytes")
	}
	select {
	case <-acknowledged:
	case err := <-watcherErrors:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not acknowledge the exact published edit")
	}
	for _, check := range []struct {
		token, id string
		code      int
	}{{writer, requestID, 200}, {writer, status.ID, 200}, {second, status.ID, 404}} {
		response := configEditorTestRequest(handler, http.MethodGet, path+"/"+check.id, check.token, "", "")
		if response.Code != check.code {
			t.Fatalf("unexpected transaction lookup: %d, want %d", response.Code, check.code)
		}
	}
	tampered := strings.Replace(body, ":true", ":false", 1)
	if response := configEditorTestRequest(handler, http.MethodPost, path, writer, capability.CSRF, tampered); response.Code != 409 {
		t.Fatalf("request ID reuse with a different body returned %d", response.Code)
	}
}

func TestConfigEditorHTTPRechecksQueuedWriterGrantsAndStaleFiles(t *testing.T) {
	editor, root, source := configEditorHTTPFixture(t)
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	second := editorTestCookie(t, editor, "second", now)
	handler := editor.server.handler
	capability := requestTestEditorCapability(t, handler, writer)
	body := fmt.Sprintf(`{"requestId":"independent-request","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`,
		capability.Revision, requireTestEditorPageField(t, capability, 0, "center-vertically").Handle)
	path := configEditorPath + "/transactions"
	if err := os.WriteFile(root, []byte("# new comment\n"+source), 0o600); err != nil {
		t.Fatal(err)
	}
	if response := configEditorTestRequest(handler, http.MethodPost, path, writer, capability.CSRF, body); response.Code != 409 {
		t.Fatalf("comment-only conflict returned %d", response.Code)
	}
	revoked := strings.Replace(source, "config-inspector-writers: {local-users: [writer, second]}", "config-inspector-writers: {local-users: [second]}", 1)
	if err := os.WriteFile(root, []byte(revoked), 0o600); err != nil {
		t.Fatal(err)
	}
	parsed, configuration, err := readStartupConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	oldHandler := editor.generation.runtime.handler
	previous, err := editor.generation.reload(editor.server, configuration, nil, nil, func(active *application) {
		active.acceptInspectorSource(parsed, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	editor.generation.completeReload(previous)
	if response := configEditorTestRequest(oldHandler, http.MethodPost, path, writer, capability.CSRF, body); response.Code != 403 {
		t.Fatalf("old handler accepted a revoked writer: %d", response.Code)
	}
	_ = requestTestEditorCapability(t, handler, second)
	if response := configEditorTestRequest(handler, http.MethodGet, configInspectorPath+"/snapshot", writer, "", ""); response.Code != 200 {
		t.Fatalf("writer revocation affected the independent inspector grant: %d", response.Code)
	}
}

func TestConfigEditorHTTPStatusWhileGenerationIsLocked(t *testing.T) {
	editor, _, _ := configEditorHTTPFixture(t)
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	second := editorTestCookie(t, editor, "second", now)
	const id = "synthetic-in-progress"
	actor := editor.actorFingerprint(authenticatedSession{Method: authMethodLocal, Principal: "writer"}, "https://editor.example")
	key := configEditorRequestKey{actor, id}
	editor.results[key] = configEditorResult{
		expiry: now.Add(configEditorLifetime), code: http.StatusAccepted,
		status: configEditorStatus{ID: "server-transaction-id", Outcome: "in-progress"},
	}
	editor.generation.mu.Lock()
	defer editor.generation.mu.Unlock()
	results := make(chan int, 1)
	go func() {
		response := configEditorTestRequest(editor.server.handler, http.MethodGet, configEditorPath+"/transactions/"+id, writer, "", "")
		results <- response.Code
	}()
	select {
	case code := <-results:
		if code != http.StatusAccepted {
			t.Fatalf("unexpected status while commit owns the generation: %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("transaction polling waited for the generation coordinator")
	}
	response := configEditorTestRequest(editor.server.handler, http.MethodGet, configEditorPath+"/transactions/"+id, second, "", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("another writer received transaction status: %d", response.Code)
	}
}

func requestTestScopedCapability(t *testing.T, handler http.Handler, token, scope, base string, retain ...string) configEditorCapability {
	t.Helper()
	var headers []string
	if base != "" {
		headers = append(headers, "X-Glance-Config-Base", base)
	}
	if len(retain) != 0 {
		headers = append(headers, "X-Glance-Config-Retain", strings.Join(retain, ","))
	}
	response := configEditorTestRequest(handler, http.MethodGet, configEditorPath+"?scope="+scope, token, "", "", headers...)
	var capability configEditorCapability
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &capability) != nil || capability.Scope != scope {
		t.Fatalf("scope %s returned status %d or incorrect response", scope, response.Code)
	}
	return capability
}

func TestConfigEditorSameScopeFilesystemRefresh(t *testing.T) {
	editor, root, baseline := configEditorHTTPFixtureWithContent(t,
		"pages:\n  - name: Home\n    center-vertically: false\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n",
		map[string]string{"widgets.yml": "- type: clock\n"})
	handler := editor.server.handler
	token := editorTestCookie(t, editor, "writer", time.Now())
	included := filepath.Join(filepath.Dir(root), "widgets.yml")
	scope := "page:0:0"

	setMode := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}

	setMode(root, 0444)
	setMode(included, 0444)
	before := requestTestScopedCapability(t, handler, token, scope, "")
	if before.SourceProven == 0 || len(before.Fields) != 0 {
		t.Fatalf("expected proven but read-only properties: %d/%d", before.SourceProven, len(before.Fields))
	}

	verifyContext := func(current configEditorCapability) {
		t.Helper()
		if current.Revision != before.Revision ||
			current.SnapshotRevision != before.SnapshotRevision ||
			current.CSRF != before.CSRF ||
			!current.Expires.Equal(before.Expires) {
			t.Fatal("filesystem refresh changed the edit context")
		}
	}

	setMode(root, 0600)
	partial := requestTestScopedCapability(t, handler, token, scope, "")
	verifyContext(partial)
	field := requireTestEditorPageField(t, partial, 0, "center-vertically")

	setMode(included, 0600)
	full := requestTestScopedCapability(t, handler, token, scope, partial.Revision, field.Handle)
	verifyContext(full)
	if len(full.Fields) <= len(partial.Fields) {
		t.Fatal("restoring included-file eligibility did not expose more fields")
	}
	if requireTestEditorPageField(t, full, 0, "center-vertically").Handle != field.Handle {
		t.Fatal("refresh changed an existing property handle")
	}

	setMode(included, 0444)
	restricted := requestTestScopedCapability(t, handler, token, scope, full.Revision, field.Handle)
	verifyContext(restricted)
	if len(restricted.Fields) != len(partial.Fields) {
		t.Fatal("revoked included-file eligibility remained cached")
	}

	setMode(root, 0444)
	readOnly := requestTestScopedCapability(t, handler, token, scope, restricted.Revision, field.Handle)
	verifyContext(readOnly)
	if len(readOnly.Fields) != 0 || readOnly.SourceProven != before.SourceProven {
		t.Fatal("revoked filesystem eligibility remained cached")
	}

	body := fmt.Sprintf(`{"requestId":"revoked-filesystem-test","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`,
		readOnly.Revision, field.Handle)
	response := configEditorTestRequest(handler, http.MethodPost,
		configEditorPath+"/transactions", token, readOnly.CSRF, body)
	if response.Code < 400 {
		t.Fatalf("transaction against read-only source succeeded: %d", response.Code)
	}
	if data, err := os.ReadFile(root); err != nil || string(data) != baseline {
		t.Fatalf("filesystem refresh or rejected transaction changed source: %v", err)
	}
	if data, err := os.ReadFile(included); err != nil || string(data) != "- type: clock\n" {
		t.Fatalf("included source changed: %v", err)
	}
}

func TestConfigEditorScopedCapabilitiesRetainAndActivate(t *testing.T) {
	editor, root, source := configEditorHTTPFixtureWithContent(t, "theme:\n  light: false # preserve theme\npages:\n  - name: First\n    center-vertically: false # first\n    width: default # keep\n    columns: [{size: full}]\n  - name: Second\n    center-vertically: false # second\n    columns: [{size: full}]\ndashboards:\n  Default: [first]\n  Office: [second]\n")
	handler := editor.server.handler
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	second := editorTestCookie(t, editor, "second", now)
	reader := editorTestCookie(t, editor, "reader", now)
	first := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	field := requireTestEditorPageField(t, first, 0, "center-vertically")
	other := requireTestEditorPageField(t, first, 0, "width")
	for _, f := range first.Fields {
		if f.Scope == configEditorGlobalScope || f.Scope == configEditorFooterScope || f.Page != 0 || f.Dashboard != nil && *f.Dashboard != 0 {
			t.Fatal("page response included an unrelated context")
		}
	}
	for _, tc := range []struct {
		token, query string
		headers      []string
		code         int
	}{
		{reader, "scope=page:0:0", nil, 403},
		{writer, "scope=page:1:0", nil, 400},
		{writer, "scope=page:0:99", nil, 400},
		{writer, "scope=global&scope=page:0:0", nil, 400},
		{writer, "scope=global&unknown=x", nil, 400},
		{writer, "scope=global", []string{"X-Glance-Config-Retain", field.Handle}, 400},
		{writer, "scope=global", []string{"X-Glance-Config-Base", first.Revision, "X-Glance-Config-Retain", field.Handle + "," + field.Handle}, 400},
		{second, "scope=global", []string{"X-Glance-Config-Base", first.Revision, "X-Glance-Config-Retain", field.Handle}, 409},
	} {
		response := configEditorTestRequest(handler, http.MethodGet, configEditorPath+"?"+tc.query, tc.token, "", "", tc.headers...)
		if response.Code != tc.code {
			t.Fatalf("invalid scoped request returned %d, want %d", response.Code, tc.code)
		}
	}
	global := requestTestScopedCapability(t, handler, writer, "global", first.Revision, field.Handle)
	var theme configEditorField
	for _, f := range global.Fields {
		if f.Scope != configEditorGlobalScope && f.Scope != configEditorFooterScope {
			t.Fatal("global response included page fields")
		}
		if f.Scope == configEditorGlobalScope && f.Property == "theme.light" {
			theme = f
		}
	}
	if global.Revision != first.Revision || global.CSRF != first.CSRF || !global.Expires.Equal(first.Expires) || theme.Handle == "" || theme.File != field.File {
		t.Fatal("scope switch changed the draft identity, expiry, or file group")
	}
	actor := editor.actorFingerprint(authenticatedSession{Method: authMethodLocal, Principal: "writer"}, "https://editor.example")
	if context := editor.contexts[actor]; len(context.handles) != len(global.Fields)+1 {
		t.Fatal("context retained more than the active scope and draft")
	}
	evicted := configEditorTestRequest(handler, http.MethodGet, configEditorPath+"?scope=page:1:1", writer, "", "",
		"X-Glance-Config-Base", first.Revision, "X-Glance-Config-Retain", other.Handle)
	if evicted.Code != 409 {
		t.Fatal("an evicted handle could be retained")
	}
	// Applying an evicted handle is rejected without consuming the draft.
	evictedBody := fmt.Sprintf(`{"requestId":"evicted-handle-test","baseRevision":%q,"operations":[{"handle":%q,"value":"wide"}]}`, first.Revision, other.Handle)
	if response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, first.CSRF, evictedBody); response.Code != 422 {
		t.Fatalf("evicted handle returned %d", response.Code)
	}
	later := requestTestScopedCapability(t, handler, writer, "page:1:1", first.Revision, field.Handle, theme.Handle)
	laterField := requireTestEditorPageField(t, later, 1, "center-vertically")
	if laterField.File != field.File || later.Revision != first.Revision {
		t.Fatal("same-file group changed across dashboards")
	}
	returned := requestTestScopedCapability(t, handler, writer, "page:0:0", first.Revision, field.Handle, theme.Handle, laterField.Handle)
	if requireTestEditorPageField(t, returned, 0, "center-vertically").Handle != field.Handle {
		t.Fatal("revisiting a field changed its staged handle")
	}
	body := fmt.Sprintf(`{"requestId":"scoped-activation-test","baseRevision":%q,"confirmShared":true,"operations":[{"handle":%q,"value":true},{"handle":%q,"value":true},{"handle":%q,"value":true}]}`, first.Revision, field.Handle, theme.Handle, laterField.Handle)
	response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, first.CSRF, body)
	var result configEditorStatus
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Outcome != "activated" {
		t.Fatalf("scoped transaction failed: %d", response.Code)
	}
	active := editor.generation.runtime.app
	if !active.Config.Pages[0].CenterVertically || !active.Config.Pages[1].CenterVertically || !active.Config.Theme.Light || result.Revision != active.configInspector.Load().Revision {
		t.Fatal("the exact scoped candidate was not activated")
	}
	expected := strings.ReplaceAll(source, "center-vertically: false", "center-vertically: true")
	expected = strings.Replace(expected, "light: false", "light: true", 1)
	if data, err := os.ReadFile(root); err != nil || string(data) != expected {
		t.Fatal("scoped transaction changed unrelated bytes")
	}
	stale := configEditorTestRequest(handler, http.MethodGet, configEditorPath+"?scope=global", writer, "", "", "X-Glance-Config-Base", first.Revision)
	if stale.Code != 409 {
		t.Fatal("accepted revision did not invalidate the old scope draft")
	}
}

func TestConfigEditorCapabilityEnumerationLimits(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		pages, widgets                      int
		readOnly, selectorLimit, fieldLimit bool
	}{
		{"moderate", 15, 8, false, false, false},
		{"field bound", 40, 11, false, false, true},
		{"large", 95, 12, false, true, true},
		{"large read-only", 95, 12, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var body strings.Builder
			body.WriteString("footer-micro-widgets:\n  left: []\n  right: []\npages:\n")
			for i := 1; i <= tc.pages; i++ {
				fmt.Fprintf(&body, "  - name: Page %d\n    center-vertically: false\n    columns:\n      - size: full\n        widgets:\n", i)
				for range tc.widgets {
					body.WriteString("          - type: analog-clock\n")
				}
			}
			editor, root, _ := configEditorHTTPFixtureWithContent(t, body.String())
			if tc.readOnly {
				if err := os.Chmod(root, 0444); err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now()
			rec := configEditorTestRequest(editor.server.handler, http.MethodGet, configEditorPath,
				editorTestCookie(t, editor, "writer", start), "", "")
			elapsed := time.Since(start)
			var snapshot configEditorCapability
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snapshot) != nil {
				t.Fatalf("editor returned status %d", rec.Code)
			}
			got := snapshot.Enumeration
			t.Logf("%d pages, %d widgets: %d checked, %d source-proven, %d handles, selectorLimit=%t fieldLimit=%t, %s",
				tc.pages, tc.pages*tc.widgets, got.SelectorsChecked, snapshot.SourceProven, len(snapshot.Fields),
				got.SelectorLimit, got.FieldLimit, elapsed)
			if got.SelectorLimit != tc.selectorLimit || got.FieldLimit != tc.fieldLimit ||
				got.SelectorsChecked > configEditorMaxSelectors || len(snapshot.Fields) > configEditorMaxFields {
				t.Fatalf("unexpected enumeration metadata: %+v", got)
			}
			if tc.readOnly {
				if got.SelectorsChecked != configEditorMaxSelectors || len(snapshot.Fields) != 0 || snapshot.SourceProven == 0 {
					t.Fatal("read-only sources should still distinguish the selector bound from the filesystem restriction")
				}
				return
			}
			if tc.fieldLimit && len(snapshot.Fields) != configEditorMaxFields {
				t.Fatal("field-limit signal must correspond to a full set of handles")
			}
			var lastPageWidget, footerLeft, footerRight bool
			pageControls := make(map[int]bool)
			for _, field := range snapshot.Fields {
				if field.Scope == configEditorFooterScope && field.Property == configEditAppendWidget {
					footerLeft = footerLeft || field.Region == "left"
					footerRight = footerRight || field.Region == "right"
				}
				if field.Scope == "" && field.Region == "" && len(field.Widgets) == 0 && field.Property == "center-vertically" {
					if pageControls[field.Page] || field.State != "configured" || field.Value != false {
						t.Fatal("duplicate or incorrect direct page setting")
					}
					pageControls[field.Page] = true
				}
				lastPageWidget = lastPageWidget || field.Page == tc.pages-1 && len(field.Widgets) > 0 && field.Property == "hide-header"
			}
			if len(pageControls) != tc.pages || !footerLeft || !footerRight {
				t.Fatalf("dense settings crowded out page or footer controls: pages=%d/%d footerLeft=%t footerRight=%t", len(pageControls), tc.pages, footerLeft, footerRight)
			}
			if lastPageWidget == tc.fieldLimit {
				t.Fatal("later-page widget controls should be present in the complete fixture and omitted in the field-capped fixtures")
			}
			if tc.fieldLimit {
				writer := editorTestCookie(t, editor, "writer", start)
				scoped := requestTestScopedCapability(t, editor.server.handler, writer, fmt.Sprintf("page:0:%d", tc.pages-1), snapshot.Revision)
				if scoped.Enumeration.FieldLimit || scoped.Enumeration.SelectorLimit {
					t.Fatal("a page in the dense fixture still hit the aggregate limit")
				}
				var widget bool
				for _, field := range scoped.Fields {
					if field.Scope == configEditorGlobalScope || field.Scope == configEditorFooterScope || field.Page != tc.pages-1 {
						t.Fatal("scoped scan returned an unrelated field")
					}
					widget = widget || len(field.Widgets) > 0 && field.Property == "hide-header"
				}
				if !widget {
					t.Fatal("scoped request did not recover the missing later-page widget")
				}
				t.Logf("last page scope: %d selectors, %d handles", scoped.Enumeration.SelectorsChecked, len(scoped.Fields))
				global := requestTestScopedCapability(t, editor.server.handler, writer, "global", snapshot.Revision)
				var left, right bool
				for _, field := range global.Fields {
					left = left || field.Scope == configEditorFooterScope && field.Region == "left" && field.Property == configEditAppendWidget
					right = right || field.Scope == configEditorFooterScope && field.Region == "right" && field.Property == configEditAppendWidget
				}
				if !left || !right || global.Enumeration.FieldLimit || global.Enumeration.SelectorLimit {
					t.Fatal("global scope lost footer destinations or hit the aggregate limit")
				}
			}
		})
	}
}

func TestConfigEditorMultiFileScopedActivation(t *testing.T) {
	firstPage := "pages:\n  - name: First\n    center-vertically: false # first\n    columns: [{size: full}]\n  $include: second.yml\n"
	secondPage := "- name: Second\r\n  center-vertically: false # second\r\n  columns: [{size: full}]\r\n"
	editor, root, source := configEditorHTTPFixtureWithContent(t, firstPage, map[string]string{"second.yml": secondPage})
	handler := editor.server.handler
	writer := editorTestCookie(t, editor, "writer", time.Now())
	first := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	field := requireTestEditorPageField(t, first, 0, "center-vertically")
	later := requestTestScopedCapability(t, handler, writer, "page:0:1", first.Revision, field.Handle)
	other := requireTestEditorPageField(t, later, 1, "center-vertically")
	if field.File == other.File || len(field.Sources) != 1 || len(other.Sources) != 1 || field.Sources[0] == other.Sources[0] || later.Revision != first.Revision {
		t.Fatal("expected distinct sources in one retained draft")
	}
	body := fmt.Sprintf(`{"requestId":"multi-file-activation-test","baseRevision":%q,"operations":[{"handle":%q,"value":true},{"handle":%q,"value":true}]}`, first.Revision, field.Handle, other.Handle)
	response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, first.CSRF, body)
	var result configEditorStatus
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Outcome != "activated" {
		t.Fatalf("multi-file activation returned %d", response.Code)
	}
	active := editor.generation.runtime.app
	if !active.Config.Pages[0].CenterVertically || !active.Config.Pages[1].CenterVertically || result.Revision != active.configInspector.Load().Revision {
		t.Fatal("complete batch was not activated")
	}
	for name, image := range map[string]string{root: source, filepath.Join(filepath.Dir(root), "second.yml"): secondPage} {
		actual, err := os.ReadFile(name)
		if err != nil || string(actual) != strings.Replace(image, "center-vertically: false", "center-vertically: true", 1) {
			t.Fatal("multi-file activation changed unrelated bytes")
		}
	}
	replay := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, first.CSRF, body)
	if replay.Code != 200 || editor.generation.runtime.app != active {
		t.Fatal("replay published another generation")
	}
}

func TestConfigEditorRetiredWidgetDestinationCapabilities(t *testing.T) {
	content := "pages:\n  - name: Home\n    columns:\n      - size: small\n        widgets:\n          - type: clock\n      - size: full\n        widgets:\n          $include: widgets.yml\n"
	editor, root, _ := configEditorHTTPFixtureWithContent(t, content, map[string]string{"widgets.yml": "- type: clock\n"})
	active := editor.generation.runtime.app
	state := active.configInspector.Load()
	scope := configEditorScope{kind: "page", page: 0, dashboard: 0}
	_, fields, before, code := editor.describeFieldsForScope(active, state, scope)
	if code != http.StatusOK || before.FieldLimit || before.SelectorLimit {
		t.Fatalf("unexpected writable fixture enumeration: %d %+v", code, before)
	}
	verifyRetired := func(fields []describedConfigEditorField) {
		t.Helper()
		for _, described := range fields {
			if configEditRetiredStructure(described.field.Property) {
				t.Fatalf("retired operation %s was advertised", described.field.Property)
			}
		}
	}
	verifyRetired(fields)
	if err := os.Chmod(filepath.Join(filepath.Dir(root), "widgets.yml"), 0o444); err != nil {
		t.Fatal(err)
	}
	_, fields, after, code := editor.describeFieldsForScope(active, state, scope)
	if code != http.StatusOK || len(fields) == 0 || after.sourceProven != before.sourceProven || after.SelectorsChecked != before.SelectorsChecked {
		t.Fatalf("filesystem eligibility changed source proof: %d %+v -> %+v", code, before, after)
	}
	verifyRetired(fields)
	for _, described := range fields {
		if described.field.Column == 0 && described.field.Property == "hide-header" && len(described.field.Widgets) == 1 {
			return
		}
	}
	t.Fatal("unrelated writable widget control disappeared")
}

func TestConfigEditorReceiptCapacityAndReplay(t *testing.T) {
	editor, root, source := configEditorHTTPFixture(t)
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	second := editorTestCookie(t, editor, "second", now)
	handler := editor.server.handler
	path := configEditorPath + "/transactions"
	post := func(token string, cap configEditorCapability, id string, value bool) (string, *httptest.ResponseRecorder) {
		body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":%t}]}`,
			id, cap.Revision, requireTestEditorPageField(t, cap, 0, "center-vertically").Handle, value)
		return body, configEditorTestRequest(handler, http.MethodPost, path, token, cap.CSRF, body)
	}
	// Complete more actual edits than the previous 16-receipt ceiling.
	var first configEditorCapability
	var firstBody string
	for i := 0; i < 18; i++ {
		cap := requestTestEditorCapability(t, handler, writer)
		body, response := post(writer, cap, fmt.Sprintf("receipt-test-%06d", i), i%2 == 0)
		var status configEditorStatus
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &status) != nil || status.Outcome != "activated" {
			t.Fatalf("ordinary Apply %d did not activate: %d", i+1, response.Code)
		}
		if i == 0 {
			first, firstBody = cap, body
		}
	}
	data, err := os.ReadFile(root)
	if err != nil || string(data) != source {
		t.Fatal("paired edits did not restore the original source")
	}
	// Fill the remaining receipt slots without doing unnecessary runtime
	// work. No unexpired receipt may be evicted to accept a new transaction.
	actor := editor.actorFingerprint(authenticatedSession{Method: authMethodLocal, Principal: "writer"}, "https://editor.example")
	editor.resultsMu.Lock()
	for i := 18; i < configEditorMaxActorResults; i++ {
		editor.results[configEditorRequestKey{actor, fmt.Sprintf("capacity-test-%06d", i)}] = configEditorResult{expiry: now.Add(configEditorLifetime)}
	}
	editor.resultsMu.Unlock()
	cap := requestTestEditorCapability(t, handler, writer)
	active := editor.generation.runtime.app
	_, response := post(writer, cap, "receipt-capacity-rejected", true)
	var status configEditorStatus
	if response.Code != http.StatusTooManyRequests || json.Unmarshal(response.Body.Bytes(), &status) != nil || status.Outcome != "busy" || editor.generation.runtime.app != active {
		t.Fatal("receipt capacity did not refuse the new Apply before publication")
	}
	if data, err := os.ReadFile(root); err != nil || string(data) != source {
		t.Fatal("capacity refusal modified source")
	}
	if replay := configEditorTestRequest(handler, http.MethodPost, path, writer, first.CSRF, firstBody); replay.Code != http.StatusOK || editor.generation.runtime.app != active {
		t.Fatal("receipt capacity prevented an identical retry or activated again")
	}
	if lookup := configEditorTestRequest(handler, http.MethodGet, path+"/receipt-test-000000", writer, "", ""); lookup.Code != http.StatusOK {
		t.Fatal("receipt capacity prevented status lookup")
	}
	other := requestTestEditorCapability(t, handler, second)
	if _, response := post(second, other, "receipt-second-writer", false); response.Code != http.StatusOK {
		t.Fatal("per-writer receipt limit blocked another writer")
	}
	// The global ceiling is independent of the per-writer ceiling. Fill
	// it with synthetic receipts from distinct authenticated principals.
	editor.resultsMu.Lock()
	for i := len(editor.results); i < configEditorMaxResults; i++ {
		otherActor := editor.fingerprint("capacity-test", fmt.Sprint(i))
		editor.results[configEditorRequestKey{otherActor, "global-capacity-test"}] = configEditorResult{expiry: now.Add(configEditorLifetime)}
	}
	editor.resultsMu.Unlock()
	other = requestTestEditorCapability(t, handler, second)
	active = editor.generation.runtime.app
	if _, response := post(second, other, "receipt-global-capacity", true); response.Code != http.StatusTooManyRequests || editor.generation.runtime.app != active {
		t.Fatal("global receipt capacity did not refuse a new Apply")
	}
	if replay := configEditorTestRequest(handler, http.MethodPost, path, writer, first.CSRF, firstBody); replay.Code != http.StatusOK || editor.generation.runtime.app != active {
		t.Fatal("global receipt capacity prevented an identical retry")
	}
	// Expiration, not eviction, releases capacity. Reissue a capability
	// because the same expiry policy also applies to editing contexts.
	editor.generation.coordinate(func() { editor.prune(now.Add(2 * configEditorLifetime)) })
	cap = requestTestEditorCapability(t, handler, writer)
	if _, response := post(writer, cap, "receipt-after-expiration", true); response.Code != http.StatusOK {
		t.Fatal("expired receipts did not release capacity")
	}
}

func TestConfigEditorOIDCCallbackDashboardEntry(t *testing.T) {
	const nonce = "test-nonce"
	const email = "writer@example.test"
	login, provider, cleanup := newOIDCCallbackTestApplicationWithEmail(t, nonce, email)
	defer cleanup()

	editor, _, _ := configEditorHTTPFixture(t)
	app := editor.generation.runtime.app
	app.oidc = login.oidc
	app.Config.Auth.OIDC = login.Config.Auth.OIDC
	app.Config.Auth.ConfigInspector.OIDCUsers = []string{email}
	app.Config.Auth.ConfigInspectorWriters.OIDCUsers = []string{email}
	router := app.router()

	const base = "https://editor.example"
	callback := httptest.NewRequest(http.MethodGet, base+"/auth/oidc/callback?state=test-state&code=test-code", nil)
	callback.Header.Set("Sec-Fetch-Site", "cross-site")
	callback.AddCookie(oidcCallbackTestFlowCookie(t, app, "test-state", nonce))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, callback)
	if response.Code != http.StatusSeeOther || provider.requests != 1 {
		t.Fatalf("OIDC callback returned %d with %d token exchanges", response.Code, provider.requests)
	}
	var session *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == AUTH_SESSION_COOKIE_NAME && cookie.Value != "" {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("OIDC callback did not issue the authenticated session")
	}

	navigate := func(path, site string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, base+path, nil)
		req.AddCookie(session)
		req.Header.Set("Sec-Fetch-Site", site)
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Dest", "document")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}

	availability := configEditorTestRequest(router, http.MethodGet, configEditorPath+"/availability",
		session.Value, "", "", "Sec-Fetch-Site", "same-origin")
	var summary configEditorAvailability
	if availability.Code != http.StatusOK || json.Unmarshal(availability.Body.Bytes(), &summary) != nil ||
		summary.Writable == 0 || !summary.Expires.After(time.Now()) {
		t.Fatalf("OIDC session did not get a writable availability summary: %d", availability.Code)
	}
	dashboard := navigate(response.Header().Get("Location"), "cross-site")
	if dashboard.Code != http.StatusOK || strings.Count(dashboard.Body.String(), "data-check-config-editor") != 2 {
		t.Errorf("cross-site OIDC dashboard returned %d with %d editor markers, want 200 with both menu markers",
			dashboard.Code, strings.Count(dashboard.Body.String(), "data-check-config-editor"))
	}
	workspace := configInspectorPath + "/workspace?dashboard=0&page=0"
	for _, site := range []string{"same-origin", "none"} {
		rec := navigate(workspace, site)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-config-editor=") {
			t.Errorf("%s workspace returned %d or omitted editor controls", site, rec.Code)
		}
	}
	if rec := navigate(workspace, "cross-site"); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site inspector workspace returned %d, want 403", rec.Code)
	}
	for _, endpoint := range []struct {
		method, path string
	}{
		{http.MethodGet, configEditorPath + "/availability"},
		{http.MethodGet, configEditorPath},
		{http.MethodPost, configEditorPath + "/transactions"},
		{http.MethodGet, configEditorPath + "/transactions/00000000-0000-4000-8000-000000000001"},
	} {
		rec := configEditorTestRequest(router, endpoint.method, endpoint.path, session.Value, "", "",
			"Sec-Fetch-Site", "cross-site")
		if rec.Code != http.StatusForbidden {
			t.Errorf("cross-site %s %s returned %d, want 403", endpoint.method, endpoint.path, rec.Code)
		}
	}
}

func TestConfigEditorDashboardEntryPermissions(t *testing.T) {
	for _, tc := range []struct {
		name, user                   string
		disabled, readOnlyFilesystem bool
		inspector, editorProbe       bool
		availability                 int
	}{
		{"writer", "writer", false, false, true, true, http.StatusOK},
		{"reader", "reader", false, false, true, false, http.StatusForbidden},
		{"authenticated without a grant", "second", false, false, false, false, http.StatusForbidden},
		{"disabled editor", "writer", true, false, true, false, http.StatusNotFound},
		{"read-only configuration", "writer", false, true, true, true, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editor, root, _ := configEditorHTTPFixture(t)
			app := editor.generation.runtime.app
			app.Config.Auth.ConfigInspectorWriters.LocalUsers = []string{"writer"}
			app.Config.Server.ConfigInspector.Editor.Enabled = !tc.disabled
			if tc.readOnlyFilesystem {
				if err := os.Chmod(root, 0444); err != nil {
					t.Fatal(err)
				}
			}
			handler := editor.server.handler
			token := editorTestCookie(t, editor, tc.user, time.Now())
			dashboard := configEditorTestRequest(handler, http.MethodGet, "/home", token, "", "",
				"Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document")
			if dashboard.Code != http.StatusOK {
				t.Fatalf("dashboard returned %d", dashboard.Code)
			}
			if got := strings.Contains(dashboard.Body.String(), ">Inspect config</a>"); got != tc.inspector {
				t.Errorf("inspector visibility = %v, want %v", got, tc.inspector)
			}
			if got := strings.Contains(dashboard.Body.String(), "data-check-config-editor"); got != tc.editorProbe {
				t.Errorf("editor probe visibility = %v, want %v", got, tc.editorProbe)
			}
			availability := configEditorTestRequest(handler, http.MethodGet, configEditorPath+"/availability", token, "", "",
				"Sec-Fetch-Site", "same-origin")
			if availability.Code != tc.availability {
				t.Fatalf("availability returned %d, want %d", availability.Code, tc.availability)
			}
			if availability.Code == http.StatusOK {
				var summary configEditorAvailability
				if json.Unmarshal(availability.Body.Bytes(), &summary) != nil ||
					(summary.Writable == 0) != tc.readOnlyFilesystem {
					t.Errorf("availability returned %d writable fields", summary.Writable)
				}
			}
		})
	}
}

func TestConfigEditorDashboardMembershipScope(t *testing.T) {
	editor, root, source := configEditorHTTPFixtureWithContent(t, "pages:\n  - name: First\n    columns: [{size: full}]\n  - name: Second\n    columns: [{size: full}]\n  - name: Third\n    columns: [{size: full}]\ndashboards:\n  Default: [first, second]\n  Office: [third]\n")
	writer := editorTestCookie(t, editor, "writer", time.Now())
	capability := requestTestScopedCapability(t, editor.server.handler, writer, "page:0:0", "")
	var move, detach, attach bool
	var handle string
	for _, field := range capability.Fields {
		if field.Dashboard != nil && *field.Dashboard == 0 && field.Property == configEditAttachPage {
			attach = true
		}
		if field.Page == 0 {
			continue
		}
		if field.Page != 1 || field.Dashboard == nil || *field.Dashboard != 0 || !slices.Contains([]string{configEditPageUp, configEditPageDown, configEditDetachPage}, field.Property) {
			t.Fatalf("unrelated page field in membership scope: %s", field.Property)
		}
		if field.Property == configEditPageUp {
			move, handle = true, field.Handle
		}
		if field.Property == configEditDetachPage {
			detach = true
		}
	}
	if !move || !detach || attach {
		t.Fatal("Default must retain membership ordering/removal, but not attachment")
	}
	body := fmt.Sprintf(`{"requestId":"membership-scope-reorder","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`, capability.Revision, handle)
	response := configEditorTestRequest(editor.server.handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"outcome":"activated"`) {
		t.Fatalf("membership reorder returned %d: %s", response.Code, response.Body.String())
	}
	contents, err := os.ReadFile(root)
	if err != nil || string(contents) != strings.Replace(source, "[first, second]", "[second, first]", 1) {
		t.Fatal("membership reorder changed unexpected bytes")
	}
}

func TestConfigEditorStructuralMenuRestrictions(t *testing.T) {
	const content = "pages:\n  - name: First\n    columns:\n      - size: full\n        widgets:\n          - type: clock\n          - type: clock\n          - type: group\n            widgets:\n              - type: clock\n              - type: clock\n  - name: Second\n    columns: [{size: full}]\n  - name: Third\n    columns: [{size: full}]\ndashboards:\n  Default: [first, second]\n  Office:\n    # keep membership note\n    - third\n  Protected: [second]\n"
	editor, root, source := configEditorHTTPFixtureWithSourceTransform(t, content, false, func(source string) string {
		return strings.Replace(source, "pages:\n", "  guest:\n    enabled: true\n    dashboards:\n      Protected: [second]\npages:\n", 1)
	})
	handler := editor.server.handler
	writer := editorTestCookie(t, editor, "writer", time.Now())
	first := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	if first.DashboardRemovalBlockedByAccess {
		t.Fatal("Default should not expose a named dashboard removal restriction")
	}
	var ungroup, create bool
	for _, field := range first.Fields {
		switch field.Property {
		case configEditAttachPage, configEditRemoveDashboard, "group-siblings", "duplicate-dashboard":
			t.Fatalf("unexpected Default or obsolete capability: %s", field.Property)
		case configEditUngroup:
			ungroup = true
		case configEditCreatePage:
			create = true
		}
	}
	if !ungroup || !create {
		t.Fatal("ordinary ungrouping and Default page creation must remain available")
	}
	protected := requestTestScopedCapability(t, handler, writer, "dashboard:2", first.Revision)
	if !protected.DashboardRemovalBlockedByAccess {
		t.Fatal("missing protected dashboard removal explanation")
	}
	for _, field := range protected.Fields {
		if field.Property == configEditRemoveDashboard {
			t.Fatal("guest-referenced dashboard received a removal handle")
		}
	}
	office := requestTestScopedCapability(t, handler, writer, "page:1:2", first.Revision)
	if office.DashboardRemovalBlockedByAccess {
		t.Fatal("authorization explanation leaked into another scope")
	}
	var remove string
	var attach bool
	for _, field := range office.Fields {
		if field.Property == "duplicate-dashboard" {
			t.Fatal("named dashboard received a retired duplication handle")
		}
		if field.Property == configEditAttachPage {
			attach = true
		}
		if field.Property == configEditRemoveDashboard {
			remove = field.Handle
		}
	}
	if !attach || remove == "" {
		t.Fatalf("eligible named dashboard controls: attach=%t remove=%t", attach, remove != "")
	}
	// A hypothetical handle for the retired operation must never be accepted.
	legacy := configEditSelector{region: "widgets", widgets: []int{0}, property: "group-siblings", structure: "group-siblings"}
	fingerprint := editor.fingerprint("selector:"+first.Revision, fmt.Sprintf("%#v", legacy))
	body := fmt.Sprintf(`{"requestId":"retired-grouping-request","baseRevision":%q,"operations":[{"handle":%q,"value":"2"}]}`, first.Revision, fmt.Sprintf("%x", fingerprint))
	if response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, office.CSRF, body); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("retired grouping request returned %d", response.Code)
	}
	legacy = configEditSelector{scope: configEditDashboardScope, dashboard: "Office", dashboardID: 1, property: "duplicate-dashboard", structure: "duplicate-dashboard"}
	fingerprint = editor.fingerprint("selector:"+office.Revision, fmt.Sprintf("%#v", legacy))
	body = fmt.Sprintf(`{"requestId":"retired-dashboard-copy","baseRevision":%q,"operations":[{"handle":%q,"value":"Copy"}]}`, office.Revision, fmt.Sprintf("%x", fingerprint))
	if response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, office.CSRF, body); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("retired dashboard duplication request returned %d", response.Code)
	}
	body = fmt.Sprintf(`{"requestId":"safe-dashboard-removal","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`, office.Revision, remove)
	response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, office.CSRF, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"outcome":"activated"`) {
		t.Fatalf("dashboard removal returned %d: %s", response.Code, response.Body.String())
	}
	contents, err := os.ReadFile(root)
	if err != nil || string(contents) != strings.Replace(source, "  Office:\n    # keep membership note\n    - third\n", "    # keep membership note\n", 1) {
		t.Fatal("dashboard removal changed page definitions, guest rules or unrelated bytes")
	}
}

func TestConfigEditorNamedDashboardRemovalRestriction(t *testing.T) {
	const content = "pages:\n  - name: First\n    columns: [{size: full}]\n  - name: Second\n    columns: [{size: full}]\ndashboards:\n  Default: [first]\n  Office: [second]\n"
	editor, _, _ := configEditorHTTPFixtureWithSourceTransform(t, content, false, func(source string) string {
		return strings.Replace(source, "pages:\n", "  access:\n    dashboards:\n      Default: {users: [local:writer]}\n      Office: {users: [local:writer]}\npages:\n", 1)
	})
	handler := editor.server.handler
	writer := editorTestCookie(t, editor, "writer", time.Now())
	capability := requestTestScopedCapability(t, handler, writer, "page:1:1", "")
	if !capability.DashboardRemovalBlockedByAccess {
		t.Fatal("missing named access rule explanation")
	}
	for _, field := range capability.Fields {
		if field.Property == configEditRemoveDashboard {
			t.Fatal("named-access dashboard received a removal handle")
		}
	}
}

func TestConfigEditorIncludedSiblingReorderActivation(t *testing.T) {
	const original = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: first.yml\n          $include: second.yml\n"
	leaves := map[string]string{"first.yml": "- type: clock\n  title: First\n", "second.yml": "- type: clock\n  title: Second\n"}
	editor, root, source := configEditorHTTPFixtureWithContent(t, original, leaves)
	writer := editorTestCookie(t, editor, "writer", time.Now())
	capability := requestTestScopedCapability(t, editor.server.handler, writer, "page:0:0", "")
	var handle string
	for _, field := range capability.Fields {
		if field.Region == "widgets" && slices.Equal(field.Widgets, []int{0}) && field.Property == configEditMoveDown {
			handle = field.Handle
			break
		}
	}
	if handle == "" {
		t.Fatal("missing verified include move capability")
	}
	body := fmt.Sprintf(`{"requestId":"included-sibling-reorder","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`, capability.Revision, handle)
	response := configEditorTestRequest(editor.server.handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"outcome":"activated"`) {
		t.Fatalf("include reorder returned %d: %s", response.Code, response.Body.String())
	}
	contents, err := os.ReadFile(root)
	if err != nil || string(contents) != strings.Replace(source, "$include: first.yml\n          $include: second.yml", "$include: second.yml\n          $include: first.yml", 1) {
		t.Fatal("include reorder changed unexpected parent bytes")
	}
	for name, want := range leaves {
		contents, err := os.ReadFile(filepath.Join(filepath.Dir(root), name))
		if err != nil || string(contents) != want {
			t.Fatal("include source changed")
		}
	}
}

func TestConfigEditorIncludeRemovalActivation(t *testing.T) {
	const original = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: first.yml\n          $include: second.yml\n"
	leaves := map[string]string{"first.yml": "- type: clock\n  title: First\n", "second.yml": "- type: clock\n  title: Second\n"}
	editor, root, source := configEditorHTTPFixtureWithContent(t, original, leaves)
	writer := editorTestCookie(t, editor, "writer", time.Now())
	capability := requestTestScopedCapability(t, editor.server.handler, writer, "page:0:0", "")
	var handle string
	for _, field := range capability.Fields {
		if field.Region == "widgets" && slices.Equal(field.Widgets, []int{0}) && field.Property == configEditRemove {
			if !field.PreservesIncludes || !slices.Equal(field.Sources, []int{1}) {
				t.Fatal("removal capability does not identify the parent-only edit")
			}
			handle = field.Handle
			break
		}
	}
	if handle == "" {
		t.Fatal("missing verified include removal capability")
	}
	body := fmt.Sprintf(`{"requestId":"included-widget-removal","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`, capability.Revision, handle)
	response := configEditorTestRequest(editor.server.handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"outcome":"activated"`) {
		t.Fatalf("include removal returned %d: %s", response.Code, response.Body.String())
	}
	contents, err := os.ReadFile(root)
	if err != nil || string(contents) != strings.Replace(source, "          $include: first.yml\n", "", 1) {
		t.Fatal("unexpected parent bytes")
	}
	for name, want := range leaves {
		contents, err := os.ReadFile(filepath.Join(filepath.Dir(root), name))
		if err != nil || string(contents) != want {
			t.Fatal("included source changed")
		}
	}
}

func TestConfigEditorCommentedDashboardMembershipCapabilities(t *testing.T) {
	const content = "pages:\n  - name: First\n    columns: [{size: full}]\n  - name: Second\n    columns: [{size: full}]\n  - name: Third\n    columns: [{size: full}]\n  - name: Last\n    columns: [{size: full}]\ndashboards:\n  Default:\n    - first\n    # - disabled\n    - second # inline note\n    # keep this comment\n    - third\n    - last\n  Office: [first]\n"
	editor, _, _ := configEditorHTTPFixtureWithContent(t, content)
	writer := editorTestCookie(t, editor, "writer", time.Now())
	capability := requestTestScopedCapability(t, editor.server.handler, writer, "page:0:0", "")
	for page := range 4 {
		for _, action := range []string{configEditPageUp, configEditPageDown, configEditDetachPage} {
			want := !(page == 0 && action == configEditPageUp || page == 3 && action == configEditPageDown)
			got := slices.ContainsFunc(capability.Fields, func(field configEditorField) bool {
				return field.Page == page && field.Dashboard != nil && *field.Dashboard == 0 && field.Property == action
			})
			if got != want {
				t.Errorf("page %d action %s available = %t, want %t", page, action, got, want)
			}
		}
	}
}

func TestConfigEditorHTTPOriginIsolationAndReload(t *testing.T) {
	const secure, plain, other = "https://editor.example", "http://lan.example:8092", "https://other.example"
	editor, root, source := configEditorHTTPFixtureWithSourceTransform(t, editPersistenceFixture, false, func(source string) string {
		return strings.Replace(source, "origin: "+secure, "allow-insecure: true\n      origins: ["+secure+", "+plain+"]", 1)
	})
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	reader := editorTestCookie(t, editor, "reader", now)
	expired := editorTestCookie(t, editor, "writer", now.Add(-30*24*time.Hour))
	send := func(destination, route, auth, origin, csrf, body string) *httptest.ResponseRecorder {
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		request := httptest.NewRequest(method, destination+route, strings.NewReader(body))
		if auth != "" {
			request.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: auth})
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		if csrf != "" {
			request.Header.Set("X-Glance-Config-CSRF", csrf)
		}
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		response := httptest.NewRecorder()
		editor.server.handler.ServeHTTP(response, request)
		return response
	}
	const availability = configEditorPath + "/availability"
	const transactions = configEditorPath + "/transactions"
	for _, check := range []struct {
		destination, cookie string
		status              int
	}{
		{plain, writer, 200}, {secure, writer, 200}, {other, writer, 403},
		{plain, reader, 403}, {plain, "", 401}, {plain, expired, 401},
	} {
		if got := send(check.destination, availability, check.cookie, "", "", "").Code; got != check.status {
			t.Fatalf("%s availability = %d, want %d", check.destination, got, check.status)
		}
	}
	capabilities := func(origin string) configEditorCapability {
		t.Helper()
		response := send(origin, configEditorPath, writer, "", "", "")
		var capability configEditorCapability
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &capability) != nil || len(capability.Fields) == 0 {
			t.Fatalf("invalid capabilities at %s: %d", origin, response.Code)
		}
		return capability
	}
	httpCapability, httpsCapability := capabilities(plain), capabilities(secure)
	field := requireTestEditorPageField(t, httpCapability, 0, "center-vertically")
	body := fmt.Sprintf("{\"requestId\":\"origin-specific-draft\",\"baseRevision\":%q,\"operations\":[{\"handle\":%q,\"value\":true}]}",
		httpCapability.Revision, field.Handle)
	if httpCapability.Revision == httpsCapability.Revision || httpCapability.CSRF == httpsCapability.CSRF {
		t.Fatal("approved origins share editor authorization")
	}
	for _, check := range []struct {
		destination, origin, csrf string
		want                      int
	}{
		{plain, secure, httpCapability.CSRF, 403},
		{secure, secure, httpCapability.CSRF, 409},
		{plain, "", httpCapability.CSRF, 403},
		{plain, plain, "", 403},
		{plain, plain, "invalid-csrf", 403},
		{plain, plain, httpsCapability.CSRF, 403},
	} {
		if got := send(check.destination, transactions, writer, check.origin, check.csrf, body).Code; got != check.want {
			t.Fatalf("%s mutation from %s = %d, want %d", check.destination, check.origin, got, check.want)
		}
	}
	if current, err := os.ReadFile(root); err != nil || string(current) != source {
		t.Fatalf("rejected editor requests changed original bytes: %v", err)
	}
	if got := send(plain, transactions, writer, plain, httpCapability.CSRF, body).Code; got != 200 {
		t.Fatalf("valid HTTP writer change rejected: %d", got)
	}
	if got := send(secure, transactions+"/origin-specific-draft", writer, "", "", "").Code; got != 404 {
		t.Fatalf("HTTP receipt visible from HTTPS: %d", got)
	}
	if got := send(plain, transactions+"/origin-specific-draft", writer, "", "", "").Code; got != 200 {
		t.Fatalf("HTTP receipt unavailable at its origin: %d", got)
	}

	reload := func(candidate string) {
		t.Helper()
		if err := os.WriteFile(root, []byte(candidate), 0600); err != nil {
			t.Fatal(err)
		}
		parsed, config, err := readStartupConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		previous, err := editor.generation.reload(editor.server, config, nil, nil, func(app *application) {
			app.acceptInspectorSource(parsed, nil)
			app.configEditor = editor
		})
		if err != nil {
			t.Fatal(err)
		}
		editor.generation.completeReload(previous)
	}
	withOther := strings.Replace(source, ", "+plain+"]", ", "+plain+", "+other+"]", 1)
	reload(withOther)
	if got := send(other, availability, writer, "", "", "").Code; got != 200 {
		t.Fatalf("added origin unavailable: %d", got)
	}
	withoutHTTP := strings.Replace(withOther, ", "+plain, "", 1)
	reload(withoutHTTP)
	if got := send(plain, availability, writer, "", "", "").Code; got != 403 {
		t.Fatalf("removed origin retained availability: %d", got)
	}
	reload(strings.Replace(withoutHTTP, "allow-insecure: true", "allow-insecure: false", 1))
	if got := send(plain, transactions, writer, plain, httpCapability.CSRF, body).Code; got != 403 {
		t.Fatalf("active session replayed a receipt after HTTP opt-in was disabled: %d", got)
	}
	if got := send(secure, availability, writer, "", "", "").Code; got != 200 {
		t.Fatalf("existing HTTPS origin lost availability: %d", got)
	}
	reload(strings.Replace(source, "[writer, second]", "[second]", 1))
	if got := send(plain, availability, writer, "", "", "").Code; got != 403 {
		t.Fatalf("revoked writer retained availability: %d", got)
	}
}
