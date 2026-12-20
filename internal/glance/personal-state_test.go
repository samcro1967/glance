package glance

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPersonalStateStorePersistsAndIsolatesIdentities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "personal-state.json")
	store, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatalf("newPersonalStateStore() error = %v", err)
	}

	value := []byte(`[{"text":"one","checked":false}]`)
	if err := store.put("user-a", "todo", "home", value); err != nil {
		t.Fatalf("put() error = %v", err)
	}

	got, err := store.get("user-a", "todo", "home")
	if err != nil {
		t.Fatalf("get() error = %v", err)
	}
	if string(got) != string(value) {
		t.Fatalf("state = %s, want %s", got, value)
	}
	if _, err := store.get("user-b", "todo", "home"); !errors.Is(err, errPersonalStateNotFound) {
		t.Fatalf("other identity error = %v, want not found", err)
	}
	if _, err := store.get("user-a", "timer", "home"); !errors.Is(err, errPersonalStateNotFound) {
		t.Fatalf("other namespace error = %v, want not found", err)
	}

	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	if strings.Contains(string(contents), "user-a") {
		t.Fatal("personal state file exposed raw authorization identity")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if gotMode := info.Mode().Perm(); gotMode != 0o600 {
		t.Fatalf("state file mode = %o, want 600", gotMode)
	}

	reloaded, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	got, err = reloaded.get("user-a", "todo", "home")
	if err != nil {
		t.Fatalf("reloaded get() error = %v", err)
	}

	var gotCompact bytes.Buffer
	if err := json.Compact(&gotCompact, got); err != nil {
		t.Fatalf("compact reloaded state: %v", err)
	}
	var wantCompact bytes.Buffer
	if err := json.Compact(&wantCompact, value); err != nil {
		t.Fatalf("compact expected state: %v", err)
	}
	if !bytes.Equal(gotCompact.Bytes(), wantCompact.Bytes()) {
		t.Fatalf("reloaded state = %s, want %s", got, value)
	}
}

func TestPersonalStateStoreRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "personal-state.json")
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newPersonalStateStore(path); err == nil || !strings.Contains(err.Error(), "decoding personal state file") {
		t.Fatalf("error = %v, want corrupt state diagnostic", err)
	}
}

func TestPersonalStateConfigValidation(t *testing.T) {
	secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}
	absolutePath := filepath.Join(t.TempDir(), "state.json")
	pages := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets: []\n"
	auth := "auth:\n  secret-key: " + secret + "\n  users:\n    test-user:\n      password: test-password\n"

	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "requires authentication",
			yaml:    "server:\n  personal-state:\n    enabled: true\n    path: " + absolutePath + "\n" + pages,
			wantErr: "server personal-state requires authentication",
		},
		{
			name:    "requires path",
			yaml:    "server:\n  personal-state:\n    enabled: true\n" + auth + pages,
			wantErr: "server personal-state path is required when enabled",
		},
		{
			name:    "requires absolute path",
			yaml:    "server:\n  personal-state:\n    enabled: true\n    path: relative.json\n" + auth + pages,
			wantErr: "server personal-state path must be absolute",
		},
		{
			name: "valid authenticated state",
			yaml: "server:\n  personal-state:\n    enabled: true\n    path: " + absolutePath + "\n" + auth + pages,
		},
		{
			name: "disabled preserves existing behavior",
			yaml: pages,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newConfigFromYAML([]byte(tt.yaml))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("newConfigFromYAML() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestPersonalStateHandlersRequireIdentityAndRoundTrip(t *testing.T) {
	app := newAuthTestApplication(t)
	app.Config.Server.PersonalState.Enabled = true
	app.Config.Server.PersonalState.Path = filepath.Join(t.TempDir(), "state.json")
	store, err := newPersonalStateStore(app.Config.Server.PersonalState.Path)
	if err != nil {
		t.Fatal(err)
	}
	app.personalState = store

	unauthorized := httptest.NewRequest(http.MethodGet, "/api/personal-state/todo/home", nil)
	unauthorized.SetPathValue("namespace", "todo")
	unauthorized.SetPathValue("id", "home")
	unauthorizedRecorder := httptest.NewRecorder()
	app.handlePersonalStateGetRequest(unauthorizedRecorder, unauthorized)
	if unauthorizedRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want %d", unauthorizedRecorder.Code, http.StatusUnauthorized)
	}

	token := authTestSessionToken(t, app, "test-user", time.Now())
	postRequest := httptest.NewRequest(http.MethodPost, "/api/personal-state/todo/home", strings.NewReader(`[{"text":"persisted"}]`))
	postRequest.SetPathValue("namespace", "todo")
	postRequest.SetPathValue("id", "home")
	postRequest.Header.Set("If-None-Match", "*")
	postRequest.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
	postRecorder := httptest.NewRecorder()
	app.handlePersonalStatePostRequest(postRecorder, postRequest)
	if postRecorder.Code != http.StatusNoContent {
		t.Fatalf("POST status = %d, body = %s", postRecorder.Code, postRecorder.Body.String())
	}

	getRequest := httptest.NewRequest(http.MethodGet, "/api/personal-state/todo/home", nil)
	getRequest.SetPathValue("namespace", "todo")
	getRequest.SetPathValue("id", "home")
	getRequest.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
	getRecorder := httptest.NewRecorder()
	app.handlePersonalStateGetRequest(getRecorder, getRequest)
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", getRecorder.Code, getRecorder.Body.String())
	}
	if body := strings.TrimSpace(getRecorder.Body.String()); body != `[{"text":"persisted"}]` {
		t.Fatalf("GET body = %s", body)
	}
}

func TestPersonalStateKeyValidation(t *testing.T) {
	for _, tt := range []struct {
		namespace string
		id        string
		wantErr   bool
	}{
		{"todo", "default", false},
		{"timer", "important-dates", false},
		{"other", "default", true},
		{"todo", "", true},
		{"todo", "nested/id", true},
	} {
		err := validatePersonalStateKey(tt.namespace, tt.id)
		if (err != nil) != tt.wantErr {
			t.Fatalf("validatePersonalStateKey(%q, %q) error = %v", tt.namespace, tt.id, err)
		}
	}
}

func TestNewApplicationQuarantinesCorruptPersonalState(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "personal-state.json")
	if err := os.WriteFile(statePath, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}
	config, err := newConfigFromYAML([]byte(
		"server:\n" +
			"  personal-state:\n" +
			"    enabled: true\n" +
			"    path: " + statePath + "\n" +
			"auth:\n" +
			"  secret-key: " + secret + "\n" +
			"  users:\n" +
			"    test-user:\n" +
			"      password: test-password\n" +
			"pages:\n" +
			"  - name: Home\n" +
			"    columns:\n" +
			"      - size: full\n" +
			"        widgets: []\n",
	))
	if err != nil {
		t.Fatal(err)
	}
	app, err := newApplication(config)
	if err != nil {
		t.Fatalf("newApplication() error = %v", err)
	}
	if app.personalState == nil {
		t.Fatal("personal state store was not recovered")
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("active state path after recovery = %v, want not exist until first write", err)
	}
	matches, err := filepath.Glob(statePath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("quarantined files = %v, want exactly one", matches)
	}
}

func TestReleaseAnnouncementPersonalState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatal(err)
	}

	namespace := releaseAnnouncementNamespace
	id := releaseAnnouncementStateID

	for _, invalidID := range []string{"", "other", testCurrentReleaseVersion} {
		if validatePersonalStateKey(namespace, invalidID) == nil {
			t.Errorf("accepted invalid release state id %q", invalidID)
		}
	}

	if err := validatePersonalStateKey(namespace, id); err != nil {
		t.Fatal(err)
	}

	for _, invalid := range []string{
		"",
		"null",
		"123",
		"{}",
		"[]",
		`"dev"`,
		`"v1.2.3"`,
		`"v1.2.3-other.r005"`,
		strings.Repeat(" ", 129),
	} {
		if _, valid := parseReleaseAnnouncementState([]byte(invalid)); valid {
			t.Errorf("accepted invalid acknowledgment %q", invalid)
		}
		if err := store.put("alice", namespace, id, []byte(invalid)); err == nil {
			t.Errorf("persisted invalid acknowledgment %q", invalid)
		}
	}

	older := []byte(`"` + testCurrentReleaseVersion + `"`)
	newer := []byte(`"` + testNewerReleaseVersion + `"`)

	for _, value := range [][]byte{older, newer, older, newer} {
		if err := store.put("alice", namespace, id, value); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.put("bob", namespace, id, older); err != nil {
		t.Fatal(err)
	}

	reloaded, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		identity string
		expected string
	}{
		{"alice", string(newer)},
		{"bob", string(older)},
	} {
		got, err := reloaded.get(tt.identity, namespace, id)
		if err != nil || string(got) != tt.expected {
			t.Fatalf("identity %s: acknowledgment=%s err=%v", tt.identity, got, err)
		}

		entries := reloaded.data.Users[personalStateIdentityKey(tt.identity)][namespace]
		if len(entries) != 1 {
			t.Fatalf("identity %s accumulated %d release records", tt.identity, len(entries))
		}
	}

	if _, err := reloaded.get("charlie", namespace, id); !errors.Is(err, errPersonalStateNotFound) {
		t.Fatalf("unrelated identity accessed acknowledgment: %v", err)
	}
}

func TestReleaseAnnouncementPersonalStateHTTP(t *testing.T) {
	app := newAuthTestApplication(t)
	app.Version = testCurrentReleaseVersion
	app.Config.Branding.ShowWhatsNew = true
	app.Config.Server.PersonalState.Enabled = true

	store, err := newPersonalStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	app.personalState = store

	token := authTestSessionToken(t, app, "test-user", time.Now())

	request := func(method, id, body string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/personal-state/release-announcement/"+id, strings.NewReader(body))
		r.SetPathValue("namespace", releaseAnnouncementNamespace)
		r.SetPathValue("id", id)
		if authenticated {
			r.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
		}
		w := httptest.NewRecorder()
		if method == http.MethodGet {
			app.handlePersonalStateGetRequest(w, r)
		} else {
			app.handlePersonalStatePostRequest(w, r)
		}
		return w
	}

	current := `"` + testCurrentReleaseVersion + `"`
	newer := `"` + testNewerReleaseVersion + `"`

	for _, tt := range []struct {
		name          string
		method        string
		id            string
		body          string
		authenticated bool
		status        int
	}{
		{"unauthenticated read", http.MethodGet, "installed", "", false, http.StatusUnauthorized},
		{"unauthenticated write", http.MethodPost, "installed", current, false, http.StatusUnauthorized},
		{"missing acknowledgment", http.MethodGet, "installed", "", true, http.StatusNotFound},
		{"invalid read identifier", http.MethodGet, "other", "", true, http.StatusBadRequest},
		{"invalid write identifier", http.MethodPost, "other", current, true, http.StatusBadRequest},
		{"invalid JSON", http.MethodPost, "installed", "{", true, http.StatusBadRequest},
		{"invalid shape", http.MethodPost, "installed", "{}", true, http.StatusBadRequest},
		{"development version", http.MethodPost, "installed", `"dev"`, true, http.StatusBadRequest},
		{"future version", http.MethodPost, "installed", newer, true, http.StatusBadRequest},
		{"oversized payload", http.MethodPost, "installed", strings.Repeat(" ", 129), true, http.StatusRequestEntityTooLarge},
		{"installed acknowledgment", http.MethodPost, "installed", current, true, http.StatusNoContent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := request(tt.method, tt.id, tt.body, tt.authenticated)
			if w.Code != tt.status {
				t.Fatalf("status=%d want=%d body=%s", w.Code, tt.status, w.Body.String())
			}
		})
	}

	assertStored := func(expected string) {
		t.Helper()
		w := request(http.MethodGet, "installed", "", true)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != expected {
			t.Fatalf("stored acknowledgment: status=%d body=%s want=%s", w.Code, w.Body.String(), expected)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("acknowledgment response is cacheable")
		}
	}

	assertStored(current)

	app.Version = testNewerReleaseVersion
	if w := request(http.MethodPost, "installed", newer, true); w.Code != http.StatusNoContent {
		t.Fatalf("upgrade acknowledgment failed: %d", w.Code)
	}

	app.Version = testCurrentReleaseVersion
	if w := request(http.MethodPost, "installed", current, true); w.Code != http.StatusNoContent {
		t.Fatalf("rollback acknowledgment failed: %d", w.Code)
	}
	assertStored(newer)

	app.Version = "dev"
	if w := request(http.MethodPost, "installed", current, true); w.Code != http.StatusBadRequest {
		t.Fatalf("development installation accepted acknowledgment: %d", w.Code)
	}

	app.Config.Server.PersonalState.Enabled = false
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if w := request(method, "installed", current, true); w.Code != http.StatusNotFound {
			t.Fatalf("disabled personal state accepted %s: %d", method, w.Code)
		}
	}
}

func TestReleaseAnnouncementSessionEligibility(t *testing.T) {
	for _, tt := range []struct {
		name     string
		session  authenticatedSession
		expected bool
	}{
		{"anonymous", authenticatedSession{}, false},
		{"guest", authenticatedSession{
			Method:                authMethodGuest,
			AuthorizationIdentity: "guest",
		}, false},
		{"local", authenticatedSession{
			Method:                authMethodLocal,
			AuthorizationIdentity: "alice",
		}, true},
		{"OIDC", authenticatedSession{
			Method:                authMethodOIDC,
			AuthorizationIdentity: "oidc-subject",
		}, true},
		{"OIDC without identity", authenticatedSession{
			Method: authMethodOIDC,
		}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := sessionSupportsPersonalState(tt.session); got != tt.expected {
				t.Fatalf("personal state eligibility=%v want=%v", got, tt.expected)
			}
		})
	}
}

func TestTodoPersonalStateConditionalWrites(t *testing.T) {
	app := newAuthTestApplication(t)
	app.Config.Server.PersonalState.Enabled = true
	app.Config.Server.PersonalState.Path = filepath.Join(t.TempDir(), "state.json")

	store, err := newPersonalStateStore(app.Config.Server.PersonalState.Path)
	if err != nil {
		t.Fatal(err)
	}
	app.personalState = store

	token := authTestSessionToken(t, app, "test-user", time.Now())

	request := func(method, body, match, noneMatch string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/personal-state/todo/home", strings.NewReader(body))
		r.SetPathValue("namespace", "todo")
		r.SetPathValue("id", "home")
		r.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
		if match != "" {
			r.Header.Set("If-Match", match)
		}
		if noneMatch != "" {
			r.Header.Set("If-None-Match", noneMatch)
		}

		w := httptest.NewRecorder()
		if method == http.MethodGet {
			app.handlePersonalStateGetRequest(w, r)
		} else {
			app.handlePersonalStatePostRequest(w, r)
		}
		return w
	}

	checkStatus := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("status = %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}

	first := `[{"text":"Buy milk","checked":false}]`
	second := `[{"text":"Buy milk","checked":false},{"text":"Buy bread","checked":false}]`

	checkStatus(request(http.MethodGet, "", "", ""), http.StatusNotFound)
	checkStatus(request(http.MethodPost, first, "", ""), http.StatusPreconditionRequired)
	checkStatus(request(http.MethodPost, first, "", "*"), http.StatusNoContent)

	initial := request(http.MethodGet, "", "", "")
	checkStatus(initial, http.StatusOK)
	revision := initial.Header().Get("ETag")
	if revision == "" {
		t.Fatal("missing todo revision")
	}

	checkStatus(request(http.MethodPost, second, revision, ""), http.StatusNoContent)
	checkStatus(request(http.MethodPost, first, revision, ""), http.StatusPreconditionFailed)
	checkStatus(request(http.MethodPost, first, "", "*"), http.StatusPreconditionFailed)
	checkStatus(request(http.MethodPost, first, "", ""), http.StatusPreconditionRequired)
	checkStatus(request(http.MethodPost, first, "*", ""), http.StatusBadRequest)
	checkStatus(request(http.MethodPost, first, revision, "*"), http.StatusBadRequest)

	final := request(http.MethodGet, "", "", "")
	checkStatus(final, http.StatusOK)
	if final.Body.String() != second {
		t.Fatalf("stale request overwrote current tasks: %s", final.Body.String())
	}
	if final.Header().Get("ETag") == revision {
		t.Fatal("revision did not change after update")
	}
}

func TestTodoPersonalStateConcurrentConditionalWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatal(err)
	}

	original := json.RawMessage(`[{"text":"Original","checked":true}]`)
	if err := store.put("user-a", "todo", "home", original); err != nil {
		t.Fatal(err)
	}

	revision := personalStateETag(original)
	condition := &personalStateWriteCondition{revision: revision}
	start := make(chan struct{})
	results := make(chan error, 2)

	for _, value := range []json.RawMessage{
		json.RawMessage(`[{"text":"Original","checked":true},{"text":"A","checked":false}]`),
		json.RawMessage(`[{"text":"Original","checked":true},{"text":"B","checked":false}]`),
	} {
		go func(value json.RawMessage) {
			<-start
			results <- store.putConditional("user-a", "todo", "home", value, condition)
		}(value)
	}

	close(start)
	successes, conflicts := 0, 0
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			successes++
		case errors.Is(err, errPersonalStateConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}

	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes = %d, conflicts = %d", successes, conflicts)
	}

	stored, err := store.get("user-a", "todo", "home")
	if err != nil {
		t.Fatal(err)
	}
	if personalStateETag(stored) == revision {
		t.Fatal("successful write did not change state")
	}

	reloaded, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := reloaded.get("user-a", "todo", "home")
	if err != nil {
		t.Fatal(err)
	}
	if personalStateETag(stored) != personalStateETag(persisted) {
		t.Fatal("revision changed after store reload")
	}

	if err := reloaded.putConditional("user-b", "todo", "home", original, condition); !errors.Is(err, errPersonalStateConflict) {
		t.Fatalf("revision was incorrectly accepted for another identity: %v", err)
	}
}
