package glance

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProgressivePageContent(t *testing.T) {
	secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}
	app := newDashboardTestApplication(t, fmt.Sprintf(`
auth:
  secret-key: %s
  users:
    mark:
      password-hash: unused
  guest:
    enabled: true
    dashboards:
      Default: [home]
pages:
  - name: Home
    show-mobile-header: true
    head-widgets:
      - type: html
        source: '<p>head-fragment</p><p>second-root</p><img src="/example.png" alt="fixture">'
    columns:
      - size: full
        widgets:
          - type: group
            title: Fixture
            widgets:
              - type: markdown
                title: First tab
                source: first-fragment
              - type: markdown
                title: Second tab
                source: second-fragment
          - type: markdown
            source: ordinary-fragment
    bottom-widgets:
      - type: markdown
        source: bottom-fragment
  - name: Private
    columns:
      - size: full
        widgets:
          - type: markdown
            source: private-fragment
dashboards:
  Default: [home]
  Personal: [private]
`, secret))

	router := app.router()
	login := httptest.NewRecorder()
	app.handleGuestAuthentication(login, httptest.NewRequest(http.MethodPost, "/api/auth/guest", nil))
	cookies := login.Result().Cookies()
	if login.Code != http.StatusSeeOther || len(cookies) != 1 {
		t.Fatal("guest session creation failed")
	}

	request := func(t *testing.T, path, identity string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		switch identity {
		case "guest":
			req.AddCookie(cookies[0])
		case "mark":
			addDashboardAuthorizationSession(t, app, req, identity)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s as %s: status %d, want %d; body=%q", path, identity, rec.Code, status, rec.Body.String())
		}
		if status == http.StatusOK {
			if rec.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("%s: missing private cache boundary", path)
			}
			if !strings.HasPrefix(rec.Header().Get("Server-Timing"), "render;dur=") {
				t.Fatalf("%s: missing server render timing", path)
			}
		}
		return rec
	}

	home := app.slugToPage["home"]
	topLevel := []widget{
		home.HeadWidgets[0],
		home.Columns[0].Widgets[0],
		home.Columns[0].Widgets[1],
		home.BottomWidgets[0],
	}
	fragmentURL := func(slug string, id uint64) string {
		return fmt.Sprintf("/api/pages/%s/widgets/%d/content/", slug, id)
	}
	layoutURL := "/api/pages/home/layout/"
	group := topLevel[1].(*groupWidget)
	wantRenderIDs := fmt.Sprintf("%d %d %d", group.GetID(), group.Widgets[0].GetID(), group.Widgets[1].GetID())
	if got := pageWidgetRenderIDs(group); got != wantRenderIDs {
		t.Fatalf("group render IDs = %q, want %q", got, wantRenderIDs)
	}
	privateID := app.slugToPage["private"].Columns[0].Widgets[0].GetID()

	for _, identity := range []string{"guest", "mark"} {
		t.Run(identity, func(t *testing.T) {
			layout := request(t, layoutURL, identity, http.StatusOK).Body.String()
			if strings.Contains(layout, "-fragment") || strings.Contains(layout, "second-root") {
				t.Fatal("layout included widget content")
			}
			if strings.Count(layout, "data-page-widget-slot=") != len(topLevel) {
				t.Fatalf("unexpected layout slots: %s", layout)
			}
			last := -1
			for _, candidate := range topLevel {
				slot := fmt.Sprintf(`<div data-page-widget-slot="%d" data-page-widget-render-ids="%s"></div>`, candidate.GetID(), pageWidgetRenderIDs(candidate))
				pos := strings.Index(layout, slot)
				if pos <= last {
					t.Fatalf("missing or out-of-order slot %s", slot)
				}
				last = pos
			}
			assembled := layout
			for _, candidate := range topLevel {
				slot := fmt.Sprintf(`<div data-page-widget-slot="%d" data-page-widget-render-ids="%s"></div>`, candidate.GetID(), pageWidgetRenderIDs(candidate))
				fragment := request(t, fragmentURL("home", candidate.GetID()), identity, http.StatusOK)
				if fragment.Header().Get("Content-Type") != "text/html; charset=utf-8" {
					t.Fatal("fragment returned unexpected content type")
				}
				assembled = strings.Replace(assembled, slot, fragment.Body.String(), 1)
			}
			legacy := request(t, "/api/pages/home/content/", identity, http.StatusOK).Body.String()
			if !strings.Contains(legacy, `<img src="/example.png" alt="fixture">`) || !strings.Contains(assembled, `<img loading="lazy" fetchpriority="low" src="/example.png" alt="fixture">`) {
				t.Fatal("legacy or progressive image loading contract not preserved")
			}
			if assembled != prioritizeWidgetImages(legacy) {
				t.Fatalf("reassembled page differs from legacy delivery\nassembled: %s\nlegacy: %s", assembled, legacy)
			}

			request(t, fragmentURL("home", group.Widgets[0].GetID()), identity, http.StatusNotFound)
			request(t, fragmentURL("home", privateID), identity, http.StatusNotFound)
			request(t, "/api/pages/home/widgets/invalid/content/", identity, http.StatusNotFound)
			request(t, "/api/pages/missing/layout/", identity, http.StatusNotFound)
		})
	}
	request(t, layoutURL, "", http.StatusUnauthorized)
	request(t, fragmentURL("home", topLevel[0].GetID()), "", http.StatusUnauthorized)
	request(t, "/api/pages/private/layout/", "guest", http.StatusNotFound)
	request(t, fragmentURL("private", privateID), "guest", http.StatusNotFound)
	request(t, "/api/pages/private/layout/", "mark", http.StatusOK)
	request(t, fragmentURL("private", privateID), "mark", http.StatusOK)
}

func TestProgressivePageLayoutDoesNotRenderOrRefreshWidgets(t *testing.T) {
	candidate := newRefreshTestWidget()
	candidate.ID = 42
	testPage := &page{Slug: "home", HeadWidgets: widgets{candidate}}
	app := &application{slugToPage: map[string]*page{"home": testPage}}
	req := httptest.NewRequest(http.MethodGet, "/api/pages/home/layout/", nil)
	req.SetPathValue("page", "home")
	rec := httptest.NewRecorder()

	app.handlePageLayoutRequest(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-page-widget-slot="42"`) {
		t.Fatalf("layout status=%d body=%q", rec.Code, rec.Body.String())
	}
	if candidate.updateCount.Load() != 0 || candidate.renderSnapshotReady {
		t.Fatal("layout caused widget refresh or rendering")
	}
}

func TestProgressivePageStatusBarRenderIDs(t *testing.T) {
	children := microWidgets{
		&microBookmark{widgetBase: widgetBase{ID: 11}},
		&microBookmark{widgetBase: widgetBase{ID: 12}},
	}
	bar := &statusBarWidget{widgetBase: widgetBase{ID: 10}, Widgets: children}
	if got := pageWidgetRenderIDs(bar); got != "10" {
		t.Fatalf("status bar render IDs = %q, want only the bar ID", got)
	}
}

func TestPrioritizeWidgetImages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{"missing hints", `<img src="a&amp;b" alt='a > b'>`, `<img loading="lazy" fetchpriority="low" src="a&amp;b" alt='a > b'>`},
		{"explicit hints", `<IMG LOADING="eager" fetchpriority='high' src=x>`, `<IMG LOADING="eager" fetchpriority='high' src=x>`},
		{"explicit lazy", `<img loading="lazy" src=x/>`, `<img fetchpriority="low" loading="lazy" src=x/>`},
		{"explicit priority", `<img fetchpriority=high src=x>`, `<img loading="lazy" fetchpriority=high src=x>`},
		{"non-images", `<script>const sample = '<img src=x>';</script><!--<img src=x>--><style>.x{content:'<img src=x>'}</style><image href="x"/><img-custom src=x></img-custom>`, `<script>const sample = '<img src=x>';</script><!--<img src=x>--><style>.x{content:'<img src=x>'}</style><image href="x"/><img-custom src=x></img-custom>`},
		{"multiple roots", `<p>first</p><picture><source srcset="a"><img src=b /></picture><img src=c>`, `<p>first</p><picture><source srcset="a"><img loading="lazy" fetchpriority="low" src=b /></picture><img loading="lazy" fetchpriority="low" src=c>`},
		{"incomplete markup", `<p>first</p><img src="unterminated`, `<p>first</p><img src="unterminated`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := prioritizeWidgetImages(tc.input); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if got := prioritizeWidgetImages(tc.want); got != tc.want {
				t.Fatalf("image hints are not idempotent: %q", got)
			}
		})
	}
}
