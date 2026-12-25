package glance

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPageDegradedStatusStream(t *testing.T) {
	var failed atomic.Bool
	var calls atomic.Int32

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if failed.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer provider.Close()

	app := newGlanceTestApplication(t, fmt.Sprintf(`
pages:
  - name: Home
    columns:
      - size: full
        widgets: []
  - name: Links
    propagate-degraded-status: true
    columns:
      - size: full
        widgets:
          - type: group
            widgets:
              - type: markdown
                source: Healthy tab
              - type: group
                widgets:
                  - type: monitor
                    sites:
                      - title: Service
                        url: %s
  - name: Disabled
    columns:
      - size: full
        widgets: []
`, provider.URL))

	links := app.slugToPage["links"]
	var monitor *monitorWidget
	for _, candidate := range collectRefreshWidgets(links.Columns[0].Widgets) {
		if w, ok := candidate.(*monitorWidget); ok {
			monitor = w
		}
	}
	if monitor == nil {
		t.Fatal("nested monitor missing")
	}

	sources := collectPageStatusSources(pagePointers(app.Config.Pages))
	if len(sources) != 1 || sources.snapshot()["links"] {
		t.Fatal("initial status is not healthy or disabled pages were included")
	}

	server := httptest.NewServer(app.router())
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		server.URL+"/api/live-updates?widget=&page-status=", nil)
	if err != nil {
		t.Fatal(err)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("SSE status: %d", response.StatusCode)
	}

	reader := bufio.NewReader(response.Body)
	expect := func(want string) {
		t.Helper()
		for {
			line, err := reader.ReadString(10)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(line, ":") || line == "\n" {
				continue
			}
			if line != "event: page-status\n" {
				t.Fatalf("unexpected SSE event: %q", line)
			}
			data, err := reader.ReadString(10)
			if err != nil || data != "data: "+want+"\n" {
				t.Fatalf("SSE data = %q, want %q, err = %v", data, want, err)
			}
			return
		}
	}

	expect(`{"links":false}`)

	refresh := func() {
		monitor.setNextUpdateTime(time.Time{})
		now := time.Now()
		refreshDueWidgetIfAvailable(context.Background(), monitor, &now, app.liveUpdates)
	}

	failed.Store(true)
	refresh()
	expect(`{"links":true}`)

	pageResponse := httptest.NewRecorder()
	app.router().ServeHTTP(pageResponse, httptest.NewRequest(http.MethodGet, "/home", nil))

	if pageResponse.Code != http.StatusOK ||
		!strings.Contains(pageResponse.Body.String(), "nav-item-degraded") ||
		!strings.Contains(pageResponse.Body.String(), `data-page-status="links"`) {
		t.Fatal("inactive degraded page missing initial navigation indicator")
	}

	failed.Store(false)

	key := monitorResourceRequestKey(monitor.Sites[0].SiteStatusRequest)
	monitorResourceCache.mu.Lock()
	entry := monitorResourceCache.entries[key]
	monitorResourceCache.mu.Unlock()
	if entry == nil {
		t.Fatal("expected cached Monitor resource")
	}
	entry.mu.Lock()
	entry.cached.timestamp = time.Now().Add(-2 * monitorResourceCacheDuration)
	entry.mu.Unlock()

	refresh()
	if calls.Load() != 2 {
		t.Fatalf("expected a fresh provider request, got %d calls", calls.Load())
	}
	expect(`{"links":false}`)

	if got := calls.Load(); got != 2 {
		t.Fatalf("provider calls = %d, expected only two scheduler refreshes", got)
	}
}

func TestPageDegradedStatusAggregationAndAuthorization(t *testing.T) {
	app, allowed, denied := stateAuthBoundaryTestApplication(t)
	app.defaultDashboard = app.dashboards[0]
	app.slugToDashboard = map[string]*dashboard{"admin": app.dashboards[1]}

	allowed.PropagateDegradedStatus = true
	denied.PropagateDegradedStatus = true

	first := newPresentationTestWidget()
	second := newPresentationTestWidget()
	private := newPresentationTestWidget()

	allowed.HeadWidgets = widgets{first}
	allowed.BottomWidgets = widgets{second}
	denied.HeadWidgets = widgets{private}

	session := authenticatedSession{AuthorizationIdentity: "test-user"}

	sources := app.authorizedPageStatusSources(session, "")
	if len(sources) != 1 || len(sources["home"]) != 2 {
		t.Fatal("authorized head and bottom widgets were not collected")
	}

	if len(app.authorizedPageStatusSources(session, "admin")) != 0 {
		t.Fatal("unauthorized dashboard status was disclosed")
	}

	refresh := func(w *presentationTestWidget, err error) bool {
		w.lockRefresh()
		defer w.unlockRefresh()
		w.err = err
		return refreshWidget(context.Background(), w, nil)
	}

	failure := errors.New("provider unavailable")

	if !refresh(first, failure) || !sources.snapshot()["home"] {
		t.Fatal("refresh failure did not degrade page")
	}

	if refresh(first, failure) {
		t.Fatal("unchanged failure produced another status transition")
	}

	refresh(second, failure)
	refresh(first, nil)

	if !sources.snapshot()["home"] {
		t.Fatal("one recovered widget cleared another widget failure")
	}

	if !refresh(second, nil) || sources.snapshot()["home"] {
		t.Fatal("full recovery did not clear the page status")
	}
}
