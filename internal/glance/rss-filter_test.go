package glance

import (
	"gopkg.in/yaml.v3"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
)

func TestRSSFilterLiteralMatching(t *testing.T) {
	t.Parallel()
	cases := []struct {
		term, text string
		want       bool
	}{
		{"docker", "Docker Compose release", true},
		{"docker compose", "New DOCKER COMPOSE release", true},
		{"docker compose", "Docker and Compose", false},
		{"go", "Google browser", false},
		{"go", "Learning Go today", true},
		{"C++", "C++20 standard", true},
		{"C#", "C# language", true},
		{".NET", "Using .NET 9", true},
		{"self-hosted", "Self-Hosted news", true},
		{"AT&T", "AT&T announces fiber", true},
		{"café", "CAFÉ news", true},
		{"cat", "category", false},
		{"cat", "Cat: updates", true},
	}
	for _, tt := range cases {
		if got := rssLiteralPhraseMatch(tt.text, tt.term); got != tt.want {
			t.Errorf("match(%q, %q) = %v, want %v", tt.text, tt.term, got, tt.want)
		}
	}
}

func TestRSSFilterPrecedenceAndFields(t *testing.T) {
	t.Parallel()
	item := &gofeed.Item{Title: "Docker release", Description: "<p>Sponsored article about security</p>", Categories: []string{"Linux"}}
	cases := []struct {
		include, exclude []string
		want             bool
	}{
		{nil, nil, true},
		{[]string{"linux"}, nil, true},
		{[]string{"windows"}, nil, false},
		{nil, []string{"sponsored"}, false},
		{[]string{"docker"}, []string{"sponsored"}, false},
		{[]string{"security"}, []string{"tutorial"}, true},
	}
	for _, tt := range cases {
		if got := rssItemMatchesFilters(item, tt.include, tt.exclude); got != tt.want {
			t.Errorf("filters(%v,%v) = %v, want %v", tt.include, tt.exclude, got, tt.want)
		}
	}
}

func TestRSSFilteringBeforePerFeedLimit(t *testing.T) {
	feed := &gofeed.Feed{Title: "Test", Link: "https://example.com", Items: []*gofeed.Item{
		{Title: "Docker sponsored", Link: "https://example.com/1"},
		{Title: "Windows only", Link: "https://example.com/2"},
		{Title: "Docker security", Link: "https://example.com/3", Description: "<p>Useful update</p>"},
		{Title: "Docker release", Link: "https://example.com/4"},
	}}
	request := rssFeedRequest{URL: "https://example.com/feed", Limit: 1, Include: []string{"docker"}, Exclude: []string{"sponsored"}}
	got := transformRSSFeedItemsFiltered(request, feed, time.Now(), []string{"security", "release"}, nil)
	if len(got) != 1 || got[0].Title != "Docker security" {
		t.Fatalf("filtered items = %+v", got)
	}
	// Filtering cannot mutate the shared parsed feed cache.
	if len(feed.Items) != 4 {
		t.Fatalf("mutated feed items")
	}
	unfiltered := transformRSSFeedItems(rssFeedRequest{URL: request.URL, Limit: 2}, feed, time.Now())
	if len(unfiltered) != 2 || unfiltered[0].Title != "Docker sponsored" {
		t.Fatalf("unfiltered baseline changed: %+v", unfiltered)
	}
}

func TestRSSFilterValidation(t *testing.T) {
	for _, rule := range []string{"", " leading", "trailing ", "line\nbreak"} {
		if err := validateRSSFilterRules([]string{rule}, nil); err == nil {
			t.Errorf("accepted invalid rule %q", rule)
		}
	}
	for _, rule := range []string{"C++", "C#", ".NET", "AT&T", "self-hosted", "café"} {
		if err := validateRSSFilterRules([]string{rule}, nil); err != nil {
			t.Errorf("rejected %q: %v", rule, err)
		}
	}
}

func TestRSSFilterYAMLAndEditorDiscovery(t *testing.T) {
	var w rssWidget
	raw := `type: rss
include: [Docker, Linux]
exclude: [sponsored]
feeds:
  - url: https://example.com/rss
    include: [security]
    exclude: [beta]
`
	if err := yaml.Unmarshal([]byte(raw), &w); err != nil {
		t.Fatal(err)
	}
	if len(w.Include) != 2 || len(w.Exclude) != 1 || len(w.FeedRequests) != 1 || len(w.FeedRequests[0].Include) != 1 {
		t.Fatalf("incorrect YAML decoding: include=%v exclude=%v feeds=%d", w.Include, w.Exclude, len(w.FeedRequests))
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[rssWidget](), reflect.TypeFor[rssFeedRequest]()} {
		fields := configEditorFields()(typ)
		for _, key := range []string{"include", "exclude"} {
			field, ok := fields[key]
			if !ok || !configEditorFieldAllowed(key, field) || field.typeOf != reflect.TypeFor[[]string]() {
				t.Errorf("%v.%s is not a safe editable string list", typ, key)
			}
		}
	}
	for _, item := range []string{"C++", "C#", ".NET", "AT&T", "self-hosted"} {
		if !configEditorSafeText(item) {
			t.Errorf("editor cannot accept filtering example %q", item)
		}
	}
	var advertised bool
	for _, descriptor := range configInspectorSchema() {
		if descriptor.Type != "rss" || descriptor.Kind != "widget" {
			continue
		}
		for _, property := range descriptor.Properties {
			if property.Name == "include" && property.Exposure == "allowlisted" {
				advertised = true
			}
		}
	}
	if !advertised {
		t.Error("RSS filters missing from inspector schema")
	}
	if !strings.Contains(raw, "exclude:") {
		t.Fatal("fixture missing exclusions")
	}
}

func TestRSSFilterParsedRSSAndAtom(t *testing.T) {
	rss := `<rss version="2.0"><channel><title>RSS</title><link>https://example.com</link><description>x</description><item><title>Linux update</title><link>https://example.com/1</link><description><![CDATA[<p>C++ security fix</p>]]></description></item></channel></rss>`
	atom := `<feed xmlns="http://www.w3.org/2005/Atom"><title>Atom</title><id>https://example.com</id><updated>2026-01-01T00:00:00Z</updated><entry><title>Linux update</title><id>urn:1</id><link href="https://example.com/1"/><updated>2026-01-01T00:00:00Z</updated><summary type="html">C++ security fix</summary></entry></feed>`
	for name, raw := range map[string]string{"rss": rss, "atom": atom} {
		t.Run(name, func(t *testing.T) {
			feed, err := feedParser.ParseString(raw)
			if err != nil {
				t.Fatal(err)
			}
			got := transformRSSFeedItemsFiltered(rssFeedRequest{URL: "https://example.com/rss", Include: []string{"c++"}}, feed, time.Now(), []string{"linux"}, nil)
			if len(got) != 1 {
				t.Fatalf("expected one article, got %d", len(got))
			}
		})
	}
}

func TestRSSFilterEditorCreationAndRoundTrip(t *testing.T) {
	// The existing generic scalar-list editor must discover and quote rules
	// at both levels without introducing a parallel editor implementation.
	for _, owner := range []reflect.Value{reflect.ValueOf(&rssWidget{}), reflect.ValueOf(&rssFeedRequest{})} {
		lines, ok := configEditCreationLines(owner, []any{"include", []any{"Docker", "C++", ".NET"}, "exclude", []any{"sponsored", "AT&T"}})
		if !ok {
			t.Fatalf("filter list creation rejected for %v", owner.Type())
		}
		var node yaml.Node
		if err := yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &node); err != nil {
			t.Fatal(err)
		}
		raw := strings.Join(lines, "\n")
		if !strings.Contains(raw, "include:") || !strings.Contains(raw, "exclude:") || !strings.Contains(raw, "C++") {
			t.Fatalf("filters missing from editor output: %s", raw)
		}
	}
}
