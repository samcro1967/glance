package glance

import (
	"errors"
	"testing"
)

// Retired structural actions must fail closed even when a client supplies an
// obsolete handle directly rather than using the advertised capability map.
func TestConfigEditRetiredStructuralActions(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: clock\n")
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{
		configEditDuplicate, configEditDuplicateItem, configEditCopyPage,
		configEditMoveColumn, configEditDuplicateTo, configEditMoveWidgetRange,
	} {
		t.Run(action, func(t *testing.T) {
			selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: action}
			if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}}); !errors.Is(err, errConfigEditOperations) {
				t.Fatalf("retired operation %q returned %v", action, err)
			}
		})
	}
}

func TestConfigEditorDoesNotAdvertiseRetiredOperations(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: clock\n")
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
	for _, selector := range selectors {
		if configEditRetiredStructure(selector.structure) {
			t.Fatalf("advertised retired operation %q", selector.structure)
		}
	}
}
