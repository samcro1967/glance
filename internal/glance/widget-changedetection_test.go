package glance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestChangeDetectionRefreshDiscoversCurrentWatches(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit=%t", explicit), func(t *testing.T) {
			var newestVersion atomic.Int32
			var listings atomic.Int32
			newestVersion.Store(1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var err error
				switch r.URL.Path {
				case "/api/v1/watch":
					listings.Add(1)
					_, err = fmt.Fprintf(w, `{"watch-%d":{}}`, newestVersion.Load())
				case "/api/v1/watch/watch-1":
					_, err = fmt.Fprint(w, `{"title":"First watch","url":"https://example.test/first"}`)
				case "/api/v1/watch/watch-2":
					_, err = fmt.Fprint(w, `{"title":"Replacement watch","url":"https://example.test/replacement"}`)
				default:
					http.NotFound(w, r)
				}
				if err != nil {
					t.Errorf("writing fixture response for %s: %v", r.URL.Path, err)
				}
			}))
			defer server.Close()

			configuredWatches := ""
			if explicit {
				configuredWatches = "\n            watches: [watch-1]"
			}
			cfg, err := newConfigFromYAML([]byte(fmt.Sprintf(`pages:
  - name: Watches
    columns:
      - size: full
        widgets:
          - type: change-detection
            instance-url: %s%s
`, server.URL, configuredWatches)))
			if err != nil {
				t.Fatal(err)
			}
			widget := cfg.Pages[0].Columns[0].Widgets[0].(*changeDetectionWidget)
			check := func(expected string) {
				t.Helper()
				if len(widget.ChangeDetections) != 1 || widget.ChangeDetections[0].Title != expected {
					t.Fatalf("watches = %+v, want only %q", widget.ChangeDetections, expected)
				}
			}
			widget.update(context.Background())
			check("First watch")
			newestVersion.Store(2)
			widget.update(context.Background())
			if explicit {
				check("First watch")
				if got := listings.Load(); got != 0 {
					t.Errorf("explicit watches caused %d discovery requests", got)
				}
			} else {
				check("Replacement watch")
				if got := listings.Load(); got != 2 || len(widget.WatchUUIDs) != 0 {
					t.Errorf("discovery requests = %d, configured watches = %v", got, widget.WatchUUIDs)
				}
			}
		})
	}
}

func TestFetchWatchUUIDsFromChangeDetectionCancellation(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCanceled := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)

		select {
		case <-r.Context().Done():
			close(requestCanceled)
		case <-time.After(2 * time.Second):
			t.Error("server request context was not canceled")
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())

	result := make(chan error, 1)
	go func() {
		_, err := fetchWatchUUIDsFromChangeDetection(ctx, server.URL, "", 0, false, nil)
		result <- err
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("change detection watch list request did not reach server")
	}

	cancel()

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("expected canceled change detection watch list request to return an error")
		}

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation error, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("change detection watch list request did not stop after context cancellation")
	}

	select {
	case <-requestCanceled:
	case <-time.After(time.Second):
		t.Fatal("server did not observe change detection watch list request cancellation")
	}
}

func TestFetchWatchesFromChangeDetectionCancellation(t *testing.T) {
	requestStarted := make(chan struct{}, 1)
	requestCanceled := make(chan struct{}, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requestStarted <- struct{}{}:
		default:
		}

		select {
		case <-r.Context().Done():
			select {
			case requestCanceled <- struct{}{}:
			default:
			}
		case <-time.After(2 * time.Second):
			t.Error("server request context was not canceled")
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())

	result := make(chan error, 1)
	go func() {
		_, err := fetchWatchesFromChangeDetection(
			ctx,
			server.URL,
			server.URL,
			[]string{
				"watch-1",
				"watch-2",
				"watch-3",
				"watch-4",
				"watch-5",
				"watch-6",
				"watch-7",
				"watch-8",
				"watch-9",
				"watch-10",
				"watch-11",
				"watch-12",
				"watch-13",
				"watch-14",
				"watch-15",
				"watch-16",
			},
			"",
			0,
			false,
			nil,
		)
		result <- err
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("change detection watch request did not reach server")
	}

	cancel()

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("expected canceled change detection watches job to return an error")
		}

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation error, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("change detection watches job did not stop after context cancellation")
	}

	select {
	case <-requestCanceled:
	case <-time.After(time.Second):
		t.Fatal("server did not observe change detection watch request cancellation")
	}
}

func TestChangeDetectionHTTPPolicySendsHeadersAndTokenWins(t *testing.T) {
	const token = "dedicated-token"

	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)

		if got := r.Header.Get("X-Change-Test"); got != "present" {
			t.Errorf("X-Change-Test = %q, want present", got)
		}
		if got := r.Header.Get("X-Api-Key"); got != token {
			t.Errorf("X-Api-Key = %q, want dedicated token %q", got, token)
		}

		switch r.URL.Path {
		case "/api/v1/watch":
			_, _ = w.Write([]byte(`{"watch-1":{}}`))
		case "/api/v1/watch/watch-1":
			_, _ = w.Write([]byte(`{"title":"Test","open_link":"https://example.com","last_changed":2}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	headers := map[string]string{
		"X-Change-Test": "present",
		"X-Api-Key":     "header-must-not-win",
	}

	ids, err := fetchWatchUUIDsFromChangeDetection(
		context.Background(),
		server.URL,
		token,
		0,
		false,
		headers,
	)
	if err != nil {
		t.Fatalf("fetchWatchUUIDsFromChangeDetection: %v", err)
	}

	watches, err := fetchWatchesFromChangeDetection(
		context.Background(),
		server.URL,
		server.URL,
		ids,
		token,
		0,
		false,
		headers,
	)
	if err != nil {
		t.Fatalf("fetchWatchesFromChangeDetection: %v", err)
	}
	if len(watches) != 1 {
		t.Fatalf("watches = %d, want 1", len(watches))
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d, want 2", got)
	}
}

func TestFetchWatchesFromChangeDetectionUsesLinkURLOnlyForDiffLinks(t *testing.T) {
	var apiRequests atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiRequests.Add(1)
		if r.URL.Path != "/api/v1/watch/watch-1" {
			t.Errorf("API path=%q", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"title":"Test","open_link":"https://example.com","last_changed":5}`))
	}))
	defer apiServer.Close()

	var linkRequests atomic.Int32
	linkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		linkRequests.Add(1)
		http.Error(w, "link URL must not receive API requests", http.StatusInternalServerError)
	}))
	defer linkServer.Close()

	watches, err := fetchWatchesFromChangeDetection(
		context.Background(),
		apiServer.URL,
		linkServer.URL,
		[]string{"watch-1"},
		"",
		0,
		false,
		nil,
	)
	if err != nil {
		t.Fatalf("fetchWatchesFromChangeDetection: %v", err)
	}
	if len(watches) != 1 {
		t.Fatalf("watches=%d want=1", len(watches))
	}
	if got := apiRequests.Load(); got != 1 {
		t.Fatalf("API requests=%d want=1", got)
	}
	if got := linkRequests.Load(); got != 0 {
		t.Fatalf("link URL requests=%d want=0", got)
	}

	wantDiffURL := linkServer.URL + "/diff/watch-1?from_version=4"
	if got := watches[0].DiffURL; got != wantDiffURL {
		t.Fatalf("DiffURL=%q want=%q", got, wantDiffURL)
	}
}
