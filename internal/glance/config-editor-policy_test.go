package glance

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
	"testing"
)

func TestConfigEditorPolicyHTTPSOriginAndExplicitProxy(t *testing.T) {
	app := &application{}
	app.Config.Server.ConfigInspector.Editor.approvedOrigins = []string{"https://editor.example"}
	app.Config.Server.HTTPS = true
	proxy := netip.MustParsePrefix("192.0.2.8/32")
	for _, test := range []struct {
		name, uri, remote, proto, forwardedHost, site string
		origins                                       []string
		trusted, accept                               bool
	}{
		{"direct TLS equivalent port", "https://editor.example:443", "", "", "", "same-origin", []string{"https://EDITOR.example"}, false, true},
		{"proxy trusted", "http://editor.example", "192.0.2.8:443", "https", "editor.example", "same-origin", []string{"https://editor.example"}, true, true},
		{"proxy wildcard", "http://editor.example", "192.0.2.8:443", "https", "", "", []string{"https://editor.example"}, false, false},
		{"proxy wrong peer", "http://editor.example", "192.0.2.9:443", "https", "", "", []string{"https://editor.example"}, true, false},
		{"proxy ambiguous scheme", "http://editor.example", "192.0.2.8:443", "https, http", "", "", []string{"https://editor.example"}, true, false},
		{"proxy wrong forwarded host", "http://editor.example", "192.0.2.8:443", "https", "other.example", "", []string{"https://editor.example"}, true, false},
		{"wrong host", "https://other.example", "", "", "", "", []string{"https://editor.example"}, false, false},
		{"missing origin", "https://editor.example", "", "", "", "", nil, false, false},
		{"null origin", "https://editor.example", "", "", "", "", []string{"null"}, false, false},
		{"multiple origins", "https://editor.example", "", "", "", "", []string{"https://editor.example", "https://editor.example"}, false, false},
		{"same site only", "https://editor.example", "", "", "", "same-site", []string{"https://editor.example"}, false, false},
		{"origin with path", "https://editor.example", "", "", "", "", []string{"https://editor.example/"}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, test.uri, nil)
			app.Config.Server.Proxied = req.TLS == nil
			app.trustedProxyPrefixes = nil
			if test.trusted {
				app.trustedProxyPrefixes = []netip.Prefix{proxy}
			}
			req.RemoteAddr = test.remote
			req.Header["Origin"] = test.origins
			for name, value := range map[string]string{"X-Forwarded-Proto": test.proto, "X-Forwarded-Host": test.forwardedHost, "Sec-Fetch-Site": test.site} {
				if value != "" {
					req.Header.Set(name, value)
				}
			}
			if got := app.acceptsConfigEditorRequest(req, true); got != test.accept {
				t.Fatalf("request acceptance = %v, want %v", got, test.accept)
			}
		})
	}
}

func TestConfigEditorPolicyMixedGrantsAndRestrictions(t *testing.T) {
	app := inspectorTestApp(t, "../../testdata/config-inspector.yml")
	const issuer = "https://identity.example"
	app.Config.Server.ConfigInspector.Editor.Enabled = true
	app.Config.Auth.OIDC.Issuer = issuer
	app.Config.Auth.ConfigInspector = configInspectorGrants{
		LocalUsers: []string{"local-a", "reader"},
		OIDCUsers:  []string{"second@example.test", "reader@example.test"},
	}
	app.Config.Auth.ConfigInspectorWriters = configInspectorGrants{
		LocalUsers:   []string{"local-a", "local-b"},
		OIDCUsers:    []string{" FIRST@example.test ", "second@example.test"},
		OIDCSubjects: []configInspectorOIDCSubject{{issuer, "pinned"}},
	}
	app.authorization = newAuthorizationPolicy(nil, authAccessConfig{}, app.dashboards)
	local := func(username string) authenticatedSession {
		return authenticatedSession{Method: authMethodLocal, Principal: username, AuthorizationIdentity: username}
	}
	oidc := func(issuedBy, subject, email string) authenticatedSession {
		t.Helper()
		principal, err := encodeOIDCPrincipal(issuedBy, subject)
		if err != nil {
			t.Fatal(err)
		}
		return authenticatedSession{Method: authMethodOIDC, Principal: principal, DisplayName: email, AuthorizationIdentity: email}
	}
	first := oidc(issuer, "first", "first@example.test")
	second := oidc(issuer, "second", "second@example.test")
	pinned := oidc(issuer, "pinned", "")
	for _, session := range []authenticatedSession{local("local-a"), local("local-b"), first, second, pinned} {
		if !app.canWriteConfig(session) {
			t.Fatal("mixed writer grant denied")
		}
	}
	for _, session := range []authenticatedSession{
		local("reader"), oidc(issuer, "reader", "reader@example.test"), oidc(issuer, "first", ""),
		oidc("https://other.example", "first", "first@example.test"), {Method: authMethodGuest},
	} {
		if app.canWriteConfig(session) {
			t.Fatal("ineligible writer accepted")
		}
	}
	app.Config.Auth.ConfigInspectorWriters.OIDCUsers = []string{"second@example.test"}
	app.Config.Auth.ConfigInspectorWriters.LocalUsers = []string{"local-b"}
	if app.canWriteConfig(first) || app.canWriteConfig(local("local-a")) ||
		!app.canWriteConfig(second) || !app.canWriteConfig(local("local-b")) || !app.canWriteConfig(pinned) {
		t.Fatal("writer revocation affected independent grants")
	}
	if app.canInspectConfig(first) || !app.canInspectConfig(local("local-a")) || !app.canInspectConfig(local("reader")) {
		t.Fatal("writer revocation did not respect independent inspector grants")
	}
	app.authorization = newAuthorizationPolicy(nil, authAccessConfig{Dashboards: map[string]authDashboardAccessConfig{
		"Default":   {Users: []string{second.AuthorizationIdentity}},
		"Workbench": {Users: []string{second.AuthorizationIdentity}, Pages: []string{"home"}},
	}}, app.dashboards)
	if app.canWriteConfig(second) {
		t.Fatal("page restrictions were bypassed by a writer grant")
	}
}

func TestConfigEditorPolicyConfiguredOrigins(t *testing.T) {
	tests := []struct {
		name, yaml, problem string
		expected            []string
	}{
		{"singular HTTPS by default", "origin: HTTPS://Editor.Example:443", "", []string{"https://editor.example"}},
		{"HTTP default denied", "origin: http://editor.example", "allow-insecure", nil},
		{"explicit false", "allow-insecure: false\norigin: http://editor.example", "allow-insecure", nil},
		{"singular HTTP", "allow-insecure: true\norigin: http://EDITOR.example:080", "", []string{"http://editor.example"}},
		{"multiple HTTPS", "origins: [https://editor.example, https://editor.example:8443]", "", []string{"https://editor.example", "https://editor.example:8443"}},
		{"multiple HTTP", "allow-insecure: true\norigins: ['http://[2001:0db8::1]:80', http://192.0.2.1:8080]", "", []string{"http://[2001:db8::1]", "http://192.0.2.1:8080"}},
		{"mixed origins", "allow-insecure: true\norigins: [https://editor.example, http://editor.example]", "", []string{"https://editor.example", "http://editor.example"}},
		{"opt-in alone", "allow-insecure: true", "requires a nonempty", nil},
		{"empty", "origins: []", "requires a nonempty", nil},
		{"empty origin", "origin: ''", "exact HTTP", nil},
		{"duplicate normalized", "origins: ['https://[2001:0db8::1]:443', 'https://[2001:db8::1]']", "duplicates", nil},
		{"both", "origin: https://editor.example\norigins: [https://other.example]", "mutually exclusive", nil},
		{"explicit null", "origin: null\norigins: [https://other.example]", "mutually exclusive", nil},
		{"merged null", "<<: {origin: null}\norigins: [https://other.example]", "mutually exclusive", nil},
		{"empty plural conflict", "origin: https://editor.example\norigins: []", "mutually exclusive", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var editor configEditorSettings
			if err := yaml.Unmarshal([]byte(test.yaml), &editor); err != nil {
				t.Fatal(err)
			}
			err := editor.configureOrigins()
			if test.problem != "" {
				if err == nil || !strings.Contains(err.Error(), test.problem) {
					t.Fatalf("wanted %q, got %v", test.problem, err)
				}
			} else if err != nil || !slices.Equal(editor.approvedOrigins, test.expected) {
				t.Fatalf("approved origins %v, error %v, expected %v", editor.approvedOrigins, err, test.expected)
			}
		})
	}
	for _, raw := range []string{
		"ftp://editor.example", "//editor.example", "https:///editor.example", "https:editor.example", "null",
		"https://user:password@editor.example", "https://*.example", "https://editor.example/path",
		"https://editor.example?", "https://editor.example#", "https://editor.example:0", "https://editor.example:65536",
		"https://editor.example:", "https://editor.example:port", "https://a.example,b.example",
		"https://editor..example", "https://editor_example", "https://127.1", "https://0177.0.0.1",
		"https://2130706433", "https://0x7f000001", "https://[192.0.2.1]", "https://2001:db8::1",
		"https://[fe80::1%25eth0]", "https://[::1]invalid",
	} {
		if origin, ok := configEditorOrigin(raw); ok {
			t.Errorf("%q accepted as %q", raw, origin)
		}
	}
}

func TestConfigEditorPolicyMixedOriginRequest(t *testing.T) {
	const plain = "http://lan.example:8092"
	const secure = "https://editor.example"
	app := &application{}
	app.Config.Server.Proxied = true
	app.trustedProxyPrefixes = []netip.Prefix{netip.MustParsePrefix("192.0.2.8/32")}
	editor := &app.Config.Server.ConfigInspector.Editor
	editor.approvedOrigins = []string{plain, secure}
	for _, test := range []struct {
		name, destination, source, peer string
		proto, host                     []string
		enabled, allowed                bool
	}{
		{"direct HTTP despite explicit proxy support", plain, plain, "192.0.2.9:1000", nil, nil, true, true},
		{"direct TLS", secure, secure, "192.0.2.9:1000", nil, nil, true, true},
		{"no opt-in", plain, plain, "192.0.2.9:1000", nil, nil, false, false},
		{"wrong HTTP port", "http://lan.example", plain, "192.0.2.9:1000", nil, nil, true, false},
		{"wrong HTTP host", "http://other.example:8092", plain, "192.0.2.9:1000", nil, nil, true, false},
		{"wrong HTTPS port", secure + ":8443", secure, "192.0.2.9:1000", nil, nil, true, false},
		{"wrong scheme", "https://lan.example:8092", plain, "192.0.2.9:1000", nil, nil, true, false},
		{"two approved origins remain separate", plain, secure, "192.0.2.9:1000", nil, nil, true, false},
		{"trusted HTTP forwarding", plain, plain, "192.0.2.8:1000", []string{"http"}, []string{"LAN.EXAMPLE:8092"}, true, true},
		{"trusted HTTPS forwarding", "http://editor.example", secure, "192.0.2.8:1000", []string{"https"}, nil, true, true},
		{"untrusted source with forwarding header", plain, plain, "192.0.2.9:1000", []string{"http"}, nil, true, false},
		{"untrusted source with host header", plain, plain, "192.0.2.9:1000", nil, []string{"lan.example:8092"}, true, false},
		{"trusted proxy missing scheme", plain, plain, "192.0.2.8:1000", nil, nil, true, false},
		{"trusted proxy duplicate scheme", plain, plain, "192.0.2.8:1000", []string{"http", "http"}, nil, true, false},
		{"trusted proxy duplicate host", plain, plain, "192.0.2.8:1000", []string{"http"}, []string{"lan.example:8092", "lan.example:8092"}, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			editor.AllowInsecure = test.enabled
			req := httptest.NewRequest(http.MethodPost, test.destination, nil)
			req.RemoteAddr = test.peer
			req.Header.Set("Origin", test.source)
			req.Header["X-Forwarded-Proto"] = test.proto
			req.Header["X-Forwarded-Host"] = test.host
			if got := app.acceptsConfigEditorRequest(req, true); got != test.allowed {
				t.Fatalf("request acceptance = %v, want %v", got, test.allowed)
			}
		})
	}
}
