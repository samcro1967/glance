package glance

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func configEditorHTTPFixture(t *testing.T) (*configEditor, string, string) {
	t.Helper()
	return configEditorHTTPFixtureWithContent(t, editPersistenceFixture)
}

func configEditorHTTPFixtureWithContent(t *testing.T, content string) (*configEditor, string, string) {
	t.Helper()
	root, configDir, recoveryDir := configEditDiskFixture(t)
	secret := base64.StdEncoding.EncodeToString(make([]byte, AUTH_SECRET_KEY_LENGTH))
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
auth:
  secret-key: %s
  users:
    writer: {password: synthetic-password}
    second: {password: synthetic-password}
    reader: {password: synthetic-password}
  config-inspector: {local-users: [writer, reader]}
  config-inspector-writers: {local-users: [writer, second]}
`, recoveryDir, secret) + content
	writeEditSourceFixture(t, configDir, "glance.yml", source)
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

func configEditorTestRequest(handler http.Handler, method, path, token, csrf, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "https://editor.example"+path, strings.NewReader(body))
	if token != "" {
		request.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
	}
	if method == http.MethodPost {
		request.Header.Set("Origin", "https://editor.example")
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Glance-Config-CSRF", csrf)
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

func TestConfigEditorHTTPPublishesOnceAndReplaysByOwner(t *testing.T) {
	editor, root, source := configEditorHTTPFixture(t)
	active := editor.generation.runtime.app
	parsed, err := readInspectorIncludes(root)
	if err != nil {
		t.Fatal(err)
	}
	acknowledged := make(chan struct{}, 1)
	watcherErrors := make(chan error, 8)
	stop, err := watchConfigFiles(root, parsed, func(*parsedYAMLConfig) {}, func(err error) {
		select {
		case watcherErrors <- err:
		default:
		}
	}, configWatchOptions{
		inspect: func() bool { return true }, coordinate: editor.generation.coordinate, watchStatus: editor.watching.Store,
		consume: func(observed *parsedYAMLConfig) bool {
			consumed := editor.observe(observed)
			if consumed {
				select {
				case acknowledged <- struct{}{}:
				default:
				}
			}
			return consumed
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
	if capability.Fields[0].Property != "center-vertically" || capability.Fields[0].Value != false || capability.SnapshotRevision == "" {
		t.Fatal("capability did not describe the explicit current property")
	}
	const requestID = "opaque-client-request-id"
	body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`,
		requestID, capability.Revision, capability.Fields[0].Handle)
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
		capability.Revision, capability.Fields[0].Handle)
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
	actor := editor.fingerprint("actor:"+string([]byte{byte(authMethodLocal)}), "writer")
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
			var lastPage, lastPageWidget, footerLeft, footerRight bool
			for _, field := range snapshot.Fields {
				if field.Scope == configEditorFooterScope && field.Property == configEditAppendWidget {
					footerLeft = footerLeft || field.Region == "left"
					footerRight = footerRight || field.Region == "right"
				}
				lastPage = lastPage || field.Page == tc.pages-1 && field.Property == "center-vertically"
				lastPageWidget = lastPageWidget || field.Page == tc.pages-1 && len(field.Widgets) > 0 && field.Property == "hide-header"
			}
			if !lastPage || !footerLeft || !footerRight {
				t.Fatal("large early widget lists crowded out later page settings or footer add handles")
			}
			if lastPageWidget == tc.fieldLimit {
				t.Fatal("later-page widget controls should be present in the complete fixture and omitted in the field-capped fixtures")
			}
		})
	}
}
