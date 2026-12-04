package glance

import (
	"slices"
	"strings"
	"testing"
)

func TestConfigEditorBrowserTemplatePolicy(t *testing.T) {
	cases := []struct {
		kind  string
		value string
		valid bool
	}{
		{"search-engine-template", "duckduckgo", true},
		{"search-engine-template", "https://example.org/search?q={QUERY}", true},
		{"search-bang-template", "https://example.org/{QUERY}", true},
		{"search-bang-template", "https://example.org?q={QUERY}&again={QUERY}", true},
		{"search-bang-template", "https://{QUERY}.example.org/search", false},
		{"search-bang-template", "https://example.org?{QUERY}=foo", false},
		{"search-bang-template", "https://example.org?key=private&q={QUERY}", false},
		{"search-bang-template", "https://example.org/?q=!QUERY!", false},
		{"search-bang-template", "https://example.org/%24%7BKEY%7D/{QUERY}", false},
		{"search-bang-template", "https://example.org?q={QUERY}#private", false},
		{"hacker-news-comments-template", "https://example.org/item?id={POST-ID}", true},
		{"hacker-news-comments-template", "https://example.org/{POST-PATH}", false},
		{"reddit-comments-template", "https://old.reddit.com/{POST-PATH}", true},
		{"reddit-comments-template", "https://example.org/r/{SUBREDDIT}/{POST-ID}", true},
		{"reddit-comments-template", "https://user:pass@example.org/{POST-PATH}", false},
		{"video-link-template", "https://example.org/watch?v={VIDEO-ID}", true},
		{"video-link-template", "javascript:{VIDEO-ID}", false},
		{"video-link-template", "https://example.org/{POST-ID}", false},
	}
	for _, c := range cases {
		if _, ok := configEditorText(c.kind, c.value); ok != c.valid {
			t.Errorf("%s input %q accepted = %t, want %t", c.kind, c.value, ok, c.valid)
		}
	}
}

func TestConfigEditBrowserNavigationControls(t *testing.T) {
	const before = `pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: search # preserve
            bangs:
              - shortcut: '!go'
                url: 'https://example.org/?q={QUERY}'
          - type: bookmarks
            groups:
              - title: Reference
                links:
                  - title: Help
                    url: https://example.org/help
                    target: _blank
`
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", before)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := inputs.compile("", nil)
	if err != nil {
		t.Fatal(err)
	}
	selectors := configEditorSelectors(compiled.config, nil)
	var operations []configEditOperation
	for _, edit := range []struct{ property, value string }{
		{"bangs[1].url", "https://example.org/search?q={QUERY}"},
		{"search-engine", "https://example.org/search?q={QUERY}"},
		{"groups[1].links[1].target", "_self"},
	} {
		index := slices.IndexFunc(selectors, func(s configEditSelector) bool {
			return s.structure == "" && s.propertyName() == edit.property
		})
		if index < 0 {
			t.Fatalf("no selector for %s", edit.property)
		}
		_, _, scalar, ok := selectors[index].resolve(compiled.config)
		if !ok {
			t.Fatalf("cannot resolve %s", edit.property)
		}
		if _, ok := scalar.encode(edit.value, 0); !ok {
			t.Fatalf("cannot encode %s using %q (%v)", edit.property, scalar.kind, scalar.options)
		}
		operations = append(operations, configEditOperation{selectors[index], edit.value})
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{operations[0].selector, "https://example.org/?token=private"}}); err == nil {
		t.Fatal("accepted a literal search query value")
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{operations[2].selector, "arbitrary-window"}}); err == nil {
		t.Fatal("accepted an unlisted browser target")
	}
	candidate, err := buildConfigEditCandidate(document, operations)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(
		"type: search # preserve\n", "type: search # preserve\n            search-engine: \"https://example.org/search?q={QUERY}\"\n",
		"'https://example.org/?q={QUERY}'", "'https://example.org/search?q={QUERY}'",
		"target: _blank", "target: _self",
	).Replace(before)
	if string(candidate.post) != want {
		t.Fatalf("navigation edit did not preserve source bytes outside targeted operations:\n%s", candidate.post)
	}
}
