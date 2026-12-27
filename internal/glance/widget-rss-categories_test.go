package glance

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestRSSCategoryLengthCountsUnicodeCharacters(t *testing.T) {
	cyrillic := "Информационные технологии"
	cjk := strings.Repeat("界", 30)
	ascii := strings.Repeat("a", 30)
	categories := []string{"", strings.Repeat("a", 31), cyrillic, cjk + "界", cjk, ascii, "News", "Café", "日本語", "Seventh"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = fmt.Fprint(w, `<rss version="2.0"><channel><title>Feed</title><item><title>Item</title><link>https://example.com/1</link>`)
		for _, category := range categories {
			_, _ = fmt.Fprintf(w, "<category>%s</category>", category)
		}
		_, _ = fmt.Fprint(w, "</item></channel></rss>")
	}))
	defer server.Close()

	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprintf("hidden-%t", hidden), func(t *testing.T) {
			widget := &rssWidget{Style: "detailed-list", FeedRequests: []rssFeedRequest{{URL: server.URL, HideCategories: hidden}}}
			if err := widget.initialize(); err != nil {
				t.Fatal(err)
			}
			items, err := widget.fetchItemsFromFeeds(t.Context())
			if err != nil || len(items) != 1 {
				t.Fatalf("items = %#v, error = %v", items, err)
			}
			want := []string{cyrillic, cjk, ascii, "News", "Café", "日本語"}
			if hidden {
				want = nil
			}
			if !slices.Equal(items[0].Categories, want) {
				t.Fatalf("categories = %q, want %q", items[0].Categories, want)
			}
		})
	}
}
