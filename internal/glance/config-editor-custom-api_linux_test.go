package glance

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestConfigEditCustomAPISubrequestTimeout(t *testing.T) {
	const original = `widget-defaults:
  types:
    custom-api:
      timeout: ${GLANCE_EDITOR_TEST_INHERITED_TIMEOUT}
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: custom-api
            template: Static
            subrequests:
              first:
                url: https://fixture.invalid/first
                headers:
                  Authorization: synthetic-private-value
                timeout: 4s
              second:
                url: https://fixture.invalid/second
              anonymous:
                timeout: 8s
              commented:
                timeout: 8s # preserve
              empty: {} # preserve
`
	t.Setenv("GLANCE_EDITOR_TEST_INHERITED_TIMEOUT", "21s")
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", original)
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
	tree, err := configEditSyntaxTree(compiled.expanded.Contents)
	if err != nil {
		t.Fatal(err)
	}
	var timeoutFields []string
	for _, selector := range configEditorSelectors(compiled.config, nil) {
		name := selector.propertyName()
		if !strings.HasPrefix(name, "subrequests.") {
			continue
		}
		if selector.structure != "" {
			t.Fatalf("subrequest advertised a membership operation: %s", name)
		}
		timeoutFields = append(timeoutFields, name)
		if name == "subrequests.second.timeout" {
			property, err := describeConfigEdit(document, compiled, tree, selector)
			if err != nil || property.scalar.value != nil {
				t.Errorf("an omitted subrequest timeout should have a writable blank default, got %#v, %v", property.scalar.value, err)
			}
		}
	}
	if want := []string{"subrequests.anonymous.timeout", "subrequests.commented.timeout", "subrequests.empty.timeout", "subrequests.first.timeout", "subrequests.second.timeout"}; !slices.Equal(timeoutFields, want) {
		t.Fatalf("subrequest selectors = %v, want %v", timeoutFields, want)
	}

	base := configEditSelector{region: "widgets", widgets: []int{0}}
	leaf := func(request, property string) configEditSelector {
		selector := base
		selector.parts = []configEditStep{{key: "subrequests"}, {key: request}}
		selector.property = property
		return selector
	}
	operations := []configEditOperation{
		{leaf("first", "timeout"), "6s"},
		{leaf("second", "timeout"), "12s"},
	}
	candidate, err := buildConfigEditCandidate(document, operations)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("timeout: 4s", `timeout: "6s"`, "url: https://fixture.invalid/second\n", "url: https://fixture.invalid/second\n                timeout: \"12s\"\n").Replace(original)
	if string(candidate.post) != want {
		t.Fatal("timeout edit changed unrelated configuration bytes")
	}
	if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
		t.Fatal(err)
	}
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	reset, err := buildConfigEditCandidate(document, []configEditOperation{{leaf("second", "timeout"), configEditReset{}}})
	if err != nil || string(reset.post) != strings.Replace(original, "timeout: 4s", `timeout: "6s"`, 1) {
		t.Fatalf("reset did not restore the omitted timeout: %v", err)
	}
	soleReset, err := buildConfigEditCandidate(document, []configEditOperation{{leaf("anonymous", "timeout"), configEditReset{}}})
	if err != nil || string(soleReset.post) != strings.Replace(want, "anonymous:\n                timeout: 8s", "anonymous:\n                {}", 1) {
		t.Fatalf("reset did not preserve the existing subrequest key: %v", err)
	}
	if err := os.WriteFile(root, soleReset.post, 0o600); err != nil {
		t.Fatal(err)
	}
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	reinsert, err := buildConfigEditCandidate(document, []configEditOperation{
		{leaf("anonymous", "timeout"), "8s"},
		{leaf("empty", "timeout"), "5s"},
	})
	want = strings.NewReplacer(
		"anonymous:\n                timeout: 8s", "anonymous:\n                timeout: \"8s\"",
		"empty: {} # preserve", "empty:  # preserve\n                timeout: \"5s\"",
	).Replace(want)
	if err != nil || string(reinsert.post) != want {
		t.Fatalf("could not set a timeout again in existing empty entries: %v", err)
	}

	remove := leaf("first", configEditRemoveNamedEntry)
	remove.structure = configEditRemoveNamedEntry
	add := base
	add.parts = []configEditStep{{key: "subrequests"}}
	add.property, add.structure = configEditAddNamedEntry, configEditAddNamedEntry
	for _, op := range []configEditOperation{
		{leaf("absent", "timeout"), "12s"},
		{leaf("commented", "timeout"), configEditReset{}},
		{leaf("first", "body-type"), "json"},
		{leaf("first", "url"), "https://fixture.invalid/replacement"},
		{remove, true},
		{add, []any{"item", "name", "third", "settings", []any{"timeout", "10s"}}},
	} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{op}); err == nil {
			t.Errorf("accepted an operation outside the existing timeout leaf capability: %s", op.selector.propertyName())
		}
	}
}
