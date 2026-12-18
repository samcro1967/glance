package glance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRSSChannelURLTemplateRendering(t *testing.T) {
	tests := []struct {
		name       string
		style      string
		channelURL string
		newTab     bool
		wantLink   bool
	}{
		{name: "list valid channel", channelURL: "https://example.com/news", wantLink: true},
		{name: "list valid channel new tab", channelURL: "https://example.com/news", newTab: true, wantLink: true},
		{name: "list invalid channel", channelURL: ""},
		{name: "detailed valid channel", style: "detailed-list", channelURL: "https://example.com/news", wantLink: true},
		{name: "detailed valid channel new tab", style: "detailed-list", channelURL: "https://example.com/news", newTab: true, wantLink: true},
		{name: "detailed invalid channel", style: "detailed-list", channelURL: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			widget := &rssWidget{
				widgetBase: widgetBase{
					Type:              "rss",
					ContentAvailable:  true,
					OpenLinksInNewTab: tt.newTab,
				},
				Style: tt.style,
				Items: rssFeedItemList{
					{
						ChannelName: "Example Channel",
						ChannelURL:  tt.channelURL,
						Title:       "Example Article",
						Link:        "https://example.com/article",
					},
				},
			}

			rendered := string(widget.Render())
			if widget.Error != nil {
				t.Fatalf("RSS template rendering failed: %v", widget.Error)
			}

			if !strings.Contains(rendered, "Example Channel") {
				t.Fatalf("rendered RSS missing channel name: %s", rendered)
			}

			channelAnchor := "<a class=\"block text-truncate\" href=\"https://example.com/news\""
			channelSpan := "<span class=\"block text-truncate\">Example Channel</span>"

			if tt.wantLink {
				if !strings.Contains(rendered, channelAnchor) {
					t.Errorf("rendered RSS missing channel link: %s", rendered)
				}
				if strings.Contains(rendered, channelSpan) {
					t.Errorf("rendered RSS unexpectedly contains plain-text channel: %s", rendered)
				}
				if tt.newTab && !strings.Contains(rendered, "target=\"_blank\" rel=\"noreferrer\"") {
					t.Errorf("rendered RSS missing new-tab attributes: %s", rendered)
				}
			} else {
				if !strings.Contains(rendered, channelSpan) {
					t.Errorf("rendered RSS missing plain-text channel: %s", rendered)
				}
				if strings.Contains(rendered, channelAnchor) || strings.Contains(rendered, "href=\"\"") {
					t.Errorf("rendered RSS contains invalid channel link: %s", rendered)
				}
			}
		})
	}
}

const testRSSFeed = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
	<channel>
		<title>Test Feed</title>
		<link>https://example.com/</link>
		<description>Test feed</description>
		<item>
			<title>Test Item</title>
			<link>https://example.com/item</link>
			<description>Test description</description>
		</item>
	</channel>
</rss>`

func TestRSSFetchItemsFromFeedsSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(testRSSFeed))
	}))
	defer server.Close()

	widget := &rssWidget{
		FeedRequests: []rssFeedRequest{
			{URL: server.URL + "/feed"},
		},
		cachedFeeds: make(map[[32]byte]*cachedRSSFeed),
	}

	items, err := widget.fetchItemsFromFeeds(context.Background())
	if err != nil {
		t.Fatalf("fetchItemsFromFeeds returned unexpected error: %v", err)
	}

	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}

	if items[0].Title != "Test Item" {
		t.Fatalf("item title = %q, want %q", items[0].Title, "Test Item")
	}
}

func TestRSSFetchItemsFromFeedsPartialFailurePreservesContentAndCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(testRSSFeed))
		case "/bad":
			http.Error(w, "provider details must not appear", http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	widget := &rssWidget{
		FeedRequests: []rssFeedRequest{
			{URL: server.URL + "/good"},
			{URL: server.URL + "/bad"},
		},
		cachedFeeds: make(map[[32]byte]*cachedRSSFeed),
	}

	items, err := widget.fetchItemsFromFeeds(context.Background())
	if err == nil {
		t.Fatal("expected partial-content error")
	}

	if !errors.Is(err, errPartialContent) {
		t.Fatalf("error does not preserve partial-content classification: %v", err)
	}

	if errors.Is(err, errNoContent) {
		t.Fatalf("partial-content error unexpectedly classified as no-content: %v", err)
	}

	if len(items) != 1 {
		t.Fatalf("got %d successful items, want 1", len(items))
	}

	if items[0].Title != "Test Item" {
		t.Fatalf("item title = %q, want %q", items[0].Title, "Test Item")
	}

	expectedCause := "unexpected HTTP status 503 Service Unavailable"
	if !strings.Contains(err.Error(), expectedCause) {
		t.Fatalf("error missing representative cause %q: %v", expectedCause, err)
	}

	expectedCount := "failed 1 of 2 RSS feeds"
	if !strings.Contains(err.Error(), expectedCount) {
		t.Fatalf("error missing failure count %q: %v", expectedCount, err)
	}

	if strings.Contains(err.Error(), "provider details must not appear") {
		t.Fatalf("error exposed HTTP response body: %v", err)
	}

	if strings.Contains(err.Error(), server.URL) {
		t.Fatalf("error exposed RSS feed URL: %v", err)
	}
}

func TestRSSFetchItemsFromFeedsTotalFailurePreservesCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private provider response", http.StatusUnauthorized)
	}))
	defer server.Close()

	widget := &rssWidget{
		FeedRequests: []rssFeedRequest{
			{URL: server.URL + "/one"},
			{URL: server.URL + "/two"},
		},
		cachedFeeds: make(map[[32]byte]*cachedRSSFeed),
	}

	items, err := widget.fetchItemsFromFeeds(context.Background())
	if err == nil {
		t.Fatal("expected no-content error")
	}

	if !errors.Is(err, errNoContent) {
		t.Fatalf("error does not preserve no-content classification: %v", err)
	}

	if errors.Is(err, errPartialContent) {
		t.Fatalf("no-content error unexpectedly classified as partial-content: %v", err)
	}

	if items != nil {
		t.Fatalf("items = %#v, want nil", items)
	}

	expectedCause := "unexpected HTTP status 401 Unauthorized"
	if !strings.Contains(err.Error(), expectedCause) {
		t.Fatalf("error missing representative cause %q: %v", expectedCause, err)
	}

	expectedCount := "failed 2 of 2 RSS feeds"
	if !strings.Contains(err.Error(), expectedCount) {
		t.Fatalf("error missing failure count %q: %v", expectedCount, err)
	}

	if strings.Contains(err.Error(), "private provider response") {
		t.Fatalf("error exposed HTTP response body: %v", err)
	}

	if strings.Contains(err.Error(), server.URL) {
		t.Fatalf("error exposed RSS feed URL: %v", err)
	}
}

func TestRSSFetchItemsFromFeedsUsesFirstFailureAsRepresentativeCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/first":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/second":
			w.WriteHeader(http.StatusBadGateway)
		case "/good":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(testRSSFeed))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	widget := &rssWidget{
		FeedRequests: []rssFeedRequest{
			{URL: server.URL + "/first"},
			{URL: server.URL + "/second"},
			{URL: server.URL + "/good"},
		},
		cachedFeeds: make(map[[32]byte]*cachedRSSFeed),
	}

	_, err := widget.fetchItemsFromFeeds(context.Background())
	if err == nil {
		t.Fatal("expected partial-content error")
	}

	if !errors.Is(err, errPartialContent) {
		t.Fatalf("error does not preserve partial-content classification: %v", err)
	}

	if !strings.Contains(err.Error(), "failed 2 of 3 RSS feeds") {
		t.Fatalf("error missing failure count: %v", err)
	}

	if !strings.Contains(err.Error(), "first failure: unexpected HTTP status 429 Too Many Requests") {
		t.Fatalf("error missing first representative failure: %v", err)
	}

	if strings.Contains(err.Error(), "502 Bad Gateway") {
		t.Fatalf("error included additional failure instead of only representative cause: %v", err)
	}
}

func TestRSSFetchItemsFromFeedsCancellationPreservesClassificationAndCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	widget := &rssWidget{
		FeedRequests: []rssFeedRequest{
			{URL: "https://example.com/feed"},
		},
		cachedFeeds: make(map[[32]byte]*cachedRSSFeed),
	}

	_, err := widget.fetchItemsFromFeeds(ctx)
	if err == nil {
		t.Fatal("expected cancellation error")
	}

	if !errors.Is(err, errNoContent) {
		t.Fatalf("error does not preserve no-content classification: %v", err)
	}

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error does not preserve context cancellation: %v", err)
	}

	expected := fmt.Sprintf("%s: fetching RSS feeds: %s", errNoContent, context.Canceled)
	if err.Error() != expected {
		t.Fatalf("unexpected cancellation error:\n got: %q\nwant: %q", err.Error(), expected)
	}
}

func TestRSSFetchSendsConfiguredHeadersAndBasicAuth(t *testing.T) {
	const (
		username = "rss-user"
		password = "rss-pass"
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-RSS-Test"); got != "present" {
			t.Errorf("X-RSS-Test = %q, want present", got)
		}

		gotUsername, gotPassword, ok := r.BasicAuth()
		if !ok {
			t.Error("RSS request did not contain Basic Authentication")
		} else {
			if gotUsername != username {
				t.Errorf("username = %q, want %q", gotUsername, username)
			}
			if gotPassword != password {
				t.Errorf("password = %q, want %q", gotPassword, password)
			}
		}

		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(testRSSFeed))
	}))
	defer server.Close()

	request := rssFeedRequest{
		URL: server.URL + "/feed",
		Headers: map[string]string{
			"X-RSS-Test": "present",
		},
	}
	request.BasicAuth.Username = username
	request.BasicAuth.Password = password

	widget := &rssWidget{
		FeedRequests: []rssFeedRequest{request},
		cachedFeeds:  make(map[[32]byte]*cachedRSSFeed),
	}

	items, err := widget.fetchItemsFromFeeds(context.Background())
	if err != nil {
		t.Fatalf("fetchItemsFromFeeds: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
}

func TestRSSBrowserFeedValidation(t *testing.T) {
	cfg := browserTestConfig()

	cases := []struct {
		name  string
		feed  rssFeedRequest
		valid bool
	}{
		{"valid", rssFeedRequest{URL: "https://www.reddit.com/r/selfhosted/.rss", UsePlaywright: true}, true},
		{"ordinary HTTP unchanged", rssFeedRequest{URL: "http://example.com/feed"}, true},
		{"external domain", rssFeedRequest{URL: "https://example.com/r/selfhosted/.rss", UsePlaywright: true}, false},
		{"HTTP Reddit", rssFeedRequest{URL: "http://www.reddit.com/r/selfhosted/.rss", UsePlaywright: true}, false},
		{"URL credentials", rssFeedRequest{URL: "https://user:pass@www.reddit.com/r/selfhosted/.rss", UsePlaywright: true}, false},
		{"unexpected path", rssFeedRequest{URL: "https://www.reddit.com/login/", UsePlaywright: true}, false},
		{"encoded path", rssFeedRequest{URL: "https://www.reddit.com/r/%2e%2e/.rss", UsePlaywright: true}, false},
		{"query", rssFeedRequest{URL: "https://www.reddit.com/r/selfhosted/.rss?x=1", UsePlaywright: true}, false},
		{"headers", rssFeedRequest{URL: "https://www.reddit.com/r/selfhosted/.rss", UsePlaywright: true, Headers: map[string]string{"X-Test": "value"}}, false},
		{"insecure TLS", rssFeedRequest{URL: "https://www.reddit.com/r/selfhosted/.rss", UsePlaywright: true, AllowInsecure: true}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRSSBrowserFeed(tc.feed, cfg)
			if (err == nil) != tc.valid {
				t.Fatalf("validation error = %v, valid = %t", err, tc.valid)
			}
		})
	}
}

func TestRSSBrowserConfigurationAssigned(t *testing.T) {
	rss := &rssWidget{
		FeedRequests: []rssFeedRequest{
			{URL: "https://www.reddit.com/r/selfhosted/.rss", UsePlaywright: true},
		},
	}

	configureRedditBrowser(rss, browserTestConfig())

	if err := rss.initialize(); err != nil {
		t.Fatalf("RSS browser configuration failed: %v", err)
	}
	if rss.browserConfig.Endpoint != "http://playwright:9223" {
		t.Fatal("RSS widget did not receive shared Playwright configuration")
	}
}

func TestRSSCrossFeedDeduplication(t *testing.T) {
	feeds := map[string]string{
		"/unlinked-a": `<item><title>Note one</title><guid isPermaLink="false">1</guid></item>
			<item><title>Note two</title><guid isPermaLink="false">2</guid></item>
			<item><title>Note three</title><guid isPermaLink="false">3</guid></item>`,
		"/unlinked-b": `<item><title>Other note</title><guid isPermaLink="false">4</guid></item>`,
		"/shared-a": `<item><title>Discard first</title><link>https://example.com/changelog</link></item>
			<item><title>Discard second</title><link>https://example.com/changelog</link></item>
			<item><title>Unique A</title><link>https://example.com/a</link></item>`,
		"/shared-b": `<item><title>Later shared</title><link>https://example.com/changelog</link></item>
			<item><title>Unique B</title><link>https://example.com/b</link></item>`,
		"/invalid": `<item><title>Invalid first</title><link>javascript:alert(1)</link></item>
			<item><title>Invalid second</title><link>javascript:alert(2)</link></item>`,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feed, ok := feeds[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>Test feed</title><description>Fixture</description>%s</channel></rss>`, feed)
	}))
	defer server.Close()

	for _, tc := range []struct {
		name         string
		paths        []string
		excludeFirst []string
		want         []string
	}{
		{"unlinked-single-feed", []string{"/unlinked-a"}, nil, []string{"Note one", "Note two", "Note three"}},
		{"unlinked-multiple-feeds", []string{"/unlinked-a", "/unlinked-b"}, nil, []string{"Note one", "Note two", "Note three", "Other note"}},
		{"shared-link-single-feed", []string{"/shared-a"}, nil, []string{"Discard first", "Discard second", "Unique A"}},
		{"shared-link-multiple-feeds", []string{"/shared-a", "/shared-b"}, nil, []string{"Discard first", "Discard second", "Unique A", "Unique B"}},
		{"reversed-feed-precedence", []string{"/shared-b", "/shared-a"}, nil, []string{"Later shared", "Unique B", "Unique A"}},
		{"filtered-earlier-feed", []string{"/shared-a", "/shared-b"}, []string{"discard"}, []string{"Unique A", "Later shared", "Unique B"}},
		{"invalid-links", []string{"/invalid"}, nil, []string{"Invalid first", "Invalid second"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			widget := &rssWidget{}

			for _, path := range tc.paths {
				widget.FeedRequests = append(widget.FeedRequests, rssFeedRequest{URL: server.URL + path})
			}
			widget.FeedRequests[0].Exclude = tc.excludeFirst

			if err := widget.initialize(); err != nil {
				t.Fatal(err)
			}

			items, err := widget.fetchItemsFromFeeds(context.Background())
			if err != nil {
				t.Fatal(err)
			}

			titles := make([]string, 0, len(items))
			for _, item := range items {
				titles = append(titles, item.Title)
			}

			if strings.Join(titles, "|") != strings.Join(tc.want, "|") {
				t.Errorf("titles = %v, want %v", titles, tc.want)
			}
		})
	}
}

func TestRSSLinklessArticleRendering(t *testing.T) {
	micro := &microRSS{}
	widget := &micro.rssWidget
	widget.ContentAvailable = true
	widget.OpenLinksInNewTab = true
	widget.Items = rssFeedItemList{
		{
			Title:       "Unlinked article",
			ChannelName: "Test channel",
		},
		{
			Title:       "Linked article",
			ChannelName: "Test channel",
			Link:        "https://example.com/article",
		},
	}

	check := func(t *testing.T, html string) {
		t.Helper()

		if !strings.Contains(html, "Unlinked article") || !strings.Contains(html, "Linked article") {
			t.Errorf("article title missing: %s", html)
		}

		if strings.Contains(html, `href=""`) || strings.Contains(html, "ZgotmplZ") {
			t.Errorf("invalid article link rendered: %s", html)
		}

		if !strings.Contains(html, `href="https://example.com/article"`) {
			t.Errorf("valid article link missing: %s", html)
		}
	}

	for _, style := range []string{"", "detailed-list", "horizontal-cards", "horizontal-cards-2"} {
		t.Run("widget-"+style, func(t *testing.T) {
			widget.Style = style
			check(t, string(widget.Render()))
		})
	}

	t.Run("footer", func(t *testing.T) {
		check(t, string(micro.Render()))
	})

	t.Run("status-bar-items", func(t *testing.T) {
		items := micro.MicroItems(true)
		if len(items) != 2 ||
			items[0].URL != "" ||
			items[0].RSSTitle != "Unlinked article" ||
			items[1].URL != "https://example.com/article" ||
			items[1].RSSTitle != "Linked article" {
			t.Errorf("unexpected status bar items: %+v", items)
		}
	})
}
