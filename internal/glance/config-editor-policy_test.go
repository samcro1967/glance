package glance

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestConfigEditorPolicyHTTPSOriginAndExplicitProxy(t *testing.T) {
	app := &application{}
	app.Config.Server.ConfigInspector.Editor.Origin = "https://editor.example"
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
