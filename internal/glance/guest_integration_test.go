package glance

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGuestAuthorizationNormalizedSlugs(t *testing.T) {
	secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}
	app := newDashboardTestApplication(t, fmt.Sprintf(`
auth:
  secret-key: %s
  guest:
    enabled: true
    dashboards:
      "Media / News": [rss-feeds]
pages:
  - name: Home
    columns: [{size: full}]
  - name: "RSS / Feeds"
    columns: [{size: full}]
  - name: "Week #2"
    columns: [{size: full}]
dashboards:
  Default: [home]
  "Media / News": [rss-feeds, week-2]
`, secret))
	policy := newAuthorizationPolicy(app.Config.Auth.Groups, app.Config.Auth.Access, app.dashboards)
	policy.grantGuest(app.Config.Auth.Guest, app.dashboards)
	dashboard := app.slugToDashboard["media-news"]
	if dashboard == nil {
		t.Fatal("normalized dashboard missing")
	}
	for _, tt := range []struct {
		slug    string
		allowed bool
	}{
		{"rss-feeds", true},
		{"week-2", false},
		{"home", false},
	} {
		page := app.slugToPage[tt.slug]
		if page == nil {
			t.Fatalf("page %q missing", tt.slug)
		}
		if got := policy.canAccessPage(guestSessionIdentity, page); got != tt.allowed {
			t.Errorf("guest access to %q = %v, want %v", tt.slug, got, tt.allowed)
		}
	}
}

func TestGuestAuthorizationGrantsAndIsolation(t *testing.T) {
	dashboards, byName, pages := newAuthorizationPolicyTestTopology()
	policy := newAuthorizationPolicy(nil, authAccessConfig{}, dashboards)
	policy.grantGuest(authGuestConfig{Enabled: true, Dashboards: map[string][]string{
		"Default": {"home"}, "Personal": nil,
	}}, dashboards)
	if !policy.Enabled() {
		t.Fatal("guest grants must enable policy")
	}
	if !policy.canAccessDashboard(guestSessionIdentity, byName["Default"]) {
		t.Fatal("guest default dashboard denied")
	}
	if policy.canAccessDashboard(guestSessionIdentity, byName["Admin"]) {
		t.Fatal("guest admin dashboard granted")
	}
	if !policy.canAccessDashboardPage(guestSessionIdentity, byName["Default"], pages["home"]) {
		t.Fatal("guest allowed page denied")
	}
	if policy.canAccessDashboardPage(guestSessionIdentity, byName["Default"], pages["sports"]) {
		t.Fatal("guest excluded page granted")
	}
	if !policy.canAccessDashboardPage(guestSessionIdentity, byName["Personal"], pages["home"]) {
		t.Fatal("guest all-pages dashboard denied")
	}
	if policy.canAccessPage(guestSessionIdentity, pages["monitoring"]) {
		t.Fatal("guest restricted page granted")
	}
	if policy.canAccessPage(guestSessionIdentity, pages["orphan"]) {
		t.Fatal("guest orphan page granted")
	}
	if !policy.canAccessDashboard("other-user", byName["Default"]) {
		t.Fatal("guest configuration restricted an otherwise unrestricted named user")
	}
	if !policy.canAccessDashboardPage("other-user", byName["Default"], pages["sports"]) {
		t.Fatal("named user incorrectly inherited guest page restrictions")
	}
}

func TestGuestAuthorizationDoesNotChangeNamedUserPageRules(t *testing.T) {
	dashboards, byName, pages := newAuthorizationPolicyTestTopology()
	policy := newAuthorizationPolicy(nil, authAccessConfig{Dashboards: map[string]authDashboardAccessConfig{
		"Default": {Users: []string{"alice"}, Pages: []string{"sports"}},
	}}, dashboards)
	policy.grantGuest(authGuestConfig{Enabled: true, Dashboards: map[string][]string{"Default": {"home"}}}, dashboards)
	if !policy.canAccessDashboardPage("alice", byName["Default"], pages["sports"]) {
		t.Fatal("named user grant lost")
	}
	if policy.canAccessDashboardPage("alice", byName["Default"], pages["home"]) {
		t.Fatal("named user gained guest page")
	}
	if !policy.canAccessDashboardPage(guestSessionIdentity, byName["Default"], pages["home"]) {
		t.Fatal("guest grant lost")
	}
	if policy.canAccessDashboardPage(guestSessionIdentity, byName["Default"], pages["sports"]) {
		t.Fatal("guest gained named-user page")
	}
}

func TestGuestLoginEndpointAndCookie(t *testing.T) {
	secret := make([]byte, AUTH_SECRET_KEY_LENGTH)
	app := &application{RequiresAuth: true, authSecretKey: secret}
	app.Config.Auth.Guest = authGuestConfig{Enabled: true, Dashboards: map[string][]string{"Default": nil}}
	req := httptest.NewRequest(http.MethodPost, "http://example.com/api/auth/guest", nil)
	req.Header.Set("Origin", "http://example.com")
	recorder := httptest.NewRecorder()
	app.handleGuestAuthentication(recorder, req)
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("guest login status %d", recorder.Code)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatal("guest login missing HttpOnly cookie")
	}
	verifyReq := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	verifyReq.AddCookie(cookies[0])
	session, ok := app.resolveAuthenticatedSession(verifyReq, time.Now())
	if !ok || session.Method != authMethodGuest || session.AuthorizationIdentity != guestSessionIdentity {
		t.Fatal("guest session did not resolve")
	}
	app.Config.Auth.Guest.Enabled = false
	if _, ok := app.resolveAuthenticatedSession(verifyReq, time.Now()); ok {
		t.Fatal("disabled guest session remained valid")
	}
}

func TestGuestLoginRejectsCrossOriginAndDisabled(t *testing.T) {
	app := &application{RequiresAuth: true, authSecretKey: make([]byte, AUTH_SECRET_KEY_LENGTH)}
	app.Config.Auth.Guest = authGuestConfig{Enabled: true, Dashboards: map[string][]string{"Default": nil}}
	for _, origin := range []string{"https://attacker.example", "http://attacker.example"} {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/api/auth/guest", strings.NewReader(""))
		req.Header.Set("Origin", origin)
		recorder := httptest.NewRecorder()
		app.handleGuestAuthentication(recorder, req)
		if recorder.Code != http.StatusForbidden || len(recorder.Result().Cookies()) != 0 {
			t.Fatalf("cross-origin %s accepted", origin)
		}
	}
	app.Config.Auth.Guest.Enabled = false
	recorder := httptest.NewRecorder()
	app.handleGuestAuthentication(recorder, httptest.NewRequest(http.MethodPost, "http://example.com/api/auth/guest", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("disabled guest endpoint status %d", recorder.Code)
	}
}

func TestGuestGrantsPreserveUnrestrictedNamedUsers(t *testing.T) {
	dashboards, byName, pages := newAuthorizationPolicyTestTopology()
	policy := newAuthorizationPolicy(nil, authAccessConfig{}, dashboards)
	policy.grantGuest(authGuestConfig{Enabled: true, Dashboards: map[string][]string{"Default": {"home"}}}, dashboards)
	if !policy.canAccessDashboard("alice", byName["Admin"]) {
		t.Fatal("named user lost unrestricted dashboard")
	}
	if !policy.canAccessPage("alice", pages["orphan"]) {
		t.Fatal("named user lost legacy page access")
	}
	if !policy.canAccessDashboardPage("alice", byName["Default"], pages["sports"]) {
		t.Fatal("named user inherited guest page restrictions")
	}
}

func TestGuestAuthorizationExplicitNamedAccessPolicy(t *testing.T) {
	dashboards, byName, pages := newAuthorizationPolicyTestTopology()

	unrestricted := newAuthorizationPolicy(nil, authAccessConfig{}, dashboards)
	unrestricted.grantGuest(authGuestConfig{
		Enabled:    true,
		Dashboards: map[string][]string{"Default": {"home"}},
	}, dashboards)

	if !unrestricted.unrestrictedNamedUsers {
		t.Fatal("guest-only policy must preserve unrestricted named users")
	}
	if !unrestricted.canAccessDashboard("alice", byName["Admin"]) {
		t.Fatal("unrestricted named user denied Admin dashboard")
	}
	if !unrestricted.canAccessPage("alice", pages["orphan"]) {
		t.Fatal("unrestricted named user denied orphan page")
	}

	restricted := &authorizationPolicy{
		enabled: true,
		dashboardIdentities: map[*dashboard]map[string]struct{}{
			byName["Default"]: {"alice": {}},
		},
		pageDashboards: map[*page][]*dashboard{
			pages["home"]: {byName["Default"]},
		},
	}

	if restricted.unrestrictedNamedUsers {
		t.Fatal("manually constructed policy unexpectedly unrestricted")
	}
	if restricted.canAccessDashboard("alice", byName["Admin"]) {
		t.Fatal("restricted policy allowed ungranted dashboard")
	}
	if restricted.canAccessPage("alice", pages["orphan"]) {
		t.Fatal("restricted policy allowed orphan page")
	}
}

func TestGuestLoginOriginSchemeMatchesTrustedRequest(t *testing.T) {
	app := &application{
		RequiresAuth:  true,
		authSecretKey: make([]byte, AUTH_SECRET_KEY_LENGTH),
	}
	app.Config.Auth.Guest = authGuestConfig{
		Enabled:    true,
		Dashboards: map[string][]string{"Default": nil},
	}

	cases := []struct {
		name       string
		requestURL string
		origin     string
		want       int
	}{
		{"HTTP matching", "http://example.com/api/auth/guest", "http://example.com", http.StatusSeeOther},
		{"HTTP rejects HTTPS origin", "http://example.com/api/auth/guest", "https://example.com", http.StatusForbidden},
		{"HTTPS matching", "https://example.com/api/auth/guest", "https://example.com", http.StatusSeeOther},
		{"HTTPS rejects HTTP origin", "https://example.com/api/auth/guest", "http://example.com", http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.requestURL, nil)
			req.Header.Set("Origin", tc.origin)
			recorder := httptest.NewRecorder()
			app.handleGuestAuthentication(recorder, req)
			if recorder.Code != tc.want {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.want)
			}
		})
	}
}

func TestGuestLoginOriginSchemeBehindTrustedProxy(t *testing.T) {
	cases := []struct {
		name       string
		remoteAddr string
		origin     string
		want       int
	}{
		{
			name:       "trusted proxy accepts HTTPS origin",
			remoteAddr: "192.0.2.10:1234",
			origin:     "https://example.com",
			want:       http.StatusSeeOther,
		},
		{
			name:       "trusted proxy rejects HTTP origin",
			remoteAddr: "192.0.2.10:1234",
			origin:     "http://example.com",
			want:       http.StatusForbidden,
		},
		{
			name:       "untrusted proxy rejects HTTPS origin",
			remoteAddr: "203.0.113.10:1234",
			origin:     "https://example.com",
			want:       http.StatusForbidden,
		},
		{
			name:       "untrusted proxy accepts HTTP origin",
			remoteAddr: "203.0.113.10:1234",
			origin:     "http://example.com",
			want:       http.StatusSeeOther,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newProxyTrustTestApplication(
				t,
				true,
				[]string{"192.0.2.0/24"},
			)
			app.RequiresAuth = true
			app.authSecretKey = make([]byte, AUTH_SECRET_KEY_LENGTH)
			app.Config.Auth.Guest = authGuestConfig{
				Enabled:    true,
				Dashboards: map[string][]string{"Default": nil},
			}

			req := httptest.NewRequest(
				http.MethodPost,
				"http://example.com/api/auth/guest",
				nil,
			)
			req.RemoteAddr = tc.remoteAddr
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("Origin", tc.origin)

			recorder := httptest.NewRecorder()
			app.handleGuestAuthentication(recorder, req)

			if recorder.Code != tc.want {
				t.Fatalf(
					"status = %d, want %d",
					recorder.Code,
					tc.want,
				)
			}
		})
	}
}

func TestGuestHideFooter(t *testing.T) {
	for _, tc := range []struct {
		name         string
		option       string
		guestHidden  bool
		globalHidden bool
	}{
		{name: "omitted"},
		{name: "explicit false", option: "    hide-footer: false\n"},
		{name: "guest only", option: "    hide-footer: true\n", guestHidden: true},
		{name: "global", globalHidden: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
			if err != nil {
				t.Fatal(err)
			}
			app := newDashboardTestApplication(t, fmt.Sprintf(`
auth:
  secret-key: %s
  guest:
    enabled: true
%s    dashboards:
      Default: [sports]
branding:
  hide-footer: %t
  custom-footer: "<span>private-footer-branding</span>"
footer-micro-widgets:
  left:
    - type: bookmark
      position: 1
      title: Private Footer
      url: https://example.invalid/private-footer
pages:
  - name: Home
    columns: [{size: full}]
  - name: Sports
    columns: [{size: full}]
dashboards:
  Default: [home, sports]
`, secret, tc.option, tc.globalHidden))

			if app.Config.Auth.Guest.HideFooter != tc.guestHidden {
				t.Fatal("guest hide-footer configuration was not loaded correctly")
			}

			login := httptest.NewRecorder()
			app.handleGuestAuthentication(login, httptest.NewRequest(http.MethodPost, "/api/auth/guest", nil))
			cookies := login.Result().Cookies()
			if login.Code != http.StatusSeeOther || len(cookies) != 1 {
				t.Fatal("guest session creation failed")
			}

			checkFooter := func(body string, hidden, withPage bool) {
				t.Helper()
				if strings.Contains(body, `class="footer flex`) == hidden {
					t.Fatalf("unexpected footer visibility: hidden=%v", hidden)
				}
				if strings.Contains(body, "private-footer-branding") == hidden {
					t.Fatalf("unexpected custom footer visibility: hidden=%v", hidden)
				}
				if strings.Contains(body, "https://example.invalid/private-footer") != (!hidden && withPage) {
					t.Fatal("unexpected footer micro-widget visibility")
				}
			}

			for _, route := range []struct {
				slug string
				code int
			}{
				{"sports", http.StatusOK},
				{"home", http.StatusNotFound},
			} {
				req := httptest.NewRequest(http.MethodGet, "/"+route.slug, nil)
				req.SetPathValue("page", route.slug)
				req.AddCookie(cookies[0])
				rec := httptest.NewRecorder()
				app.handlePageRequest(rec, req)
				if rec.Code != route.code {
					t.Fatalf("guest route %s returned %d, want %d", route.slug, rec.Code, route.code)
				}
				checkFooter(rec.Body.String(), tc.guestHidden || tc.globalHidden, route.code == http.StatusOK)
			}

			sports := app.slugToPage["sports"]
			for _, method := range []authMethod{authMethodLocal, authMethodOIDC} {
				session := authenticatedSession{
					Method:                method,
					AuthorizationIdentity: "named-user",
					DisplayName:           "Named user",
				}
				req := httptest.NewRequest(http.MethodGet, "/sports", nil)
				rec := httptest.NewRecorder()
				app.renderPage(rec, req, session, sports, []*page{sports}, app.defaultDashboard, "")
				if rec.Code != http.StatusOK {
					t.Fatalf("named user page returned %d", rec.Code)
				}
				checkFooter(rec.Body.String(), tc.globalHidden, true)
			}

			if len(app.globalWidgetIDs) == 0 {
				t.Fatal("footer widget fixture was not registered")
			}
			for id := range app.globalWidgetIDs {
				if app.canAccessWidget(guestSessionIdentity, id) {
					t.Fatal("guest gained access to a global footer widget")
				}
				if !app.canAccessWidget("named-user", id) {
					t.Fatal("named user lost footer widget access")
				}

				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.SetPathValue("widget", fmt.Sprint(id))
				req.AddCookie(cookies[0])
				rec := httptest.NewRecorder()
				app.handleWidgetContentRequest(rec, req)
				if rec.Code != http.StatusNotFound {
					t.Fatalf("guest footer widget request returned %d", rec.Code)
				}
			}
		})
	}
}
