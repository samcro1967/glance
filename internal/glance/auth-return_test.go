package glance

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestLoginReturnDestination(t *testing.T) {
	app := newDashboardTestApplication(t, dashboardAuthorizationTestYAML(t))
	app.Config.Server.BaseURL = "/glance"
	router := app.router()

	cases := []struct {
		destination string
		want        string
	}{
		{"", "/glance/"},
		{"/", "/glance/"},
		{"/page2", "/glance/page2"},
		{"/personal", "/glance/personal"},
		{"/personal/", "/glance/personal/"},
		{"/personal/page3", "/glance/personal/page3"},
		{"/page3", "/glance/"},
		{"/missing", "/glance/"},
		{"/login", "/glance/"},
		{"/logout", "/glance/"},
		{"/api/authenticate", "/glance/"},
		{"https://external.example/page", "/glance/"},
		{"//external.example/page", "/glance/"},
		{"/%2Fexternal.example", "/glance/"},
		{"/%5Cexternal.example", "/glance/"},
		{"/../page2", "/glance/"},
		{"/personal//page3", "/glance/"},
		{"/personal/../page2", "/glance/"},
		{"/page2?next=external", "/glance/"},
		{"/page2#fragment", "/glance/"},
		{"/page2%0d%0a", "/glance/"},
		{"/glance/page2", "/glance/"},
	}

	for _, tc := range cases {
		t.Run(tc.destination, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet,
				"/login?return="+url.QueryEscape(tc.destination), nil)
			addDashboardAuthorizationSession(t, app, req, "mark")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.want {
				t.Fatalf("destination = %q, want %q", got, tc.want)
			}
		})
	}

	req := httptest.NewRequest(http.MethodGet, "/personal/page3", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if got := rec.Header().Get("Location"); got != "/glance/login?return=%2Fpersonal%2Fpage3" {
		t.Fatalf("base URL login redirect = %q", got)
	}
}

func TestLoginReturnPreservesAuthorization(t *testing.T) {
	app := newDashboardTestApplication(t, dashboardAuthorizationTestYAML(t))
	router := app.router()

	for _, tc := range []struct {
		username string
		want     int
	}{
		{"mark", http.StatusOK},
		{"kellie", http.StatusNotFound},
	} {
		t.Run(tc.username, func(t *testing.T) {
			login := httptest.NewRequest(http.MethodGet,
				"/login?return=%2Fpersonal%2Fpage3", nil)
			addDashboardAuthorizationSession(t, app, login, tc.username)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, login)
			destination := rec.Header().Get("Location")
			if destination != "/personal/page3" {
				t.Fatalf("destination = %q", destination)
			}

			request := httptest.NewRequest(http.MethodGet, destination, nil)
			addDashboardAuthorizationSession(t, app, request, tc.username)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Fatalf("destination status = %d, want %d", response.Code, tc.want)
			}
		})
	}
}

func TestOIDCLoginReturnDestination(t *testing.T) {
	app, _, cleanup := newOIDCCallbackTestApplication(t, "test-nonce")
	defer cleanup()

	app.slugToPage = map[string]*page{
		"media": {Slug: "media"},
	}

	start := httptest.NewRequest(http.MethodGet,
		"https://glance.example.test/auth/oidc/login?return=%2Fmedia", nil)
	startRec := httptest.NewRecorder()
	app.handleOIDCLoginRequest(startRec, start)

	if startRec.Code != http.StatusSeeOther {
		t.Fatalf("OIDC start status = %d", startRec.Code)
	}
	var returnPath string
	for _, cookie := range startRec.Result().Cookies() {
		if cookie.Name == OIDC_FLOW_COOKIE_NAME {
			flow, err := decryptOIDCFlow(cookie.Value, app.authSecretKey, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			returnPath = flow.ReturnPath
		}
	}
	if returnPath != "/media" {
		t.Fatalf("OIDC flow return path = %q", returnPath)
	}

	encoded, err := encryptOIDCFlow(oidcFlow{
		State:        "test-state",
		Nonce:        "test-nonce",
		PKCEVerifier: "test-pkce",
		RedirectURL:  "https://glance.example.test/glance/auth/oidc/callback",
		ReturnPath:   returnPath,
		Expires:      time.Now().Add(time.Minute).Unix(),
	}, app.authSecretKey)
	if err != nil {
		t.Fatal(err)
	}

	callback := httptest.NewRequest(http.MethodGet,
		"https://glance.example.test/auth/oidc/callback?state=test-state&code=test-code", nil)
	callback.AddCookie(&http.Cookie{Name: OIDC_FLOW_COOKIE_NAME, Value: encoded})
	rec := httptest.NewRecorder()
	app.handleOIDCCallbackRequest(rec, callback)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("OIDC callback status = %d; body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/glance/media" {
		t.Fatalf("OIDC return destination = %q", got)
	}
}
