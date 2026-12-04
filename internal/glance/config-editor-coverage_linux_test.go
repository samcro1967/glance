package glance

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestConfigEditScalarLifecycleMatrix(t *testing.T) {
	const pageYAML = "pages:\n  - name: Home # page comment\n    columns:\n      - size: full\n"
	for _, fixture := range []struct {
		name, property, prefix string
		initial, edited        any
	}{
		{"boolean", "center-vertically", "", true, false},
		{"project announcements", "branding.show-announcements", "branding:\n  hide-footer: false # keep branding comment\n", false, true},
		{"enumeration", "width", "", "slim", "wide"},
		{"text", "branding.app-name", "branding:\n  hide-footer: false # branding comment\n", "First name", "Second name"},
		{"integer", "widget-defaults.types.rss.limit", "widget-defaults:\n  types:\n    rss:\n      title: Sample # defaults comment\n", json.Number("2"), json.Number("3")},
		{"duration", "widget-defaults.global.cache", "widget-defaults:\n  global:\n    title: Sample # defaults comment\n", "30s", "1m"},
		{"color", "theme.page.overlay.color", "theme:\n  page:\n    overlay:\n      opacity: 0.25 # keep decimal\n", "120 25 50", "90 25 50"},
		{"decimal", "theme.page.overlay.opacity", "theme:\n  page:\n    overlay:\n      color: 120 25 50 # keep color\n", json.Number("0.25"), json.Number("0.5")},
		{"navigation URL", "widget-defaults.global.title-url", "widget-defaults:\n  global:\n    title: Sample # defaults comment\n", "https://example.org/first", "https://example.org/second"},
		{"icon", "widget-defaults.global.icon", "widget-defaults:\n  global:\n    title: Sample # defaults comment\n", "auto-invert di:glance.png", "mdi:home"},
		{"local background", "theme.page.background-image", "theme:\n  page:\n    background-position: center # keep\n", "/assets/first.png", "/assets/second.webp"},
		{"cache schedule", "widget-defaults.global.cache-cron", "widget-defaults:\n  global:\n    title: Sample # defaults comment\n", "15 6 * * *", "@daily"},
		{"decoration animation", "decorations.animation", "decorations:\n  enabled: false\n  theme: christmas # keep\n", true, false},
		{"decoration icon", "decorations.footer-left-icon", "decorations:\n  enabled: false\n  theme: custom\n  lights: false\n  footer-icons: false\n", "mdi:home", "twemoji:1f384"},
		{"footer capacity", "footer-micro-widgets.max-per-side", "footer-micro-widgets:\n  left:\n    - type: clock\n      position: 1\n", json.Number("3"), json.Number("4")},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			baseline := fixture.prefix + pageYAML
			root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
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
			index := slices.IndexFunc(selectors, func(selector configEditSelector) bool {
				return selector.structure == "" && selector.propertyName() == fixture.property
			})
			if index < 0 {
				t.Fatalf("no discovered selector for %s", fixture.property)
			}
			selector := selectors[index]
			for _, action := range []struct {
				name  string
				value any
			}{
				{"insert", fixture.initial}, {"replace", fixture.edited}, {"reset", configEditReset{}},
			} {
				candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, action.value}})
				if err != nil {
					t.Fatalf("%s %s: %v", action.name, fixture.property, err)
				}
				if action.name == "reset" {
					if string(candidate.post) != baseline {
						t.Fatal("restored configuration differs from its original bytes")
					}
				} else {
					_, _, scalar, ok := selector.resolve(candidate.compiled.config)
					if !ok || !configEditEqual(scalar.value, action.value) {
						t.Fatalf("%s did not reach compiled configuration: %v", action.name, scalar.value)
					}
				}
				// Exercise a fresh source capture for each phase; end-to-end
				// persistence and activation are covered by the HTTP tests.
				if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
					t.Fatal(err)
				}
				document, err = readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// Use real source selectors, not just a reflected scalar probe. The bookmark
// URL and icon share the same source proof and canonical compilation as all
// other settings. Variable-derived and credential-bearing URLs stay opaque.
func TestConfigEditSemanticScalarsInExistingCollection(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	t.Setenv("EDITOR_NAV_LINK", "https://example.org/expanded")
	baseline := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: bookmarks\n            groups:\n              - title: References\n                links:\n                  - title: 'One (sh:)'\n                    url: 'https://example.org/first' # keep\n                    icon: auto-invert di:glance.png\n                  - url: ${EDITOR_NAV_LINK}\n                  - url: https://example.org/?token=fixture\n                  - url: https://example.org/no-title # keep\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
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
	find := func(property string) configEditSelector {
		t.Helper()
		i := slices.IndexFunc(selectors, func(s configEditSelector) bool {
			return s.region == "widgets" && s.propertyName() == property && s.structure == ""
		})
		if i < 0 {
			t.Fatalf("missing selector %s", property)
		}
		return selectors[i]
	}
	link := find("groups[1].links[1].url")
	icon := find("groups[1].links[1].icon")
	title := find("groups[1].links[1].title")
	omittedTitle := find("groups[1].links[4].title")
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{
		{link, "https://example.org/second"}, {icon, "mdi:home"}, {title, "Two (si:)"}, {omittedTitle, "Docs: guide"},
	})
	want := strings.Replace(baseline, "https://example.org/first", "https://example.org/second", 1)
	want = strings.Replace(want, "auto-invert di:glance.png", `"mdi:home"`, 1)
	want = strings.Replace(want, "One (sh:)", "Two (si:)", 1)
	want += "                    title: \"Docs: guide\"\n"
	if err != nil || string(candidate.post) != want {
		t.Fatalf("semantic edit did not preserve the other source bytes: %v", err)
	}
	for _, op := range []configEditOperation{
		{link, "https://example.org/?token=fixture"}, {link, "javascript:alert(1)"}, {icon, "http://example.org/image.png"},
		{title, "${EDITOR_NAV_LINK}"}, {title, "<b>Docs</b>"}, {title, "https://example.org/title"},
	} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{op}); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("unsafe semantic value returned %v", err)
		}
	}
	for _, property := range []string{"groups[1].links[2].url", "groups[1].links[3].url"} {
		// A type can be discovered without establishing a writable source.
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{find(property), "https://example.org/second"}}); err == nil {
			t.Fatalf("protected value %s was editable", property)
		}
	}
}

func TestConfigEditFrameSourceRoundTrip(t *testing.T) {
	const baseline = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: iframe\n            source: 'https://example.org/first' # keep\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{0}, property: "source"}
	for _, rejected := range []string{"javascript:alert(1)", "https://example.org/?token=fixture"} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, rejected}}); err == nil {
			t.Fatal("unsafe frame source mutation accepted")
		}
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "https://example.org/second"}})
	if err != nil || string(candidate.post) != strings.Replace(baseline, "https://example.org/first", "https://example.org/second", 1) {
		t.Fatalf("frame source change did not preserve YAML: %v", err)
	}
	if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
		t.Fatal(err)
	}
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "https://example.org/first"}})
	if err != nil || string(restored.post) != baseline {
		t.Fatalf("frame source restoration: %v", err)
	}
}

func TestConfigEditSemanticMicroWidgetCreationAndRemoval(t *testing.T) {
	for _, fixture := range []struct {
		name, source     string
		appendTo, remove configEditSelector
	}{
		{"footer", "footer-micro-widgets:\n  left:\n    - type: clock\n      position: 1\npages:\n  - name: Home\n    columns:\n      - size: full\n", configEditSelector{scope: configEditorFooterScope, region: "left", structure: configEditAppendWidget}, configEditSelector{scope: configEditorFooterScope, region: "left", widgets: []int{1}, structure: configEditRemove}},
		{"status bar", "pages:\n  - name: Home\n    head-widgets:\n      - type: status-bar\n        widgets:\n          - type: clock\n    columns:\n      - size: full\n", configEditSelector{region: "head-widgets", widgets: []int{0}, structure: configEditAppendWidget}, configEditSelector{region: "head-widgets", widgets: []int{0, 1}, structure: configEditRemove}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", fixture.source)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{fixture.appendTo, []any{"link", "title", "Example", "url", "https://example.org/guide", "icon", "mdi:home", "same-tab", false}}})
			if err != nil {
				t.Fatalf("micro creation: %v", err)
			}
			if !strings.Contains(string(candidate.post), `url: "https://example.org/guide"`) || !strings.Contains(string(candidate.post), `icon: "mdi:home"`) || !strings.Contains(string(candidate.post), "same-tab: false") {
				t.Fatal("explicit creation settings lost")
			}
			if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
				t.Fatal(err)
			}
			document, err = readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			removed, err := buildConfigEditCandidate(document, []configEditOperation{{fixture.remove, true}})
			if err != nil || string(removed.post) != fixture.source {
				t.Fatalf("micro removal did not restore original source: %v", err)
			}
		})
	}
}

// Start without a theme mapping, then insert two leaves into the same absent
// branch. Reset one leaf, then the sole remaining branch, restoring all bytes.
func TestConfigEditMissingParentLifecycle(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	baseline := "pages:\n  - name: Home # keep\n    columns:\n      - size: full\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
	color := configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: "theme"}, {key: "page"}, {key: "overlay"}}, property: "color"}
	opacity := color
	opacity.property = "opacity"
	apply := func(ops ...configEditOperation) *configEditCandidate {
		t.Helper()
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := buildConfigEditCandidate(document, ops)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
			t.Fatal(err)
		}
		return candidate
	}
	candidate := apply(configEditOperation{color, "120 25 50"}, configEditOperation{opacity, json.Number("0.25")})
	want := "theme:\n  page:\n    overlay:\n      color: \"120 25 50\"\n      opacity: 0.25\n" + baseline
	if string(candidate.post) != want {
		t.Fatalf("unexpected grouped insertion: %s", candidate.post)
	}
	apply(configEditOperation{opacity, configEditReset{}})
	candidate = apply(configEditOperation{color, configEditReset{}})
	if string(candidate.post) != baseline {
		t.Fatal("missing parent reset did not restore the source")
	}
}

func TestConfigEditMissingParentRefusesAmbiguity(t *testing.T) {
	for _, prefix := range []string{"theme: {}\n", "theme: &theme\n  light: false\n", "theme:\n  page:\n    overlay: {}\n"} {
		t.Run(prefix, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+"pages:\n  - name: Home\n    columns:\n      - size: full\n")
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: "theme"}, {key: "page"}, {key: "overlay"}}, property: "opacity"}
			if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, json.Number("0.25")}}); err == nil {
				t.Fatal("ambiguous source accepted")
			}
		})
	}
}

func TestConfigEditNestedBookmarkCreation(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	baseline := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: clock # keep\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", structure: configEditAppendWidget}
	value := []any{"bookmarks", "groups", []any{[]any{"title", "References", "links", []any{[]any{"title", "Guide", "url", "https://example.org/guide", "same-tab", false}}}}}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
	if err != nil {
		t.Fatal(err)
	}
	want := baseline + "          - type: bookmarks\n            groups:\n              - title: \"References\"\n                links:\n                  - title: \"Guide\"\n                    url: \"https://example.org/guide\"\n                    same-tab: false\n"
	if string(candidate.post) != want {
		t.Fatalf("nested creation changed unexpected bytes: %s", candidate.post)
	}
	for _, value := range []any{
		[]any{"bookmarks", "groups", []any{[]any{"links", []any{[]any{"title", "Missing URL"}}}}},
		[]any{"bookmarks", "groups", []any{[]any{"links", []any{[]any{"url", "javascript:alert(1)"}}}}},
	} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}}); err == nil {
			t.Fatal("invalid nested input accepted")
		}
	}
}

func TestConfigEditConfiguredThemePreset(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	baseline := "theme:\n  presets:\n    evening:\n      light: false # keep\n      header:\n        radius: small\npages:\n  - name: Home\n    columns:\n      - size: full\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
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
	index := slices.IndexFunc(selectors, func(s configEditSelector) bool { return s.propertyName() == "theme.presets.evening.header.radius" })
	if index < 0 {
		t.Fatal("configured preset missing")
	}
	selector := selectors[index]
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "large"}})
	if err != nil || string(candidate.post) != strings.Replace(baseline, "radius: small", `radius: large`, 1) {
		t.Fatalf("preset edit: %v", err)
	}
	for _, builtin := range []string{"glance-dark", "glance-light"} {
		if slices.ContainsFunc(selectors, func(s configEditSelector) bool {
			return strings.HasPrefix(s.propertyName(), "theme.presets."+builtin+".")
		}) {
			t.Fatal("unconfigured built-in projected")
		}
	}
	// The last nested override can be reset without deleting the named preset.
	candidate, err = buildConfigEditCandidate(document, []configEditOperation{{selector, configEditReset{}}})
	if err != nil || string(candidate.post) != strings.Replace(baseline, "      header:\n        radius: small\n", "", 1) {
		t.Fatalf("nested preset reset: %v", err)
	}
}

func TestConfigEditScalarCollectionCreationAndAppend(t *testing.T) {
	const prefix = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: lobsters\n"
	for _, fixture := range []struct{ name, suffix, want string }{
		{"omitted", "", "            tags:\n              - \"go\"\n"},
		{"empty", "            tags: [] # keep\n", "            tags: [\"go\"] # keep\n"},
		{"empty-block", "            tags:\n              [] # keep\n", "            tags:\n              [\"go\"] # keep\n"},
		{"flow", "            tags: [rust  ] # keep\n", "            tags: [rust, \"go\"  ] # keep\n"},
		{"existing", "            tags:\n              - rust # keep\n", "            tags:\n              - rust # keep\n              - \"go\"\n"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+fixture.suffix)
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
			index := slices.IndexFunc(selectors, func(s configEditSelector) bool { return s.propertyName() == "tags.append-collection" })
			if index < 0 {
				t.Fatal("scalar list Add destination not discovered")
			}
			selector := selectors[index]
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, []any{"item", "value", "go"}}})
			if err != nil || string(candidate.post) != prefix+fixture.want {
				t.Fatalf("scalar-list append failed: %v", err)
			}
			for _, value := range []any{[]any{"item", "value", "${SECRET}"}, []any{"item", "value", true}, []any{"item", "unknown", "go"}} {
				if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}}); err == nil {
					t.Fatal("unsafe scalar-list insertion accepted")
				}
			}
			if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
				t.Fatal(err)
			}
			document, err = readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			undo := selector
			undo.structure = configEditResetCollection
			if fixture.name != "omitted" {
				undo.collection, undo.structure = true, configEditRemoveItem
				index := 1
				if fixture.name == "empty" || fixture.name == "empty-block" {
					index = 0
				}
				undo.parts = append(slices.Clone(selector.parts), configEditStep{index: index})
			}
			restored, err := buildConfigEditCandidate(document, []configEditOperation{{undo, true}})
			if err != nil || string(restored.post) != prefix+fixture.suffix {
				t.Fatalf("scalar-list inverse operation did not restore bytes: %v", err)
			}

		})
	}
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", prefix)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	appendWidget := configEditSelector{region: "widgets", structure: configEditAppendWidget}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{appendWidget, []any{"astrology", "sections", []any{"planets", "events"}}}})
	if err != nil || string(candidate.post) != prefix+"          - type: astrology\n            sections:\n              - \"planets\"\n              - \"events\"\n" {
		t.Fatalf("scalar list in generated widget failed: %v", err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{appendWidget, []any{"astrology", "sections", []any{"invalid-section"}}}}); err == nil {
		t.Fatal("canonical validation did not reject unknown section")
	}
}

func TestConfigEditRegisteredDefaultEntryLifecycle(t *testing.T) {
	for _, kind := range []string{"clock", "2048"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			baseline := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: clock\n            hide-header: true # instance override\n"
			root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
			read := func() *configEditDocument {
				t.Helper()
				document, err := readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
				return document
			}
			path := []configEditStep{{key: "widget-defaults"}, {key: "types"}}
			add := configEditSelector{scope: configEditorGlobalScope, parts: path, property: configEditAddNamedEntry, structure: configEditAddNamedEntry}
			candidate, err := buildConfigEditCandidate(read(), []configEditOperation{{add, []any{kind, "hide-header", false}}})
			key := kind
			if kind == "2048" {
				key = `"2048"`
			}
			want := "widget-defaults:\n  types:\n    " + key + ":\n      hide-header: false\n" + baseline
			if err != nil || string(candidate.post) != want {
				t.Fatalf("missing default entry insertion: %v", err)
			}
			if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := buildConfigEditCandidate(read(), []configEditOperation{{add, []any{kind, "hide-header", true}}}); err == nil {
				t.Fatal("duplicate widget defaults were accepted")
			}
			parts := append(slices.Clone(path), configEditStep{key: kind})
			field := configEditSelector{scope: configEditorGlobalScope, parts: parts, property: "hide-header"}
			candidate, err = buildConfigEditCandidate(read(), []configEditOperation{{field, true}})
			if err != nil || string(candidate.post) != strings.Replace(want, "hide-header: false", "hide-header: true", 1) {
				t.Fatalf("existing default edit disturbed unrelated settings: %v", err)
			}
			remove := configEditSelector{scope: configEditorGlobalScope, parts: parts, property: configEditRemoveNamedEntry, structure: configEditRemoveNamedEntry}
			candidate, err = buildConfigEditCandidate(read(), []configEditOperation{{remove, true}})
			if err != nil || string(candidate.post) != baseline {
				t.Fatalf("default entry removal did not restore source: %v", err)
			}
		})
	}
}

func TestConfigEditPageThemeLifecycle(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const fixture = "theme:\n  density: comfortable\npages:\n  - name: Home\n    columns:\n      - size: full # keep\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", fixture)
	apply := func(selector configEditSelector, value any) *configEditCandidate {
		t.Helper()
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
			t.Fatal(err)
		}
		return candidate
	}
	selector := configEditSelector{parts: []configEditStep{{key: "theme"}}, property: "density"}
	withTheme := apply(selector, "compact")
	effective, err := resolveTheme(&withTheme.compiled.config.Theme.themeProperties, &withTheme.compiled.config.Pages[0].Theme)
	if err != nil || effective.Density != "compact" || withTheme.compiled.config.Theme.Density != "comfortable" {
		t.Fatalf("page theme did not override global density: %v", err)
	}
	if got := apply(selector, configEditReset{}); string(got.post) != fixture {
		t.Fatalf("reset did not restore the exact original bytes: %q", got.post)
	}
	apply(selector, "compact")
	remove := configEditSelector{parts: selector.parts, property: configEditRemovePageTheme, structure: configEditRemovePageTheme}
	if got := apply(remove, true); string(got.post) != fixture {
		t.Fatalf("removal did not restore the exact original bytes: %q", got.post)
	}
}

func TestConfigEditNestedScalarListRoundTrip(t *testing.T) {
	const prefix = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: monitor\n            sites:\n              - title: Site\n                url: https://example.org/\n"
	for _, fixture := range []struct{ name, before, after string }{
		{"omitted", "", "                alt-status-codes:\n                  - 204\n"},
		{"empty", "                alt-status-codes: []\n", "                alt-status-codes: [204]\n"},
		{"block", "                alt-status-codes:\n                  - 201\n", "                alt-status-codes:\n                  - 201\n                  - 204\n"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+fixture.before)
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
			index := slices.IndexFunc(selectors, func(s configEditSelector) bool {
				return s.propertyName() == "sites[1].alt-status-codes.append-collection"
			})
			if index < 0 {
				t.Fatal("nested scalar list was not discovered")
			}
			selector := selectors[index]
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, []any{"item", "value", json.Number("204")}}})
			// For an absent nested list, the existing mapping anchor inserts
			// immediately after the first proven scalar, before the URL.
			expected := prefix + fixture.after
			if fixture.name == "omitted" {
				expected = strings.Replace(prefix, "                url:", fixture.after+"                url:", 1)
			}
			if err != nil || string(candidate.post) != expected {
				t.Fatalf("nested scalar list insertion failed: %v", err)
			}
			if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
				t.Fatal(err)
			}
			document, err = readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			undo := selector
			undo.structure = configEditResetCollection
			if fixture.name != "omitted" {
				undo.collection, undo.structure = true, configEditRemoveItem
				index := 0
				if fixture.name == "block" {
					index = 1
				}
				undo.parts = append(slices.Clone(selector.parts), configEditStep{index: index})
			}
			candidate, err = buildConfigEditCandidate(document, []configEditOperation{{undo, true}})
			if err != nil || string(candidate.post) != prefix+fixture.before {
				t.Fatalf("nested scalar list restoration failed: %v", err)
			}
		})
	}
}

func TestConfigEditNamedSettingsLifecycle(t *testing.T) {
	const page = "pages:\n  - name: Home\n    columns:\n      - size: full\n"
	for _, fixture := range []struct{ name, prefix, want, afterRemove string }{
		{"absent", "", "theme:\n  presets:\n    evening:\n      light: false\n", ""},
		{"parent", "theme:\n  light: true # keep\n", "theme:\n  light: true # keep\n  presets:\n    evening:\n      light: false\n", "theme:\n  light: true # keep\n"},
		{"existing", "theme:\n  presets:\n    morning:\n      light: true # keep\n", "theme:\n  presets:\n    evening:\n      light: false\n    morning:\n      light: true # keep\n", "theme:\n  presets:\n    morning:\n      light: true # keep\n"},
		{"empty with comment", "theme:\n  presets: {} # keep\n", "theme:\n  presets:  # keep\n    evening:\n      light: false\n", "theme:\n  presets:  # keep\n    {}\n"},
		{"empty CRLF", "theme:\r\n  presets: {} # keep\r\n", "theme:\r\n  presets:  # keep\r\n    evening:\r\n      light: false\r\n", "theme:\r\n  presets:  # keep\r\n    {}\r\n"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", fixture.prefix+page)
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
			i := slices.IndexFunc(selectors, func(s configEditSelector) bool { return s.propertyName() == "theme.presets.add-named-entry" })
			if i < 0 {
				t.Fatal("named preset creation selector unavailable")
			}
			add := selectors[i]
			for _, name := range []string{"glance-dark", "glance-light", "default", "Uppercase", "${SECRET}"} {
				if _, err := buildConfigEditCandidate(document, []configEditOperation{{add, []any{"item", "name", name, "settings", []any{"light", false}}}}); err == nil {
					t.Fatal("invalid or reserved preset name accepted")
				}
			}
			for _, pairs := range [][]any{{}, {"header", []any{}}, {"custom-css-file", "/assets/private.css"}, {"unknown", true}, {"density", "invalid"}} {
				if _, err := buildConfigEditCandidate(document, []configEditOperation{{add, []any{"item", "name", "evening", "settings", pairs}}}); err == nil {
					t.Fatal("invalid or protected preset settings accepted")
				}
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{add, []any{"item", "name", "evening", "settings", []any{"light", false}}}})
			if err != nil || string(candidate.post) != fixture.want+page {
				if err != nil {
					t.Fatalf("named insertion failed: %v", err)
				}
				t.Fatalf("named insertion source = %q, want %q", candidate.post, fixture.want+page)
			}
			if err = os.WriteFile(root, candidate.post, 0o600); err != nil {
				t.Fatal(err)
			}
			document, err = readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			remove := configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: "theme"}, {key: "presets"}, {key: "evening"}}, property: configEditRemoveNamedEntry, structure: configEditRemoveNamedEntry}
			candidate, err = buildConfigEditCandidate(document, []configEditOperation{{remove, true}})
			if err != nil || string(candidate.post) != fixture.afterRemove+page {
				t.Fatalf("named removal did not restore source: %v", err)
			}
			if fixture.name == "existing" {
				remove.parts[2].key = "morning"
				if _, err := buildConfigEditCandidate(document, []configEditOperation{{remove, true}}); err == nil {
					t.Fatal("commented preset removal accepted")
				}
			}
		})
	}
}

func TestConfigEditDockerDisplayOverrides(t *testing.T) {
	const baseline = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: docker-containers\n            containers:\n              retained:\n                name: Keep # unrelated\n                vendor-label: 'original'\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	edit := func(property, action string, parts ...configEditStep) configEditSelector {
		return configEditSelector{region: "widgets", widgets: []int{0}, parts: parts, property: property, structure: action}
	}
	containers := configEditStep{key: "containers"}
	review := configEditStep{key: "review"}
	add := edit(configEditAddNamedEntry, configEditAddNamedEntry, containers)
	for _, input := range [][]any{
		{"sock-path", "/var/run/docker.sock"},
		{"vendor-label", "fixture"},
		{"url", "https://secret:fixture@example.org/"},
	} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{add, []any{"item", "name", "review", "settings", input}}}); err == nil {
			t.Fatalf("accepted an excluded container label %q", input[0])
		}
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{edit(configEditRemoveNamedEntry, configEditRemoveNamedEntry, containers, configEditStep{key: "retained"}), true}}); err == nil {
		t.Fatal("removed a definition with an undisclosed label")
	}
	save := func(operation configEditOperation, want string) {
		t.Helper()
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{operation})
		if err != nil {
			t.Fatal(err)
		}
		if string(candidate.post) != want {
			t.Fatalf("source = %q, want %q", candidate.post, want)
		}
		if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
			t.Fatal(err)
		}
		document, err = readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
	}
	added := strings.Replace(baseline, "              retained:", "              review:\n                name: \"Review\"\n              retained:", 1)
	save(configEditOperation{add, []any{"item", "name", "review", "settings", []any{"name", "Review"}}}, added)
	changed := strings.Replace(added, "\"Review\"", "\"Updated\"", 1)
	save(configEditOperation{edit("name", "", containers, review), "Updated"}, changed)
	// Existing Docker examples use a plain YAML boolean in a string map.
	withPlainFlag := strings.Replace(changed, "                name: \"Updated\"\n", "                name: \"Updated\"\n                hide: false\n", 1)
	if err := os.WriteFile(root, []byte(withPlainFlag), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	save(configEditOperation{edit("hide", "", containers, review), "true"}, strings.Replace(withPlainFlag, "hide: false", "hide: true", 1))
	save(configEditOperation{edit(configEditRemoveNamedEntry, configEditRemoveNamedEntry, containers, review), true}, baseline)
}

func TestConfigEditNestedRegistryRoundTrip(t *testing.T) {
	const baseline = "pages:\n  - name: Home\n    head-widgets:\n      - type: clock # keep\n    columns:\n      - size: full\n"
	for _, action := range []string{configEditAppendWidget, configEditAdd} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "head-widgets", structure: action}
			if action == configEditAdd {
				selector.widgets = []int{0}
			}
			value := []any{"status-bar", "mode", "wrap", "widgets", []any{[]any{"link", "title", "Guide", "url", "https://example.org/guide"}}}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
			want := strings.Replace(baseline, "      - type: clock # keep\n", "      - type: clock # keep\n      - type: status-bar\n        mode: wrap\n        widgets:\n          - type: link\n            title: \"Guide\"\n            url: \"https://example.org/guide\"\n", 1)
			if err != nil || string(candidate.post) != want {
				t.Fatalf("nested registry creation: %v", err)
			}
			if err = os.WriteFile(root, candidate.post, 0o600); err != nil {
				t.Fatal(err)
			}
			document, err = readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			remove := configEditSelector{region: "head-widgets", widgets: []int{1}, structure: configEditRemove}
			candidate, err = buildConfigEditCandidate(document, []configEditOperation{{remove, true}})
			if err != nil || string(candidate.post) != baseline {
				t.Fatalf("nested registry removal did not restore bytes: %v", err)
			}
		})
	}
}

func TestConfigEditWidgetNamedSettingsRoundTrip(t *testing.T) {
	const baseline = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: custom-api\n            template: Static # keep\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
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
	i := slices.IndexFunc(selectors, func(s configEditSelector) bool { return s.propertyName() == "charts.add-named-entry" })
	if i < 0 {
		t.Fatal("named widget map creation unavailable")
	}
	add := selectors[i]
	for _, pairs := range [][]any{{"type", "invalid"}, {"height", json.Number("150")}, {"type", "line", "unknown", true}} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{add, []any{"item", "name", "editor-chart", "settings", pairs}}}); err == nil {
			t.Fatal("invalid chart creation accepted")
		}
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{add, []any{"item", "name", "editor-chart", "settings", []any{"type", "line", "height", json.Number("200")}}}})
	want := strings.Replace(baseline, "          - type: custom-api\n", "          - type: custom-api\n            charts:\n              editor-chart:\n                type: line\n                height: 200\n", 1)
	if err != nil || string(candidate.post) != want {
		t.Fatalf("named chart creation: %v", err)
	}
	if err = os.WriteFile(root, candidate.post, 0o600); err != nil {
		t.Fatal(err)
	}
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	property := add
	property.structure = ""
	property.property = "height"
	property.parts = append(slices.Clone(add.parts), configEditStep{key: "editor-chart"})
	candidate, err = buildConfigEditCandidate(document, []configEditOperation{{property, json.Number("250")}})
	if err != nil || string(candidate.post) != strings.Replace(want, "height: 200", "height: 250", 1) {
		t.Fatalf("named chart scalar edit: %v", err)
	}
	remove := property
	remove.structure = configEditRemoveNamedEntry
	remove.property = configEditRemoveNamedEntry
	candidate, err = buildConfigEditCandidate(document, []configEditOperation{{remove, true}})
	if err != nil || string(candidate.post) != baseline {
		t.Fatalf("named chart removal did not restore bytes: %v", err)
	}
}

func TestConfigEditCreatesWidgetWithNamedEntries(t *testing.T) {
	const baseline = "server:\n  config-inspector:\n    editor:\n      restricted-templates: true\npages:\n  - name: Home\n    head-widgets:\n      - type: clock # keep\n    columns:\n      - size: full\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	create := configEditSelector{region: "head-widgets", structure: configEditAppendWidget}
	entry := []any{"name", "overview", "settings", []any{"type", "line", "height", json.Number("200")}}
	add := func(items []any) (*configEditCandidate, error) {
		return buildConfigEditCandidate(document, []configEditOperation{{create, []any{"custom-api", "template", "<p>Fixture</p>", "charts", items}}})
	}
	for _, invalid := range [][]any{
		{},
		{entry, entry},
		{[]any{"name", "a: injected", "settings", []any{"type", "line"}}},
		{[]any{"name", "overview", "settings", []any{"type", "line", "url", "https://example.org/"}}},
	} {
		if _, err := add(invalid); err == nil {
			t.Fatal("invalid named creation accepted")
		}
	}
	candidate, err := add([]any{entry})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(baseline, "      - type: clock # keep\n", "      - type: clock # keep\n      - type: custom-api\n        template: \"\\u003cp\\u003eFixture\\u003c/p\\u003e\"\n        charts:\n          overview:\n            type: line\n            height: 200\n", 1)
	if string(candidate.post) != want {
		t.Fatalf("named creation source differs: %s", candidate.post)
	}
	if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
		t.Fatal(err)
	}
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	remove := configEditSelector{region: "head-widgets", widgets: []int{1}, structure: configEditRemove}
	candidate, err = buildConfigEditCandidate(document, []configEditOperation{{remove, true}})
	if err != nil || string(candidate.post) != baseline {
		t.Fatalf("could not remove the created widget and restore exact source: %v", err)
	}
}

// The registry audit uses generated required inputs, not a second creation
// schema. It distinguishes a blocked form, a rejected representative, and
// a real source-proven candidate. It never starts providers or modifies
// a deployment; all files are temporary synthetic fixtures.
type editorCreationAuditRow struct {
	Catalog, Type, Status, Reason string
	Restored                      bool
	Pairs                         []any `json:",omitempty"`
}

func editorAuditCreationPairs(fields []configEditorCreationField, depth int) ([]any, string) {
	if depth > configEditCreationDepth {
		return nil, "creation depth limit"
	}
	var pairs []any
	for _, field := range fields {
		if !field.Required {
			continue
		}
		var value any
		switch field.Kind {
		case "unavailable":
			return nil, field.Name + ": " + field.Reason
		case "mapping", "collection":
			child, reason := editorAuditCreationPairs(field.Children, depth+1)
			if reason != "" {
				return nil, field.Name + "." + reason
			}
			if field.Kind == "collection" {
				value = []any{child}
			} else {
				value = child
			}
		case "scalar-list":
			if len(field.Children) != 1 {
				return nil, field.Name + ": missing scalar item metadata"
			}
			item := field.Children[0]
			sample := editorCoverageSample(item.Kind, item.Options)
			if sample == nil {
				return nil, field.Name + ": no representative scalar sample"
			}
			value = []any{sample}
		case "widget-list":
			// Prefer a simple registered clock fixture, otherwise try each
			// available child whose required form inputs can be represented.
			options := slices.Clone(field.Options)
			if i := slices.Index(options, "clock"); i > 0 {
				options[0], options[i] = options[i], options[0]
			}
			for _, kind := range options {
				owner := configEditWidgetOwner(kind, field.Catalog == "micro")
				if !owner.IsValid() {
					continue
				}
				child, reason := editorAuditWidgetPairs(kind, field.Catalog == "micro", depth+1)
				if reason == "" {
					value = []any{append([]any{kind}, child...)}
					break
				}
			}
			if value == nil {
				return nil, field.Name + ": no representative child form"
			}
		default:
			value = editorCoverageSample(field.Kind, field.Options)
			if value == nil {
				return nil, field.Name + ": no representative control sample"
			}
		}
		pairs = append(pairs, field.Name, value)
	}
	return pairs, ""
}

// A few canonical validators accept alternative inputs rather than a single
// required field. These fixture values exercise an actual valid branch without
// imposing an incorrect requirement on the production creation metadata.
func editorAuditWidgetPairs(kind string, micro bool, depth int) ([]any, string) {
	owner := configEditWidgetOwner(kind, micro)
	pairs, reason := editorAuditCreationPairs(configEditCreationFields(owner), depth)
	if reason != "" {
		return nil, reason
	}
	set := func(name string, value any) {
		for i := 0; i < len(pairs); i += 2 {
			if pairs[i] == name {
				pairs[i+1] = value
				return
			}
		}
		pairs = append(pairs, name, value)
	}
	switch kind {
	case "astronomy":
		set("location", "Chicago, Illinois, US")
	case "horoscope":
		set("signs", []any{"aries"})
	case "docker":
		if micro {
			set("summary", true)
		}
	}
	return pairs, ""
}

func TestConfigEditorRegistryCreationAudit(t *testing.T) {
	output := os.Getenv("GLANCE_EDITOR_CREATION_AUDIT_PATH")
	fixture := os.Getenv("GLANCE_EDITOR_REGISTRY_FIXTURE")
	var fixturePages strings.Builder
	const pages = "pages:\n  - name: Home\n    columns:\n      - size: full\n"
	const head = "pages:\n  - name: Home\n    head-widgets:\n      - type: clock\n    columns:\n      - size: full\n"
	const footer = "footer-micro-widgets:\n  left:\n    - type: clock\n      position: 1\n" + pages
	const bar = "pages:\n  - name: Home\n    head-widgets:\n      - type: status-bar\n        widgets:\n          - type: clock\n    columns:\n      - size: full\n"
	var rows []editorCreationAuditRow
	for _, catalog := range []struct {
		name, baseline, marker, indent string
		micro                          bool
		kinds                          []string
		add, remove                    configEditSelector
	}{
		{"widget", head, "      - type: clock\n", "      ", false, slices.Sorted(maps.Keys(widgetRegistry)), configEditSelector{region: "head-widgets", structure: configEditAppendWidget}, configEditSelector{region: "head-widgets", widgets: []int{1}, structure: configEditRemove}},
		{"footer", footer, "      position: 1\n", "    ", true, slices.Sorted(maps.Keys(microWidgetRegistry)), configEditSelector{scope: configEditorFooterScope, region: "left", structure: configEditAppendWidget}, configEditSelector{scope: configEditorFooterScope, region: "left", widgets: []int{1}, structure: configEditRemove}},
		{"status-bar", bar, "          - type: clock\n", "          ", true, slices.Sorted(maps.Keys(microWidgetRegistry)), configEditSelector{region: "head-widgets", widgets: []int{0}, structure: configEditAppendWidget}, configEditSelector{region: "head-widgets", widgets: []int{0, 1}, structure: configEditRemove}},
	} {
		for _, kind := range catalog.kinds {
			t.Run(catalog.name+"/"+kind, func(t *testing.T) {
				row := editorCreationAuditRow{Catalog: catalog.name, Type: kind}
				restricted := !catalog.micro && kind == "custom-api"
				defer func() {
					rows = append(rows, row)
					// The formerly failing representatives must stay creatable.
					if !t.Skipped() && !t.Failed() && (restricted || kind == "astronomy" || kind == "horoscope" || catalog.micro && kind == "docker") && row.Status != "candidate-accepted" {
						t.Errorf("valid alternative not accepted: %s (%s)", row.Status, row.Reason)
					}
				}()
				owner := configEditWidgetOwner(kind, catalog.micro)
				pairs, reason := editorAuditWidgetPairs(kind, catalog.micro, 0)
				baseline := catalog.baseline
				if restricted {
					baseline = "server:\n  config-inspector:\n    editor:\n      restricted-templates: true\n" + baseline
					pairs, reason = []any{"template", "<p>Fixture content</p>"}, ""
				}
				if reason != "" {
					row.Status, row.Reason = "required-input-blocked", reason
					return
				}
				lines, ok := configEditCreationLines(owner, pairs)
				if restricted {
					lines, ok = configEditCreationLinesWithPolicy(configEditCreationWidgetFields(kind, false, true), pairs, 0, true)
				}
				if !ok {
					row.Status, row.Reason = "sample-encoding-rejected", "representative did not pass the typed encoder"
					return
				}
				dir := t.TempDir()
				requireEditRoot(t, dir)
				root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
				document, err := readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
				inputs, err := freezeConfigEditInputs(document)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := inputs.compile("", nil); err != nil {
					t.Fatal("creation audit baseline failed: ", err)
				}
				candidate, err := buildConfigEditCandidate(document, []configEditOperation{{catalog.add, append([]any{kind}, pairs...)}})
				if err != nil {
					// Compile the same synthetic representative outside the splice
					// planner to distinguish canonical rejection from source proof.
					insert := catalog.indent + "- type: " + configEditMappingKeyText(kind) + "\n"
					if catalog.name == "footer" {
						insert += catalog.indent + "  position: 2\n"
					}
					for _, line := range lines {
						insert += catalog.indent + "  " + line + "\n"
					}
					fixture := writeEditSourceFixture(t, dir, "candidate.yml", strings.Replace(baseline, catalog.marker, catalog.marker+insert, 1))
					parsed, parseErr := parseYAMLIncludesWithSources(fixture)
					if parseErr != nil {
						t.Fatal(parseErr)
					}
					compiled, compileErr := compileExpandedConfig(parsed, false)
					if compileErr == nil {
						compileErr = errors.Join(configValidationIssues(compiled)...)
					}
					if compileErr != nil {
						row.Status, row.Reason = "sample-canonical-rejected", strings.ReplaceAll(compileErr.Error(), dir, "<fixture>")
					} else {
						row.Status, row.Reason = "source-proof-rejected", err.Error()
					}
					return
				}
				row.Status, row.Reason = "candidate-accepted", "synthetic representative passed canonical and source validation; provider data availability is not tested"
				row.Pairs = pairs
				if restricted {
					row.Reason += "; uses the existing restricted-template opt-in"
				}
				if fixture != "" && catalog.name != "footer" {
					writeEditorRegistryPage(&fixturePages, catalog.name, kind, lines)
				}
				if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
					t.Fatal(err)
				}
				document, err = readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
				removed, err := buildConfigEditCandidate(document, []configEditOperation{{catalog.remove, true}})
				row.Restored = err == nil && string(removed.post) == baseline
				if !row.Restored {
					if err != nil {
						row.Reason += "; inverse source restoration rejected: " + err.Error()
					} else {
						row.Reason += "; inverse source restoration differs"
					}
					t.Error(row.Reason)
				}
			})
		}
	}
	if len(rows) != len(widgetRegistry)+2*len(microWidgetRegistry) {
		t.Fatal("registry creation inventory is incomplete")
	}
	if fixture != "" {
		if err := os.WriteFile(fixture, []byte(fixturePages.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if output == "" {
		return
	}
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Keep each sample on its own page so the browser can request page-scoped
// capabilities. Each instance comes from a candidate accepted by the real editor.
func writeEditorRegistryPage(output *strings.Builder, catalog, kind string, lines []string) {
	output.WriteString("- name: Coverage " + catalog + " " + kind + "\n")
	indent := "    "
	output.WriteString("  head-widgets:\n")
	if catalog == "status-bar" {
		output.WriteString("    - type: status-bar\n      widgets:\n")
		indent = "        "
	}
	output.WriteString(indent + "- type: " + configEditMappingKeyText(kind) + "\n")
	for _, line := range lines {
		output.WriteString(indent + "  " + line + "\n")
	}
	output.WriteString("  columns:\n    - size: full\n")
}

// Global presentation collections use the same selector and byte-splice
// planner as widget collections. The canonical Decorations validator owns
// the allowed colors, annual dates, and non-overlapping ranges.
func TestConfigEditDecorationCollectionRoundTrips(t *testing.T) {
	const pages = "pages:\n  - name: Home\n    columns:\n      - size: full\n"
	const custom = "decorations:\n  enabled: false\n  theme: custom\n  lights: false\n  footer-icons: false\n"
	const annual = "decorations:\n  enabled: true\n  theme: auto\n  schedule:\n    - theme: christmas\n      start: 12-01\n      end: 12-31\n"
	const nested = "decorations:\n  enabled: false\n  theme: auto\n  lights: false\n  footer-icons: false\n  schedule:\n    - theme: custom\n      start: 12-01\n      end: 12-31\n"
	for _, tc := range []struct {
		name, source, property string
		parts                  []configEditStep
		value, invalid         []any
		index                  int // -1 means remove the override rather than an item.
	}{
		{"omitted", custom, "decorations.light-colors", []configEditStep{{key: "decorations"}, {key: "light-colors"}}, []any{"item", "value", "#aabbcc"}, []any{"item", "value", "invalid"}, -1},
		{"empty", custom + "  light-colors: [] # keep\n", "decorations.light-colors", []configEditStep{{key: "decorations"}, {key: "light-colors"}}, []any{"item", "value", "#aabbcc"}, []any{"item", "value", "invalid"}, 0},
		{"populated", custom + "  light-colors: ['#112233'  ] # keep\n", "decorations.light-colors", []configEditStep{{key: "decorations"}, {key: "light-colors"}}, []any{"item", "value", "#aabbcc"}, []any{"item", "value", "invalid"}, 1},
		{"nested", nested, "decorations.schedule[1].light-colors", []configEditStep{{key: "decorations"}, {key: "schedule"}, {index: 0}, {key: "light-colors"}}, []any{"item", "value", "#aabbcc"}, []any{"item", "value", "invalid"}, -1},
		{"schedule", annual, "decorations.schedule", []configEditStep{{key: "decorations"}, {key: "schedule"}}, []any{"item", "theme", "halloween", "start", "10-01", "end", "10-31"}, []any{"item", "theme", "halloween", "start", "12-01", "end", "12-31"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			baseline := tc.source + pages
			root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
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
			i := slices.IndexFunc(selectors, func(s configEditSelector) bool {
				return s.scope == configEditorGlobalScope && s.propertyName() == tc.property+".append-collection"
			})
			if i < 0 {
				t.Fatal("decoration collection destination not discovered")
			}
			add := selectors[i]
			if _, err := buildConfigEditCandidate(document, []configEditOperation{{add, tc.invalid}}); err == nil {
				t.Fatal("canonical validator accepted an invalid decoration")
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{add, tc.value}})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(root, candidate.post, 0o600); err != nil {
				t.Fatal(err)
			}
			document, err = readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			undo := add
			undo.structure = configEditResetCollection
			if tc.index >= 0 {
				undo.collection = true
				undo.structure = configEditRemoveItem
				undo.parts = append(slices.Clone(tc.parts), configEditStep{index: tc.index})
			}
			restored, err := buildConfigEditCandidate(document, []configEditOperation{{undo, true}})
			if err != nil || string(restored.post) != baseline {
				t.Fatalf("decoration inverse did not restore bytes: %v", err)
			}
		})
	}
}

func TestConfigEditCacheScheduleSwitch(t *testing.T) {
	const baseline = "pages:\n  - name: Home\n    head-widgets:\n      - type: hacker-news\n        title: News # keep\n        cache: 5m\n    columns:\n      - size: full\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", baseline)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	cron := configEditSelector{region: "head-widgets", widgets: []int{0}, property: "cache-cron"}
	duration := cron
	duration.property = "cache"
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{cron, "@daily"}}); err == nil {
		t.Fatal("both cache modes accepted")
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{duration, configEditReset{}}, {cron, "@daily"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(candidate.post), "cache: 5m") || !strings.Contains(string(candidate.post), `cache-cron: "@daily"`) {
		t.Fatal("atomic schedule switch failed")
	}
	if !strings.Contains(string(candidate.post), "title: News # keep") {
		t.Fatal("unrelated comment changed")
	}
}
