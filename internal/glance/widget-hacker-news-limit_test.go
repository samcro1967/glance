package glance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHackerNewsConfiguredLimit(t *testing.T) {
	for _, tt := range []struct {
		limit, available, wantRequests, wantPosts int
	}{
		{15, 100, 40, 15},
		{40, 100, 40, 40},
		{60, 100, 60, 60},
		{60, 12, 12, 12},
	} {
		t.Run(fmt.Sprintf("limit-%d/available-%d", tt.limit, tt.available), func(t *testing.T) {
			var requests atomic.Int32
			usePriorityTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/v0/topstories.json" {
					ids := make([]int, tt.available)
					for i := range ids {
						ids[i] = i + 1
					}
					body, err := json.Marshal(ids)
					if err != nil {
						return nil, err
					}
					return priorityJSONResponse(r, string(body)), nil
				}
				if id, ok := strings.CutPrefix(r.URL.Path, "/v0/item/"); ok {
					n, err := strconv.Atoi(strings.TrimSuffix(id, ".json"))
					if err != nil {
						return nil, err
					}
					requests.Add(1)
					return priorityJSONResponse(r, fmt.Sprintf(`{"id":%d,"title":"Post","score":1}`, n)), nil
				}
				return nil, fmt.Errorf("unexpected fixture request path %q", r.URL.Path)
			})
			widget := hackerNewsWidget{Limit: tt.limit}
			if err := widget.initialize(); err != nil {
				t.Fatal(err)
			}
			widget.update(t.Context())
			if len(widget.Posts) != tt.wantPosts || int(requests.Load()) != tt.wantRequests {
				t.Fatalf("posts = %d, requests = %d, want %d and %d", len(widget.Posts), requests.Load(), tt.wantPosts, tt.wantRequests)
			}
			if !widget.ContentAvailable {
				t.Fatal("successful refresh did not publish content")
			}
		})
	}
}
