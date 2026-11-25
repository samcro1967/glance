package glance

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestConfigEditScalarLifecycleMatrix(t *testing.T) {
	const pageYAML = "pages:\n  - name: Home # page comment\n    columns:\n      - size: full\n"
	for _, fixture := range []struct {
		name, property, prefix string
		initial, edited        any
	}{
		{"boolean", "center-vertically", "", true, false},
		{"enumeration", "width", "", "slim", "wide"},
		{"text", "branding.app-name", "branding:\n  hide-footer: false # branding comment\n", "First name", "Second name"},
		{"integer", "widget-defaults.types.rss.limit", "widget-defaults:\n  types:\n    rss:\n      title: Sample # defaults comment\n", json.Number("2"), json.Number("3")},
		{"duration", "widget-defaults.global.cache", "widget-defaults:\n  global:\n    title: Sample # defaults comment\n", "30s", "1m"},
		{"color", "theme.page.overlay.color", "theme:\n  page:\n    overlay:\n      opacity: 0.25 # keep decimal\n", "120 25 50", "90 25 50"},
		{"decimal", "theme.page.overlay.opacity", "theme:\n  page:\n    overlay:\n      color: 120 25 50 # keep color\n", json.Number("0.25"), json.Number("0.5")},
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
