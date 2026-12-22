package glance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestMonitorMissingRequestBeforeDefaultsAndInitialization(t *testing.T) {
	var widget monitorWidget
	if err := yaml.Unmarshal([]byte("sites:\n  - title: Missing URL\n"), &widget); err != nil {
		t.Fatal(err)
	}
	if widget.Sites[0].SiteStatusRequest != nil {
		t.Fatal("expected presentation-only site to leave request nil")
	}
	// Configuration applies defaults before initialize; neither setter may panic.
	widget.setDefaultTimeout(durationField(time.Second))
	widget.setDefaultAllowInsecure(true)
	if err := widget.initialize(); err == nil || !strings.Contains(err.Error(), "site 1") {
		t.Fatalf("expected site-specific configuration error, got %v", err)
	}
}

func TestMonitorRequestConfiguration(t *testing.T) {
	for _, test := range []struct {
		name    string
		request *SiteStatusRequest
		invalid bool
	}{
		{"missing request", nil, true},
		{"empty request", &SiteStatusRequest{}, true},
		{"url", &SiteStatusRequest{DefaultURL: "https://example.invalid"}, false},
		{"check-url only", &SiteStatusRequest{CheckURL: "https://example.invalid/health"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			widget := &monitorWidget{Sites: []monitorSite{{Title: "Service", SiteStatusRequest: test.request}}}
			if err := widget.initialize(); (err != nil) != test.invalid {
				t.Fatalf("initialize error = %v, invalid = %t", err, test.invalid)
			}
		})
	}
}

func TestMonitorMissingRequestRefresh(t *testing.T) {
	// Direct refresh callers must receive a visible failed site even if they
	// bypass the normal configuration validation boundary.
	widget := &monitorWidget{Sites: []monitorSite{{Title: "Missing request"}}}
	widget.update(context.Background())
	if !widget.HasFailing || !widget.Critical || widget.Sites[0].Status == nil || widget.Sites[0].Status.Error == nil {
		t.Fatal("missing request was not published as a critical failed site")
	}
}

func TestStatusCodeToText(t *testing.T) {
	tests := []struct {
		name           string
		status         int
		altStatusCodes []int
		want           string
	}{
		{name: "OK", status: http.StatusOK, want: "OK"},
		{
			name:           "alternate success",
			status:         http.StatusTeapot,
			altStatusCodes: []int{http.StatusTeapot},
			want:           "OK",
		},
		{name: "not found", status: http.StatusNotFound, want: "Not Found"},
		{name: "forbidden", status: http.StatusForbidden, want: "Forbidden"},
		{name: "unauthorized", status: http.StatusUnauthorized, want: "Unauthorized"},
		{name: "server error", status: http.StatusBadGateway, want: "Server Error"},
		{name: "client error", status: http.StatusBadRequest, want: "Client Error"},
		{name: "other status", status: http.StatusNoContent, want: "204"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := statusCodeToText(tt.status, tt.altStatusCodes)
			if got != tt.want {
				t.Fatalf(
					"statusCodeToText(%d, %v) = %q, want %q",
					tt.status,
					tt.altStatusCodes,
					got,
					tt.want,
				)
			}
		})
	}
}

func TestStatusCodeToStyle(t *testing.T) {
	tests := []struct {
		name           string
		status         int
		altStatusCodes []int
		want           string
	}{
		{name: "OK", status: http.StatusOK, want: "ok"},
		{
			name:           "alternate success",
			status:         http.StatusTeapot,
			altStatusCodes: []int{http.StatusTeapot},
			want:           "ok",
		},
		{name: "error", status: http.StatusInternalServerError, want: "error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := statusCodeToStyle(tt.status, tt.altStatusCodes)
			if got != tt.want {
				t.Fatalf(
					"statusCodeToStyle(%d, %v) = %q, want %q",
					tt.status,
					tt.altStatusCodes,
					got,
					tt.want,
				)
			}
		})
	}
}

func TestFetchStatusForSitesPreservesRequestOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/first":
			time.Sleep(50 * time.Millisecond)
			w.WriteHeader(http.StatusCreated)
		case "/second":
			w.WriteHeader(http.StatusAccepted)
		case "/third":
			time.Sleep(20 * time.Millisecond)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	requests := []*SiteStatusRequest{
		{DefaultURL: server.URL + "/first"},
		{DefaultURL: server.URL + "/second"},
		{DefaultURL: server.URL + "/third"},
	}

	statuses, err := fetchStatusForSites(context.Background(), requests)
	if err != nil {
		t.Fatalf("fetching site statuses: %v", err)
	}

	if len(statuses) != len(requests) {
		t.Fatalf("status count = %d, want %d", len(statuses), len(requests))
	}

	wantCodes := []int{
		http.StatusCreated,
		http.StatusAccepted,
		http.StatusNoContent,
	}

	for i, want := range wantCodes {
		if statuses[i].Code != want {
			t.Fatalf(
				"status %d code = %d, want %d",
				i,
				statuses[i].Code,
				want,
			)
		}
	}
}

func TestMonitorWidgetUpdateAggregatesSiteState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthy":
			w.WriteHeader(http.StatusOK)
		case "/alternate":
			w.WriteHeader(http.StatusTeapot)
		case "/failing":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	widget := &monitorWidget{}
	widget.Sites = make([]monitorSite, 3)

	widget.Sites[0].SiteStatusRequest = &SiteStatusRequest{
		DefaultURL: server.URL + "/healthy",
	}

	widget.Sites[1].SiteStatusRequest = &SiteStatusRequest{
		DefaultURL: server.URL + "/alternate",
	}
	widget.Sites[1].AltStatusCodes = []int{http.StatusTeapot}

	widget.Sites[2].SiteStatusRequest = &SiteStatusRequest{
		DefaultURL: "https://example.invalid/display",
		CheckURL:   server.URL + "/failing",
	}
	widget.Sites[2].ErrorURL = "https://example.invalid/error"

	widget.update(context.Background())

	if !widget.HasFailing {
		t.Fatal("expected widget to report a failing site")
	}
	if !widget.Critical {
		t.Fatal("expected failing site to mark widget critical")
	}

	if widget.Sites[0].Status == nil {
		t.Fatal("healthy site status was not populated")
	}
	if widget.Sites[0].Status.Code != http.StatusOK {
		t.Fatalf(
			"healthy status code = %d, want %d",
			widget.Sites[0].Status.Code,
			http.StatusOK,
		)
	}
	if widget.Sites[0].URL != server.URL+"/healthy" {
		t.Fatalf(
			"healthy site URL = %q, want %q",
			widget.Sites[0].URL,
			server.URL+"/healthy",
		)
	}
	if widget.Sites[0].StatusText != "OK" {
		t.Fatalf("healthy status text = %q, want %q", widget.Sites[0].StatusText, "OK")
	}
	if widget.Sites[0].StatusStyle != "ok" {
		t.Fatalf("healthy status style = %q, want %q", widget.Sites[0].StatusStyle, "ok")
	}

	if widget.Sites[1].Status == nil {
		t.Fatal("alternate site status was not populated")
	}
	if widget.Sites[1].Status.Code != http.StatusTeapot {
		t.Fatalf(
			"alternate status code = %d, want %d",
			widget.Sites[1].Status.Code,
			http.StatusTeapot,
		)
	}
	if widget.Sites[1].StatusText != "OK" {
		t.Fatalf(
			"alternate status text = %q, want %q",
			widget.Sites[1].StatusText,
			"OK",
		)
	}
	if widget.Sites[1].StatusStyle != "ok" {
		t.Fatalf(
			"alternate status style = %q, want %q",
			widget.Sites[1].StatusStyle,
			"ok",
		)
	}

	if widget.Sites[2].Status == nil {
		t.Fatal("failing site status was not populated")
	}
	if widget.Sites[2].Status.Code != http.StatusServiceUnavailable {
		t.Fatalf(
			"failing status code = %d, want %d",
			widget.Sites[2].Status.Code,
			http.StatusServiceUnavailable,
		)
	}
	if widget.Sites[2].URL != widget.Sites[2].ErrorURL {
		t.Fatalf(
			"HTTP failure site URL = %q, want error URL %q",
			widget.Sites[2].URL,
			widget.Sites[2].ErrorURL,
		)
	}
	if widget.Sites[2].StatusText != "Server Error" {
		t.Fatalf(
			"failing status text = %q, want %q",
			widget.Sites[2].StatusText,
			"Server Error",
		)
	}
	if widget.Sites[2].StatusStyle != "error" {
		t.Fatalf(
			"failing status style = %q, want %q",
			widget.Sites[2].StatusStyle,
			"error",
		)
	}
}

func TestMonitorWidgetUpdateUsesErrorURLForRequestError(t *testing.T) {
	const (
		defaultURL = "https://example.invalid/display"
		errorURL   = "https://example.invalid/error"
	)

	widget := &monitorWidget{}
	widget.Sites = make([]monitorSite, 1)

	widget.Sites[0].SiteStatusRequest = &SiteStatusRequest{
		DefaultURL: defaultURL,
		CheckURL:   "://invalid",
	}
	widget.Sites[0].ErrorURL = errorURL

	widget.update(context.Background())

	if !widget.HasFailing {
		t.Fatal("expected request error to mark widget as failing")
	}
	if !widget.Critical {
		t.Fatal("expected request error to mark widget critical")
	}

	if widget.Sites[0].Status == nil {
		t.Fatal("site status was not populated")
	}
	if widget.Sites[0].Status.Error == nil {
		t.Fatal("expected site request error")
	}
	if widget.Sites[0].URL != errorURL {
		t.Fatalf("site URL = %q, want error URL %q", widget.Sites[0].URL, errorURL)
	}
	if widget.Sites[0].StatusStyle != "error" {
		t.Fatalf(
			"status style = %q, want %q",
			widget.Sites[0].StatusStyle,
			"error",
		)
	}
}

func TestMonitorWidgetSuccessfulUpdateClearsFailingState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	widget := &monitorWidget{
		widgetBase: widgetBase{Critical: true},
		HasFailing: true,
	}
	widget.Sites = make([]monitorSite, 1)

	widget.Sites[0].SiteStatusRequest = &SiteStatusRequest{
		DefaultURL: server.URL,
	}

	widget.update(context.Background())

	if widget.HasFailing {
		t.Fatal("expected successful update to clear failing state")
	}
	if widget.Critical {
		t.Fatal("expected successful update to clear critical state")
	}

	if widget.Sites[0].Status == nil {
		t.Fatal("site status was not populated")
	}

	if widget.Sites[0].Status.Code != http.StatusOK {
		t.Fatalf(
			"status code = %d, want %d",
			widget.Sites[0].Status.Code,
			http.StatusOK,
		)
	}
}

func TestMonitorWidgetStyles(t *testing.T) {
	sites := []monitorSite{
		{
			SiteStatusRequest: &SiteStatusRequest{},
			Status:            &siteStatus{Code: http.StatusOK},
			URL:               "https://healthy.example.invalid",
			Title:             "Healthy",
			Description:       "Healthy service",
			StatusText:        "OK",
			StatusStyle:       "ok",
		},
		{
			SiteStatusRequest: &SiteStatusRequest{},
			Status:            &siteStatus{Code: http.StatusServiceUnavailable},
			URL:               "https://failing.example.invalid",
			Title:             "Failing",
			Description:       "Failing service",
			StatusText:        "Server Error",
			StatusStyle:       "error",
		},
	}

	for _, tc := range []struct {
		name            string
		style           string
		showFailingOnly bool
		wantClass       string
		notClass        string
		wantHealthy     bool
	}{
		{name: "default", wantClass: "dynamic-columns", notClass: "monitor-grid-card", wantHealthy: true},
		{name: "compact", style: "compact", wantClass: "list-gap-8", notClass: "monitor-grid-card", wantHealthy: true},
		{name: "grid-cards", style: "grid-cards", wantClass: "monitor-grid-card", notClass: "dynamic-columns", wantHealthy: true},
		{name: "grid-cards-failing-only", style: "grid-cards", showFailingOnly: true, wantClass: "monitor-grid-card", notClass: "dynamic-columns", wantHealthy: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			widget := &monitorWidget{
				Style:           tc.style,
				ShowFailingOnly: tc.showFailingOnly,
				HasFailing:      true,
				Sites:           sites,
			}
			widget.ContentAvailable = true

			html := string(widget.Render())
			if !strings.Contains(html, tc.wantClass) {
				t.Fatalf("rendered HTML missing %q: %s", tc.wantClass, html)
			}
			if strings.Contains(html, tc.notClass) {
				t.Fatalf("rendered HTML unexpectedly contains %q: %s", tc.notClass, html)
			}
			if tc.style == "grid-cards" {
				healthyLink := `href="https://healthy.example.invalid"`
				if got := strings.Contains(html, healthyLink); got != tc.wantHealthy {
					t.Fatalf("healthy site rendered = %t, want %t: %s", got, tc.wantHealthy, html)
				}
				if !strings.Contains(html, `href="https://failing.example.invalid"`) {
					t.Fatalf("failing site missing from rendered HTML: %s", html)
				}
			} else {
				if got := strings.Contains(html, ">Healthy</a>"); got != tc.wantHealthy {
					t.Fatalf("healthy site rendered = %t, want %t: %s", got, tc.wantHealthy, html)
				}
				if !strings.Contains(html, ">Failing</a>") {
					t.Fatalf("failing site missing from rendered HTML: %s", html)
				}
			}
		})
	}
}

func TestMonitorFailureClassificationConsistency(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
	}{
		{"created", http.StatusCreated},
		{"no-content", http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetMonitorResourceCache(t)

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/healthy" {
					w.WriteHeader(http.StatusOK)
					return
				}
				w.WriteHeader(tc.code)
			}))
			defer server.Close()

			micro := &microMonitor{
				monitorWidget: monitorWidget{
					ShowFailingOnly: true,
					Sites: []monitorSite{
						{
							Title:             "Healthy service",
							SiteStatusRequest: &SiteStatusRequest{DefaultURL: server.URL + "/healthy"},
						},
						{
							Title:             "Checked service",
							SiteStatusRequest: &SiteStatusRequest{DefaultURL: server.URL + "/checked"},
						},
					},
				},
			}

			widget := &micro.monitorWidget

			if err := widget.initialize(); err != nil {
				t.Fatal(err)
			}

			for _, accepted := range []bool{false, true} {
				if accepted {
					widget.Sites[1].AltStatusCodes = []int{tc.code}
				}

				widget.update(context.Background())
				wantFailing := !accepted
				wantStyle := "error"
				if accepted {
					wantStyle = "ok"
				}

				if widget.Sites[1].StatusStyle != wantStyle {
					t.Errorf("accepted=%t: site style=%q, want %q", accepted, widget.Sites[1].StatusStyle, wantStyle)
				}

				if widget.HasFailing != wantFailing || widget.Critical != wantFailing {
					t.Errorf("accepted=%t: HasFailing=%t Critical=%t, want both %t", accepted, widget.HasFailing, widget.Critical, wantFailing)
				}

				for _, style := range []string{"", "compact", "grid-cards"} {
					widget.Style = style
					html := string(widget.Render())

					if strings.Contains(html, "Checked service") != wantFailing ||
						strings.Contains(html, "All sites are online") != accepted ||
						strings.Contains(html, "Healthy service") ||
						strings.Contains(html, `data-widget-status="critical"`) != wantFailing {
						t.Errorf("accepted=%t: unexpected filtered rendering for style %q", accepted, style)
					}
				}

				expanded := string(widget.RenderExpanded())
				if strings.Contains(expanded, "Checked service") != wantFailing ||
					strings.Contains(expanded, "All sites are online") != accepted ||
					strings.Contains(expanded, "Healthy service") {
					t.Errorf("accepted=%t: unexpected expanded rendering", accepted)
				}

				footer := string(micro.Render())
				if strings.Contains(footer, "Checked service") != wantFailing ||
					strings.Contains(footer, "All online") != accepted ||
					strings.Contains(footer, "Healthy service") {
					t.Errorf("accepted=%t: unexpected footer rendering", accepted)
				}

				items := micro.MicroItems(true)
				wantLabel := "Checked service"
				if accepted {
					wantLabel = "All online"
				}
				if len(items) != 1 || items[0].Line1 != wantLabel || items[0].StatusStyle != wantStyle {
					t.Errorf("accepted=%t: unexpected status bar items: %+v", accepted, items)
				}
			}
		})
	}
}

func TestMonitorErrorURLClassificationAndRecovery(t *testing.T) {
	const (
		defaultURL = "https://example.invalid/service"
		errorURL   = "https://example.invalid/diagnostics"
	)

	for _, tc := range []struct {
		name        string
		code        int
		alternate   []int
		noErrorURL  bool
		wantFailing bool
	}{
		{name: "healthy", code: http.StatusOK},
		{name: "not found", code: http.StatusNotFound, wantFailing: true},
		{name: "server error", code: http.StatusInternalServerError, wantFailing: true},
		{name: "unavailable", code: http.StatusServiceUnavailable, wantFailing: true},
		{name: "unaccepted no content", code: http.StatusNoContent, wantFailing: true},
		{name: "accepted not found", code: http.StatusNotFound, alternate: []int{http.StatusNotFound}},
		{name: "accepted unavailable", code: http.StatusServiceUnavailable, alternate: []int{http.StatusServiceUnavailable}},
		{name: "no error URL", code: http.StatusServiceUnavailable, noErrorURL: true, wantFailing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetMonitorResourceCache(t)

			var responseCode atomic.Int32
			responseCode.Store(int32(tc.code))

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(int(responseCode.Load()))
			}))
			defer server.Close()

			micro := &microMonitor{
				monitorWidget: monitorWidget{
					Sites: []monitorSite{{
						Title: "Checked service",
						SiteStatusRequest: &SiteStatusRequest{
							DefaultURL: defaultURL,
							CheckURL:   server.URL,
						},
						ErrorURL:       errorURL,
						AltStatusCodes: tc.alternate,
					}},
				},
			}
			if tc.noErrorURL {
				micro.Sites[0].ErrorURL = ""
			}

			if err := micro.initialize(); err != nil {
				t.Fatal(err)
			}

			widget := &micro.monitorWidget

			// Cron-triggered refreshes request fresh provider data.
			// Exercise recovery without waiting for cache expiration.
			widget.cacheType = cacheTypeCron

			assertState := func(wantURL string, wantFailing bool) {
				t.Helper()

				site := &widget.Sites[0]
				if site.URL != wantURL {
					t.Fatalf("site URL = %q, want %q", site.URL, wantURL)
				}

				if widget.HasFailing != wantFailing || widget.Critical != wantFailing {
					t.Fatalf("HasFailing=%t Critical=%t, want both %t",
						widget.HasFailing, widget.Critical, wantFailing)
				}

				wantStyle := "ok"
				if wantFailing {
					wantStyle = "error"
				}
				if site.StatusStyle != wantStyle {
					t.Fatalf("status style = %q, want %q", site.StatusStyle, wantStyle)
				}

				wantLink := "href=\"" + wantURL + "\""

				for _, style := range []string{"", "compact", "grid-cards"} {
					widget.Style = style
					if !strings.Contains(string(widget.Render()), wantLink) {
						t.Errorf("style %q missing expected link %q", style, wantLink)
					}
				}

				if !strings.Contains(string(widget.RenderExpanded()), wantLink) {
					t.Error("expanded Monitor missing expected link")
				}

				if !strings.Contains(string(micro.Render()), wantLink) {
					t.Error("footer Monitor missing expected link")
				}

				items := micro.MicroItems(true)
				if len(items) != 1 || items[0].URL != wantURL || items[0].StatusStyle != wantStyle {
					t.Fatalf("unexpected Status Bar Monitor items: %+v", items)
				}
			}

			widget.update(context.Background())

			wantURL := defaultURL
			if tc.wantFailing && !tc.noErrorURL {
				wantURL = errorURL
			}
			assertState(wantURL, tc.wantFailing)

			responseCode.Store(http.StatusOK)
			widget.update(context.Background())
			assertState(defaultURL, false)
		})
	}
}
