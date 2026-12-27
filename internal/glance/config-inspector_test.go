package glance

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

func inspectorTestApp(t *testing.T, path string) *application {
	t.Helper()
	parsed, c, err := readStartupConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	app, err := newApplication(c)
	if err != nil {
		t.Fatal(err)
	}
	app.acceptInspectorSource(parsed, nil)
	return app
}

func inspectorTestRequest(t *testing.T, app *application, url string, session authMethod, principal, identity string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	if principal != "" {
		display := identity
		if session == authMethodGuest {
			display = guestSessionDisplayName
		}
		token, err := generateSessionTokenV4(session, principal, display, identity, app.authSecretKey, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
	}
	rec := httptest.NewRecorder()
	app.router().ServeHTTP(rec, req)
	return rec
}

func TestConfigInspectorGrantAndSchema(t *testing.T) {
	app := inspectorTestApp(t, "../../testdata/config-inspector.yml")
	if app.configInspector.Load() == nil || app.configInspector.Load().Unavailable {
		t.Fatal("expected available snapshot from fixture")
	}
	url := configInspectorPath + "/snapshot"
	for _, test := range []struct {
		name                string
		method              authMethod
		principal, identity string
		want                int
	}{
		{"admin", authMethodLocal, "inspector-admin", "inspector-admin", 200},
		{"viewer", authMethodLocal, "inspector-viewer", "inspector-viewer", 403},
		{"guest", authMethodGuest, guestSessionPrincipal, guestSessionIdentity, 403},
		{"anonymous", authMethodLocal, "", "", 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			rec := inspectorTestRequest(t, app, url, test.method, test.principal, test.identity)
			if rec.Code != test.want || rec.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("status %d, cache policy %q", rec.Code, rec.Header().Get("Cache-Control"))
			}
		})
	}
	const issuer = "https://id.example.invalid"
	app.oidc = &oidcRuntime{issuer: issuer}
	app.Config.Auth.ConfigInspector.OIDCSubjects = []configInspectorOIDCSubject{{Issuer: issuer, Subject: "admin-subject"}}
	for _, test := range []struct {
		issuer, subject string
		want            int
	}{
		{issuer, "admin-subject", 200},
		{issuer, "other-subject", 403},
		{"https://other.example.invalid", "admin-subject", 401},
	} {
		principal, err := encodeOIDCPrincipal(test.issuer, test.subject)
		if err != nil {
			t.Fatal(err)
		}
		rec := inspectorTestRequest(t, app, url, authMethodOIDC, principal, "inspector-admin")
		if rec.Code != test.want {
			t.Fatalf("OIDC issuer/subject status %d, want %d", rec.Code, test.want)
		}
	}
	app.authorization = newAuthorizationPolicy(nil, authAccessConfig{Dashboards: map[string]authDashboardAccessConfig{
		"Default":   {Users: []string{"inspector-admin"}},
		"Workbench": {Users: []string{"inspector-admin"}, Pages: []string{"home"}},
	}}, app.dashboards)
	if rec := inspectorTestRequest(t, app, url, authMethodLocal, "inspector-admin", "inspector-admin"); rec.Code != 403 {
		t.Fatalf("page-restricted administrator got %d", rec.Code)
	}
	for _, test := range []struct {
		kind   string
		size   int
		exists func(string) bool
	}{
		{"widget", len(widgetRegistry), func(name string) bool { _, ok := widgetRegistry[name]; return ok }},
		{"micro", len(microWidgetRegistry), func(name string) bool { _, ok := microWidgetRegistry[name]; return ok }},
	} {
		seen := map[string]bool{}
		for _, descriptor := range configInspectorSchema() {
			if descriptor.Kind == test.kind {
				if !test.exists(descriptor.Type) || seen[descriptor.Type] {
					t.Fatalf("unexpected %s type %q", test.kind, descriptor.Type)
				}
				seen[descriptor.Type] = true
			}
		}
		if len(seen) != test.size {
			t.Fatalf("schema has %d %s entries, want %d", len(seen), test.kind, test.size)
		}
	}
	if !slices.ContainsFunc(configInspectorSchema(), func(s configInspectorType) bool { return s.Kind == "widget" && s.Type == "stocks" }) {
		t.Fatal("legacy widget alias missing")
	}
}

func TestConfigInspectorMenuVisibility(t *testing.T) {
	for _, tc := range []struct {
		name, username               string
		disable, noDashboard, noAuth bool
		wantLinks, wantDividers      int
	}{
		{"authorized", "inspector-admin", false, false, false, 2, 4},
		{"viewer", "inspector-viewer", false, false, false, 0, 4},
		{"disabled", "inspector-admin", true, false, false, 0, 4},
		{"public without dashboards", "", true, true, true, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := inspectorTestConfigCopy(t)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			config := string(data)
			if tc.disable {
				config = strings.Replace(config, "config-inspector:\n    enabled: true", "config-inspector:\n    enabled: false", 1)
			}
			if tc.noAuth {
				start, end := strings.Index(config, "\nauth:"), strings.Index(config, "\nwidget-defaults:")
				config = config[:start] + config[end:]
			}
			if tc.noDashboard {
				start, end := strings.Index(config, "\ndashboards:"), strings.Index(config, "\nfooter-micro-widgets:")
				config = config[:start] + config[end:]
			}
			writeInspectorFixture(t, path, config)
			app := inspectorTestApp(t, path)
			rec := inspectorTestRequest(t, app, "/home", authMethodLocal, tc.username, tc.username)
			if rec.Code != http.StatusOK {
				t.Fatalf("dashboard returned %d", rec.Code)
			}
			body := rec.Body.String()
			if got := strings.Count(body, ">Inspect config</a>"); got != tc.wantLinks {
				t.Errorf("got %d inspector links, want %d", got, tc.wantLinks)
			}
			if got := strings.Count(body, `<hr class="margin-block-8">`); got != tc.wantDividers {
				t.Errorf("got %d dividers, want %d", got, tc.wantDividers)
			}
		})
	}
}

func TestConfigInspectorOIDCEmailGrant(t *testing.T) {
	app := inspectorTestApp(t, "../../testdata/config-inspector.yml")
	const issuer = "https://id.example.invalid"
	const email = "admin@example.test"
	app.oidc = &oidcRuntime{issuer: issuer}
	app.Config.Auth.ConfigInspector.OIDCUsers = []string{"  ADMIN@Example.Test  "}
	app.Config.Auth.ConfigInspector.OIDCSubjects = []configInspectorOIDCSubject{{Issuer: issuer, Subject: "pinned"}}

	for _, tc := range []struct {
		name, issuer, subject, identity string
		allowed                         []string
		access                          map[string]authDashboardAccessConfig
		status                          int
	}{
		{name: "verified email", issuer: issuer, subject: "email-grant", identity: email, status: 200},
		{name: "different email", issuer: issuer, subject: "other", identity: "other@example.test", status: 403},
		{name: "legacy session", issuer: issuer, subject: "legacy", status: 403},
		{name: "wrong issuer", issuer: "https://other.example.invalid", subject: "email-grant", identity: email, status: 401},
		{name: "subject grant is independent", issuer: issuer, subject: "pinned", identity: "other@example.test", status: 200},
		{name: "global allowlist denies", issuer: issuer, subject: "email-grant", identity: email, allowed: []string{"other@example.test"}, status: 401},
		{
			name: "dashboard denied", issuer: issuer, subject: "email-grant", identity: email, status: 403,
			access: map[string]authDashboardAccessConfig{"Default": {Users: []string{email}}},
		},
		{
			name: "page denied", issuer: issuer, subject: "email-grant", identity: email, status: 403,
			access: map[string]authDashboardAccessConfig{
				"Default":   {Users: []string{email}},
				"Workbench": {Users: []string{email}, Pages: []string{"home"}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app.Config.Auth.OIDC.AllowedUsers = tc.allowed
			app.authorization = newAuthorizationPolicy(nil, authAccessConfig{Dashboards: tc.access}, app.dashboards)
			principal, err := encodeOIDCPrincipal(tc.issuer, tc.subject)
			if err != nil {
				t.Fatal(err)
			}
			var token string
			if tc.identity == "" {
				// A legacy display label may look just like a granted email.
				token, err = generateSessionTokenV3(authMethodOIDC, principal, email, app.authSecretKey, time.Now())
			} else {
				token, err = generateSessionTokenV4(authMethodOIDC, principal, email, tc.identity, app.authSecretKey, time.Now())
			}
			if err != nil {
				t.Fatal(err)
			}
			checkInspectorOIDCRequests(t, app, &http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token}, tc.status)
		})
	}
}

func checkInspectorOIDCRequests(t *testing.T, app *application, cookie *http.Cookie, want int) {
	t.Helper()
	router := app.router()
	request := func(route string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, route := range []string{"/workspace", "/snapshot"} {
		if rec := request(configInspectorPath + route); rec.Code != want {
			t.Errorf("%s returned %d, want %d", route, rec.Code, want)
		}
	}
	rec := request("/home")
	if want != http.StatusUnauthorized && rec.Code != http.StatusOK {
		t.Fatalf("dashboard returned %d", rec.Code)
	}
	if shown := strings.Contains(rec.Body.String(), ">Inspect config</a>"); shown != (want == http.StatusOK) {
		t.Errorf("inspector menu visible = %t with expected endpoint status %d", shown, want)
	}
}

func TestConfigInspectorOIDCEmailClaims(t *testing.T) {
	const nonce = "test-nonce"
	for _, tc := range []struct {
		name, email string
		verified    bool
		status      int
	}{
		{"verified email", " ADMIN@Example.Test ", true, 200},
		{"unverified email", "admin@example.test", false, 403},
		{"missing email", "", false, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login, _, cleanup := newOIDCCallbackTestApplicationWithIdentity(t, nonce, tc.email, tc.verified)
			defer cleanup()
			req := httptest.NewRequest(http.MethodGet,
				"https://glance.example.test/glance/auth/oidc/callback?state=test-state&code=test-code", nil)
			req.AddCookie(oidcCallbackTestFlowCookie(t, login, "test-state", nonce))
			rec := httptest.NewRecorder()
			login.handleOIDCCallbackRequest(rec, req)
			for _, cookie := range rec.Result().Cookies() {
				if cookie.Name == AUTH_SESSION_COOKIE_NAME && cookie.Value != "" {
					app := inspectorTestApp(t, "../../testdata/config-inspector.yml")
					app.authSecretKey = login.authSecretKey
					app.oidc = login.oidc
					// Exercise the inspector check without the fixture's guest policy
					// rejecting email-less OIDC sessions at the session boundary.
					app.authorization = newAuthorizationPolicy(nil, authAccessConfig{}, app.dashboards)
					app.Config.Auth.ConfigInspector.OIDCUsers = []string{"admin@example.test"}
					checkInspectorOIDCRequests(t, app, cookie, tc.status)
					return
				}
			}
			t.Fatalf("OIDC callback returned %d without a session", rec.Code)
		})
	}
}

func TestConfigInspectorInvalidConfig(t *testing.T) {
	for _, test := range []struct{ source, message string }{
		{"server:\n  config-inspector:\n    enabled: true\n", "explicit inspector or writer grant"},
		{"auth:\n  config-inspector:\n    local-users: [missing]\n", "configured local users"},
		{"auth:\n  config-inspector:\n    oidc-subjects: [{issuer: 'https://invalid.example', subject: example}]\n", "configured issuer"},
	} {
		_, err := newConfigFromYAML([]byte(test.source + "pages: [{name: Home, columns: [{size: full}]}]\n"))
		if err == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("want %q, got %v", test.message, err)
		}
	}
}

func TestConfigInspectorInvalidGrantEntries(t *testing.T) {
	const base = "pages: [{name: Home, columns: [{size: full}]}]\nauth:\n" +
		"  secret-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==\n" +
		"  users: {admin: {password: fixture-password}}\n"
	const oidc = "  oidc: {issuer: 'https://id.example.test', client-id: fixture, client-secret: fixture}\n"
	const subject = "{issuer: 'https://id.example.test', subject: fixture}"
	for _, tc := range []struct{ provider, grant, message string }{
		{"", "local-users: ['']", "must name configured local users"},
		{"", "local-users: [admin, admin]", "local-users contains a duplicate"},
		{"", "oidc-users: [admin@example.test]", "requires a configured OIDC provider"},
		{oidc, "oidc-users: ['  ']", "entries must not be empty"},
		{oidc, "oidc-users: [' ADMIN@example.test ', admin@example.test]", "oidc-users contains a duplicate"},
		{oidc, "oidc-subjects: [{issuer: 'https://id.example.test', subject: ' '}]", "nonempty subject"},
		{oidc, "oidc-subjects: [" + subject + ", " + subject + "]", "oidc-subjects contains a duplicate"},
	} {
		t.Run(tc.grant, func(t *testing.T) {
			_, err := newConfigFromYAML([]byte(base + tc.provider + "  config-inspector:\n    " + tc.grant + "\n"))
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("want %q, got %v", tc.message, err)
			}
		})
	}
}

func TestConfigInspectorHTTPBoundary(t *testing.T) {
	app := inspectorTestApp(t, "../../testdata/config-inspector.yml")
	app.Config.Server.BaseURL = "/glance"
	app.Config.Server.Proxied = true
	app.trustedProxyPrefixes = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	token, err := generateSessionTokenV4(authMethodLocal, "inspector-admin", "inspector-admin", "inspector-admin", app.authSecretKey, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	router := app.router()
	request := func(method, route, session, site string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, route, nil)
		req.RemoteAddr = "127.0.0.1:10000"
		req.Header.Set("X-Forwarded-Proto", "https")
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		req.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: session})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	workspace := configInspectorPath + "/workspace"
	snapshot := configInspectorPath + "/snapshot"
	rec := request(http.MethodGet, workspace, token, "same-origin")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "/glance"+snapshot) ||
		!strings.Contains(rec.Body.String(), "/glance/static/") || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("workspace response status %d, base URL or response protection missing", rec.Code)
	}
	for _, check := range []struct{ query, want string }{
		{"", "/glance/"},
		{"?dashboard=0&page=0", "/glance/home"},
		{"?dashboard=1&page=1", "/glance/workbench/tools"},
		{"?dashboard=0&page=1", "/glance/"},
		{"?dashboard=-1&page=0", "/glance/"},
		{"?dashboard=1&page=999", "/glance/"},
		{"?dashboard=1&page=%2F%2Fexample.org", "/glance/"},
	} {
		rec := request(http.MethodGet, workspace+check.query, token, "same-origin")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="`+check.want+`" aria-label="Back to dashboard"`) {
			t.Errorf("workspace %s returned %d or missing return link to %s", check.query, rec.Code, check.want)
		}
	}
	for _, check := range []struct {
		method, route, token, site string
		want                       int
	}{
		{http.MethodPost, snapshot, token, "same-origin", 405},
		{http.MethodGet, snapshot, token, "cross-site", 403},
		{http.MethodGet, snapshot, "invalid", "same-origin", 401},
		{http.MethodGet, snapshot + "?path=/unapproved/file", token, "same-origin", 200},
	} {
		got := request(check.method, check.route, check.token, check.site)
		if got.Code != check.want || strings.Contains(got.Body.String(), "/unapproved/file") {
			t.Fatalf("%s returned %d, want %d", check.method, got.Code, check.want)
		}
	}
}

func TestConfigInspectorOpaqueInclude(t *testing.T) {
	path := inspectorTestConfigCopy(t)
	original := filepath.Join(filepath.Dir(path), "config-inspector", "widgets.yml")
	target := filepath.Join(t.TempDir(), "private.yml")
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, bytes.Replace(data, []byte("Daily tools"), []byte("OPAQUE TITLE SENTINEL"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, original); err != nil {
		t.Fatal(err)
	}
	state := inspectorTestApp(t, path).configInspector.Load()
	if state.Unavailable || bytes.Contains(state.response, []byte("OPAQUE TITLE SENTINEL")) ||
		bytes.Contains(state.response, []byte(target)) || !bytes.Contains(state.response, []byte(`"opaque":true`)) {
		t.Fatal("protected include was not represented as opaque")
	}
}

func TestConfigInspectorSourceProjection(t *testing.T) {
	path := inspectorTestConfigCopy(t)
	widgetsPath := filepath.Join(filepath.Dir(path), "config-inspector", "widgets.yml")
	data, err := os.ReadFile(widgetsPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLANCE_INSPECTOR_TEST_SECRET", "inspector-resolved-secret-sentinel")
	changed := bytes.Replace(data, []byte("title: Office clock"), []byte("title: ${GLANCE_INSPECTOR_TEST_SECRET}"), 1)
	changed = append(changed, []byte("- type: hacker-news\n  title: Search results\n  limit: 0\n")...)
	changed = append(changed, []byte("  DIAGNOSTIC_SECRET_SENTINEL: protected\n")...)
	if err := os.WriteFile(widgetsPath, changed, 0600); err != nil {
		t.Fatal(err)
	}
	app := inspectorTestApp(t, path)
	state := app.configInspector.Load()
	if state == nil || state.Unavailable {
		t.Fatal("projection unavailable")
	}
	var view configInspectorProjection
	if err := json.Unmarshal(state.Snapshot, &view); err != nil {
		t.Fatal(err)
	}
	for _, protected := range []string{"GLANCE_INSPECTOR_TEST_SECRET", "inspector-resolved-secret-sentinel", "Protected fixture content", "inspector-fixture-password", "DIAGNOSTIC_SECRET_SENTINEL", filepath.Dir(path), state.digest} {
		if bytes.Contains(state.response, []byte(protected)) {
			t.Fatalf("projection contains protected value")
		}
	}
	if len(view.Sources) != 4 || view.Sources[2].Definition != view.Sources[3].Definition ||
		view.Sources[2].ID == view.Sources[3].ID || view.Sources[2].Parent != view.Sources[1].ID {
		t.Fatalf("unexpected source ownership: %+v", view.Sources)
	}
	if len(view.Dashboards) != 2 || !slices.Equal(view.Dashboards[1].Pages, []int{0, 1}) {
		t.Fatalf("missing shared dashboard membership: %+v", view.Dashboards)
	}
	for _, pattern := range []string{
		`"name":"hide-header","state":"configured","value":"false"`,
		`"name":"hide-header","state":"inherited","value":"true","effective":"true","origin":"Widget type default"`,
		`"name":"title","state":"configured","value":""`,
		`"name":"limit","state":"configured","value":"0"`,
		`"name":"title","state":"redacted"`,
		`"name":"source","state":"redacted"`,
		"Unknown configuration property",
	} {
		if !bytes.Contains(state.Snapshot, []byte(pattern)) {
			t.Errorf("missing projection entry %s", pattern)
		}
	}
}

func inspectorTestConfigCopy(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"config-inspector.yml", "config-inspector/pages.yml", "config-inspector/widgets.yml"} {
		data, err := os.ReadFile(filepath.Join("../../testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "config-inspector.yml")
}

func TestConfigInspectorRuntimeProcess(t *testing.T) {
	path := os.Getenv("GLANCE_INSPECTOR_TEST_PROCESS")
	if path == "" {
		return
	}
	// Trust the discovery server only in this isolated test process.
	cert, err := os.ReadFile(os.Getenv("GLANCE_INSPECTOR_TEST_OIDC_CA"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(cert) {
		t.Fatal("invalid OIDC test certificate")
	}
	transport := defaultHTTPTransport.Clone()
	defer transport.CloseIdleConnections()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	defaultHTTPClient.Transport = observeHTTPTransport(transport)
	if err := serveApp(path); err != nil {
		t.Fatal(err)
	}
}

func TestConfigInspectorHotReload(t *testing.T) {
	path := inspectorTestConfigCopy(t)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// These reload checks use signed sessions, not plaintext authentication.
	// Keep the original shared fixture for password and redaction tests.
	passwordHash := newTestFixturePasswordHash("inspector-fixture-password")(t)
	plaintext := []byte("password: inspector-fixture-password")
	if bytes.Count(original, plaintext) != 2 {
		t.Fatal("unexpected hot-reload credential fixture")
	}
	original = bytes.ReplaceAll(original, plaintext, []byte("password-hash: \""+passwordHash+"\""))
	provider := &oidctest.Server{}
	oidcServer := httptest.NewUnstartedServer(provider)
	provider.SetIssuer("https://" + oidcServer.Listener.Addr().String())
	oidcServer.StartTLS()
	defer oidcServer.Close()
	certPath := filepath.Join(filepath.Dir(path), "oidc-test-ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: oidcServer.Certificate().Raw})
	if err := os.WriteFile(certPath, cert, 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	enabled := strings.Replace(string(original), "port: 18080", fmt.Sprintf("port: %d", port), 1)
	enabled = strings.Replace(enabled, "\nauth:\n", "\nauth:\n  oidc:\n    issuer: "+oidcServer.URL+
		"\n    client-id: test-client\n    client-secret: test-secret\n", 1)
	disabled := strings.Replace(enabled, "enabled: true", "enabled: false", 1)
	grantViewer := strings.Replace(enabled, "[inspector-admin]", "[inspector-admin, inspector-viewer]", 1)
	revokeAdmin := strings.Replace(enabled, "[inspector-admin]", "[inspector-viewer]", 1)
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(disabled)
	logFile, err := os.Create(filepath.Join(filepath.Dir(path), "test-runtime.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = logFile.Close() }()
	cmd := exec.Command(os.Args[0], "-test.run=^TestConfigInspectorRuntimeProcess$")
	cmd.Env = append(os.Environ(), "GLANCE_INSPECTOR_TEST_PROCESS="+path, "GLANCE_INSPECTOR_TEST_OIDC_CA="+certPath)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			_ = cmd.Process.Kill()
		}
		stopped := make(chan error, 1)
		go func() { stopped <- cmd.Wait() }()
		select {
		case err := <-stopped:
			if err != nil && !t.Failed() {
				t.Errorf("stopping isolated runtime: %v", err)
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-stopped
			t.Error("isolated runtime did not stop after interrupt")
		}
		if t.Failed() {
			log, _ := os.ReadFile(logFile.Name())
			t.Logf("isolated runtime log:\n%s", log)
		}
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: time.Second}
	tokens := make(map[string]string)
	for _, username := range []string{"inspector-admin", "inspector-viewer"} {
		token, err := generateSessionTokenV4(authMethodLocal, username, username, username, make([]byte, AUTH_SECRET_KEY_LENGTH), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		tokens[username] = token
	}
	const (
		oidcEmail   = "inspector-oidc@example.test"
		secondEmail = "second-oidc@example.test"
		pinnedEmail = "pinned-oidc@example.test"
	)
	for _, email := range []string{oidcEmail, secondEmail, pinnedEmail} {
		principal, err := encodeOIDCPrincipal(oidcServer.URL, email)
		if err != nil {
			t.Fatal(err)
		}
		token, err := generateSessionTokenV4(authMethodOIDC, principal, email, email, make([]byte, AUTH_SECRET_KEY_LENGTH), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		tokens[email] = token
	}
	request := func(route, username string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		if username != "" {
			req.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: tokens[username]})
		}
		response, err := client.Do(req)
		if err != nil {
			return 0, nil
		}
		defer func() { _ = response.Body.Close() }()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, body
	}
	wait := func(label string, predicate func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			if predicate() {
				return
			}
			time.Sleep(75 * time.Millisecond)
		}
		t.Fatalf("waiting for %s", label)
	}
	const admin, viewer = "inspector-admin", "inspector-viewer"
	const snapshot = configInspectorPath + "/snapshot"
	const workspace = configInspectorPath + "/workspace"
	check := func(route, username string, want int) {
		t.Helper()
		wait(fmt.Sprintf("%s as %s returns %d", route, username, want), func() bool {
			status, _ := request(route, username)
			return status == want
		})
	}
	read := func() configInspectorState {
		t.Helper()
		status, body := request(snapshot, admin)
		var state configInspectorState
		if status != 200 || json.Unmarshal(body, &state) != nil {
			t.Fatalf("snapshot response status %d", status)
		}
		return state
	}
	check("/api/healthz", "", 200)
	check(workspace, admin, 404)
	if _, body := request("/", admin); bytes.Contains(body, []byte("config-inspector")) {
		t.Fatal("disabled inspector added navigation or assets")
	}
	write(enabled)
	check(workspace, admin, 200)
	check(snapshot, viewer, 403)
	first := read()
	if first.Revision == "" || first.Rejected {
		t.Fatalf("initial enabled snapshot unavailable")
	}
	_, _ = request(workspace, admin)
	if after := read(); after.RuntimeGeneration != first.RuntimeGeneration || after.Revision != first.Revision {
		t.Fatal("inspection replaced the active generation or source")
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != enabled {
		t.Fatal("inspector changed YAML")
	}
	write(grantViewer)
	check(snapshot, viewer, 200)
	write(revokeAdmin)
	check(snapshot, admin, 403)
	check(workspace, admin, 403)
	write(enabled)
	check(snapshot, admin, 200)
	check(snapshot, oidcEmail, 403)
	// Use the same signed session throughout and exercise an OIDC-only grant.
	write(strings.Replace(enabled, "local-users: [inspector-admin]", "oidc-users: ["+oidcEmail+"]", 1))
	check(snapshot, oidcEmail, 200)
	check(workspace, oidcEmail, 200)
	check(snapshot, admin, 403)
	write(enabled)
	check(snapshot, oidcEmail, 403)
	check(workspace, oidcEmail, 403)
	check("/home", oidcEmail, 200)
	check(snapshot, admin, 200)

	// Exercise all grant types in the same accepted generation, then remove
	// one grant at a time while continuing to use the original sessions.
	emailGrants := "    oidc-users: [" + oidcEmail + ", " + secondEmail + "]"
	subjectGrant := fmt.Sprintf("    oidc-subjects: [{issuer: %q, subject: %q}]", oidcServer.URL, pinnedEmail)
	mixed := strings.Replace(grantViewer, "    local-users: [inspector-admin, inspector-viewer]",
		"    local-users: [inspector-admin, inspector-viewer]\n"+emailGrants+"\n"+subjectGrant, 1)
	write(mixed)
	check(snapshot, viewer, 200)
	for _, identity := range []string{admin, oidcEmail, secondEmail, pinnedEmail} {
		check(snapshot, identity, 200)
	}
	withoutViewer := strings.Replace(mixed, "[inspector-admin, inspector-viewer]", "[inspector-admin]", 1)
	write(withoutViewer)
	check(snapshot, viewer, 403)
	for _, identity := range []string{admin, oidcEmail, secondEmail, pinnedEmail} {
		check(snapshot, identity, 200)
	}
	withoutEmail := strings.Replace(withoutViewer, emailGrants, "    oidc-users: ["+secondEmail+"]", 1)
	write(withoutEmail)
	check(snapshot, oidcEmail, 403)
	for _, identity := range []string{admin, secondEmail, pinnedEmail} {
		check(snapshot, identity, 200)
	}
	write(strings.Replace(withoutEmail, "\n"+subjectGrant, "", 1))
	check(snapshot, pinnedEmail, 403)
	check(snapshot, secondEmail, 200)
	check(snapshot, admin, 200)
	write(enabled)
	check(snapshot, secondEmail, 403)

	beforeMove := read()
	pages := filepath.Join(filepath.Dir(path), "config-inspector", "pages.yml")
	pageBytes, err := os.ReadFile(pages)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(pages), "identical.yml"), pageBytes, 0600); err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(enabled, "config-inspector/pages.yml", "config-inspector/identical.yml", 1)
	write(moved)
	wait("include ownership revision", func() bool { return read().Revision != beforeMove.Revision })
	if after := read(); after.RuntimeGeneration != beforeMove.RuntimeGeneration {
		t.Fatal("identical expanded YAML replaced the active generation")
	}
	beforeReject := read()
	write(strings.Replace(moved, "[inspector-admin]", "[missing]", 1))
	wait("rejected reload", func() bool { return read().Rejected })
	if after := read(); after.RuntimeGeneration != beforeReject.RuntimeGeneration || after.Revision != beforeReject.Revision ||
		after.ObservedRevision == after.Revision {
		t.Fatal("rejected revision was represented as active")
	}
	write(moved + "# comment-only source change\n")
	wait("comment source revision", func() bool {
		state := read()
		return !state.Rejected && state.Revision != beforeReject.Revision
	})
	beforeComment := read()
	write("# first line comment\n" + moved + "# comment-only source change\n")
	wait("standalone comment source revision", func() bool { return read().Revision != beforeComment.Revision })
	if after := read(); after.RuntimeGeneration != beforeComment.RuntimeGeneration {
		t.Fatal("standalone comment replaced the active generation")
	}
	write(disabled)
	check(snapshot, admin, 404)
	check(workspace, admin, 404)
	check("/", admin, 200)
	write(enabled)
	check(snapshot, admin, 200)
}
