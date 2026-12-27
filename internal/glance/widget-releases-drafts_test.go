package glance

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestGithubReleaseDraftFiltering(t *testing.T) {
	const draft = `{"tag_name":"v3.0","draft":true,"published_at":null}`
	const published = `{"tag_name":"v2.0-rc.1","published_at":"2026-12-01T10:00:00Z","html_url":"https://example.invalid/published"}`
	full := "[" + strings.TrimSuffix(strings.Repeat(draft+",", 100), ",") + "]"
	tests := []struct {
		name        string
		prereleases bool
		responses   []string
		want        string
		wantError   string
	}{
		{"stable", false, []string{strings.Replace(published, "v2.0-rc.1", "v2.0", 1)}, "v2.0", ""},
		{"ordinary", true, []string{"[" + published + "]"}, "v2.0-rc.1", ""},
		{"draft first", true, []string{"[" + draft + "]", "[" + draft + "," + published + "]"}, "v2.0-rc.1", ""},
		{"later page", true, []string{"[" + draft + "]", full, "[" + published + "]"}, "v2.0-rc.1", ""},
		{"only drafts", true, []string{"[" + draft + "]", "[" + draft + "]"}, "", "no published releases"},
		{"empty", true, []string{"[]"}, "", "no releases found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := "fixture-token"
			calls := 0
			usePriorityTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer "+token {
					t.Fatal("unexpected release request destination or authentication")
				}
				wantPath := "/repos/example/repo/releases"
				wantQuery := ""
				if !tt.prereleases {
					wantPath += "/latest"
				} else if calls == 0 {
					wantQuery = "per_page=1"
				} else {
					wantQuery = fmt.Sprintf("per_page=100&page=%d", calls)
				}
				if r.URL.Path != wantPath || r.URL.RawQuery != wantQuery {
					t.Fatalf("unexpected release request: %s?%s", r.URL.Path, r.URL.RawQuery)
				}
				if calls >= len(tt.responses) {
					t.Fatal("unexpected additional page request")
				}
				body := tt.responses[calls]
				calls++
				return priorityJSONResponse(r, body), nil
			})
			release, err := fetchLatestGithubRelease(t.Context(), &releaseRequest{Repository: "example/repo", IncludePreleases: tt.prereleases, token: &token})
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("error = %v, want %q", err, tt.wantError)
				}
			} else {
				wantTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
				if err != nil || release.Version != tt.want || !release.TimeReleased.Equal(wantTime) || release.NotesUrl != "https://example.invalid/published" {
					t.Fatalf("release = %#v, error = %v", release, err)
				}
			}
			if calls != len(tt.responses) {
				t.Fatalf("calls = %d, want %d", calls, len(tt.responses))
			}
		})
	}

	t.Run("bounded search", func(t *testing.T) {
		calls := 0
		usePriorityTransport(t, func(r *http.Request) (*http.Response, error) {
			calls++
			return priorityJSONResponse(r, full), nil
		})
		_, err := fetchLatestGithubRelease(t.Context(), &releaseRequest{Repository: "example/repo", IncludePreleases: true})
		if err == nil || !strings.Contains(err.Error(), "search limit reached") || calls != 11 {
			t.Fatalf("error = %v, calls = %d", err, calls)
		}
	})

	t.Run("page failure propagates", func(t *testing.T) {
		calls := 0
		failure := errors.New("fixture transport failure")
		usePriorityTransport(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return priorityJSONResponse(r, "["+draft+"]"), nil
			}
			return nil, failure
		})
		_, err := fetchLatestGithubRelease(t.Context(), &releaseRequest{Repository: "example/repo", IncludePreleases: true})
		if !errors.Is(err, failure) || calls != 2 {
			t.Fatalf("error = %v, calls = %d", err, calls)
		}
	})
}
