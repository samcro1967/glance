package glance

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type projectTestDoer func(*http.Request) (*http.Response, error)

func (do projectTestDoer) Do(r *http.Request) (*http.Response, error)        { return do(r) }
func (do projectTestDoer) RoundTrip(r *http.Request) (*http.Response, error) { return do(r) }

const projectTestIndex = "# Project Announcements\n\nOfficial announcements and important notices from the\nGlance fork maintainer.\n\n| Published (UTC) | Title | Audience |\n| --- | --- | --- |\n"
const projectTestRow = "| 2026-12-03T22:00:00Z | [Welcome to Project Announcements](2026-12-03-welcome) | all |\n"
const projectTestPage = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets: []\n"

func projectTestReply(status int, body, tag string) *http.Response {
	header := make(http.Header)
	if tag != "" {
		header.Set("ETag", tag)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

func init() {
	// Existing application lifecycle tests may start a default-enabled runtime.
	// None of those tests should need GitHub or send a real Wiki request.
	projectAnnouncementClient = projectTestDoer(func(*http.Request) (*http.Response, error) {
		return projectTestReply(http.StatusOK, projectTestIndex, `"fixture"`), nil
	})
}

func TestProjectAnnouncementIndex(t *testing.T) {
	items, err := parseProjectIndex([]byte(projectTestIndex + projectTestRow))
	if err != nil || len(items) != 1 || items[0].URL != projectWikiURL+"2026-12-03-welcome" ||
		items[0].Title != "Welcome to Project Announcements" || items[0].Published.Location() != time.UTC {
		t.Fatalf("qualified Wiki input: %+v, %v", items, err)
	}
	if items, err := parseProjectIndex([]byte(projectTestIndex)); err != nil || len(items) != 0 {
		t.Fatalf("valid empty index: %+v, %v", items, err)
	}
	for name, candidate := range map[string]string{
		"missing":        "# no table",
		"ambiguous":      projectTestIndex + projectTestRow + "\n" + projectTestIndex,
		"missing cells":  projectTestIndex + strings.TrimSuffix(projectTestRow, "all |\n"),
		"bad separator":  strings.Replace(projectTestIndex, "---", "-x-", 1),
		"duplicate":      projectTestIndex + projectTestRow + projectTestRow,
		"unicode hyphen": projectTestIndex + strings.Replace(projectTestRow, "12-03-welcome", "12‐03-welcome", 1),
		"traversal":      projectTestIndex + strings.Replace(projectTestRow, "2026-12-03-welcome", "../wiki", 1),
		"encoded":        projectTestIndex + strings.Replace(projectTestRow, "2026-12-03-welcome", "%2e%2e", 1),
		"scheme":         projectTestIndex + strings.Replace(projectTestRow, "2026-12-03-welcome", "javascript:bad", 1),
		"query":          projectTestIndex + strings.Replace(projectTestRow, "2026-12-03-welcome", "wiki?tab", 1),
		"fragment":       projectTestIndex + strings.Replace(projectTestRow, "2026-12-03-welcome", "wiki#tab", 1),
		"invalid title":  projectTestIndex + strings.Replace(projectTestRow, "Welcome to Project Announcements", "<img>", 1),
		"long title":     projectTestIndex + strings.Replace(projectTestRow, "Welcome to Project Announcements", strings.Repeat("a", 241), 1),
		"local time":     projectTestIndex + strings.Replace(projectTestRow, "00Z", "00-06:00", 1),
		"audience":       projectTestIndex + strings.Replace(projectTestRow, "| all |", "| beta |", 1),
		"html comment":   "<!--\n" + projectTestIndex + projectTestRow + "-->",
		"oversized":      projectTestIndex + strings.Repeat("a", projectIndexBytes),
	} {
		t.Run(name, func(t *testing.T) {
			if items, err := parseProjectIndex([]byte(candidate)); err == nil || items != nil {
				t.Fatalf("accepted invalid index: %+v", items)
			}
		})
	}
	var input strings.Builder
	input.WriteString(projectTestIndex)
	for i := range 31 {
		fmt.Fprintf(&input, "| 2026-12-03T22:00:00Z | [Notice %d](notice-%02d) | %s |\n", i, i, []string{"all", "stable", "dev"}[i%3])
	}
	items, err = parseProjectIndex([]byte(input.String()))
	if err != nil {
		t.Fatal(err)
	}
	cache := projectAnnouncementCache{validated: time.Now(), items: items, attempted: true}
	for version, excluded := range map[string]string{"dev": "stable", testCurrentReleaseVersion: "dev"} {
		view := cache.snapshot(version, time.Now())
		if len(view.Items) != projectDisplayMax || view.Items[0].ID != "notice-00" {
			t.Fatalf("display order or limit: %+v", view)
		}
		for _, item := range view.Items {
			if item.Audience == excluded {
				t.Fatalf("wrong audience for %s: %+v", version, item)
			}
		}
	}
}

func TestProjectAnnouncementCache(t *testing.T) {
	ctx := context.Background()
	var cache projectAnnouncementCache
	if cache.snapshot("dev", time.Now()).Status != "loading" {
		t.Fatal("initial state is not loading")
	}
	request := func(expected string, response *http.Response) bool {
		return cache.refresh(ctx, projectTestDoer(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != projectIndexURL || r.Method != http.MethodGet ||
				r.Header.Get("If-None-Match") != expected || r.Header.Get("User-Agent") != "" ||
				r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Fatal("unexpected announcement request")
			}
			deadline, ok := r.Context().Deadline()
			if !ok || time.Until(deadline) > projectRequestTimeout {
				t.Fatal("request lacks bounded deadline")
			}
			return response, nil
		}))
	}
	if !request("", projectTestReply(304, "", "")) || cache.snapshot("dev", time.Now()).Status != "unavailable" {
		t.Fatal("accepted a 304 without a cached representation")
	}
	if !request("", projectTestReply(200, projectTestIndex+projectTestRow, `"first"`)) {
		t.Fatal("initial validated content failed to publish")
	}
	first := cache.validated
	if request(`"first"`, projectTestReply(304, "", `"first"`)) || !cache.validated.After(first) {
		t.Fatal("304 must refresh cache age without republishing unchanged data")
	}
	first = cache.validated
	if request(`"first"`, projectTestReply(200, projectTestIndex+projectTestRow+"| bad |", `"bad"`)) ||
		cache.validated != first || len(cache.items) != 1 || cache.etag != `"first"` {
		t.Fatal("invalid replacement damaged the existing cache")
	}
	rateLimited := projectTestReply(429, "", "")
	rateLimited.Header.Set("Retry-After", "600")
	request(`"first"`, rateLimited)
	if delay := time.Until(cache.next); delay < 9*time.Minute || delay > 12*time.Minute {
		t.Fatalf("unbounded or ignored Retry-After: %s", delay)
	}
	if !request(`"first"`, projectTestReply(200, projectTestIndex, `"empty"`)) || len(cache.items) != 0 || cache.etag != `"empty"` {
		t.Fatal("valid empty response did not withdraw the active list")
	}
	if _, expired := cache.schedule(cache.validated.Add(projectStaleLimit)); !expired || cache.etag != "" ||
		cache.snapshot("dev", time.Now()).Status != "unavailable" {
		t.Fatal("cache did not expire")
	}
	client := newProjectHTTPClient()
	calls := 0
	client.Transport = projectTestDoer(func(r *http.Request) (*http.Response, error) {
		calls++
		reply := projectTestReply(http.StatusFound, "", "")
		reply.Header.Set("Location", "https://other.invalid/")
		return reply, nil
	})
	if _, _, _, _, err := fetchProjectIndex(ctx, client, ""); err == nil || calls != 1 {
		t.Fatal("an unexpected redirect was followed")
	}
}

func TestProjectAnnouncementRuntimeOwnership(t *testing.T) {
	calls := make(chan context.Context, 2)
	doer := projectTestDoer(func(r *http.Request) (*http.Response, error) {
		calls <- r.Context()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	cfg, err := newConfigFromYAML([]byte(projectTestPage))
	if err != nil || !cfg.Branding.ShowAnnouncements {
		t.Fatalf("default unavailable: %v", err)
	}
	cache := &projectAnnouncementCache{next: time.Now().Add(-time.Second)}
	app, err := prepareApplication(cfg, applicationPreparation{projectAnnouncements: cache, projectClient: doer})
	if err != nil {
		t.Fatal(err)
	}
	runtime := app.newRuntime()
	defer runtime.stop()
	select {
	case <-calls:
		t.Fatal("prepared runtime made a request")
	default:
	}
	runtime.start()
	var request context.Context
	select {
	case request = <-calls:
	case <-time.After(time.Second):
		t.Fatal("active runtime did not request the index")
	}
	runtime.start()
	runtime.stop()
	if !errors.Is(request.Err(), context.Canceled) {
		t.Fatal("retired runtime left its request active")
	}
	off := *cfg
	off.Branding.ShowAnnouncements = false
	disabled, err := prepareApplication(&off, applicationPreparation{projectAnnouncements: cache, projectClient: doer})
	if err != nil {
		t.Fatal(err)
	}
	next := disabled.startRuntime()
	next.stop()
	select {
	case <-calls:
		t.Fatal("duplicate or disabled runtime made a request")
	default:
	}
}

func TestProjectAnnouncementDecompressionAndTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		compressed := gzip.NewWriter(w)
		_, _ = io.WriteString(compressed, strings.Repeat("a", projectIndexBytes+1))
		_ = compressed.Close()
	}))
	defer server.Close()
	asFixture := func(client *http.Client) projectTestDoer {
		return func(r *http.Request) (*http.Response, error) {
			req, err := http.NewRequestWithContext(r.Context(), r.Method, server.URL, nil)
			if err != nil {
				return nil, err
			}
			return client.Do(req)
		}
	}
	if _, _, _, _, err := fetchProjectIndex(context.Background(), asFixture(server.Client()), ""); err == nil ||
		!strings.Contains(err.Error(), "size or encoding") {
		t.Fatalf("compressed oversized body was accepted: %v", err)
	}
	if _, _, _, _, err := fetchProjectIndex(context.Background(), asFixture(newProjectHTTPClient()), ""); err == nil ||
		!strings.Contains(err.Error(), "certificate") {
		t.Fatalf("untrusted fixture certificate was accepted: %v", err)
	}
}

func TestProjectAnnouncementStorage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for _, value := range []string{`["first","both"]`, `["second","both"]`} {
		group.Go(func() {
			if err := store.put("alice", projectAnnouncementNamespace, projectAnnouncementStateID, json.RawMessage(value)); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	reopened, err := newPersonalStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.get("alice", projectAnnouncementNamespace, projectAnnouncementStateID)
	ids, ok := parseProjectAcknowledgments(got, personalStateMaxEntriesPerNamespace)
	slices.Sort(ids)
	if err != nil || !ok || !slices.Equal(ids, []string{"both", "first", "second"}) {
		t.Fatalf("concurrent writes or restart lost state: %s %v", got, err)
	}
	if _, err := reopened.get("bob", projectAnnouncementNamespace, projectAnnouncementStateID); !errors.Is(err, errPersonalStateNotFound) {
		t.Fatal("acknowledgment escaped the identity scope")
	}
	if err := store.put("alice", projectAnnouncementNamespace, projectAnnouncementStateID, json.RawMessage(`["../../outside"]`)); err == nil {
		t.Fatal("accepted malformed acknowledgment")
	}
	for i := range personalStateMaxEntriesPerNamespace - len(ids) {
		if err := store.put("alice", projectAnnouncementNamespace, projectAnnouncementStateID,
			json.RawMessage(fmt.Sprintf(`["item-%d"]`, i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.put("alice", projectAnnouncementNamespace, projectAnnouncementStateID, json.RawMessage(`["overflow"]`)); !errors.Is(err, errPersonalStateCapacityExceeded) {
		t.Fatalf("capacity must reject new state atomically: %v", err)
	}
}
