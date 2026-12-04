package glance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigEditIncludeReferenceRemoval(t *testing.T) {
	const prefix = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n"
	const first = "          $include: first.yml\n"
	const inline = "          - type: clock\n            title: Inline\n"
	const leaf = "- type: clock\n  title: First\n"
	for _, tc := range []struct{ name, before, after string }{
		{"inline sibling", first + inline, inline},
		{"shared leaf", first + first, first},
		{"last entry", first, "          []\n"},
		{"nested reference", "          $include: wrapper.yml\n" + inline, inline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+tc.before)
			writeEditSourceFixture(t, dir, "first.yml", leaf)
			writeEditSourceFixture(t, dir, "wrapper.yml", "$include: first.yml\n")
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditRemove}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
			if err != nil {
				t.Fatal(err)
			}
			if !candidate.graphEdit || len(candidate.changes) != 1 || candidate.changes[0].source.path != root || string(candidate.changes[0].post) != prefix+tc.after {
				t.Fatalf("expected a parent-only removal, got %+v", candidate.changes)
			}
			for name, want := range map[string]string{"first.yml": leaf, "wrapper.yml": "$include: first.yml\n"} {
				contents, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(contents) != want {
					t.Fatalf("included source %s changed", name)
				}
			}
		})
	}
	t.Run("shared partial include", func(t *testing.T) {
		dir := t.TempDir()
		requireEditRoot(t, dir)
		root := writeEditSourceFixture(t, dir, "glance.yml", prefix+first+first)
		writeEditSourceFixture(t, dir, "first.yml", leaf+"- type: clock\n  title: Second\n")
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditRemove}
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}}); !errors.Is(err, errConfigEditSource) {
			t.Fatalf("partial shared removal returned %v", err)
		}
	})
}

func TestConfigEditDashboardReferenceRemoval(t *testing.T) {
	const pages = "pages:\n  - name: Home\n    columns: [{size: full}]\n  - name: Other\n    columns: [{size: full}]\n"
	const block = "dashboards:\n  Default: [home]\n"
	for _, tc := range []struct {
		name, before, after string
		graph               bool
	}{
		{"direct include", block + "  $include: office.yml\n", block, true},
		{"commented membership", block + "  # Office dashboard\n  Office: # selected\n    # keep this note\n    - other # membership\n", block + "  # Office dashboard\n    # keep this note\n", false},
		{"comment between members", block + "  Office:\n    - home\n\n    # retain comment\n    - other\n  Remaining: [home]\n", block + "\n    # retain comment\n  Remaining: [home]\n", false},
		{"multiline flow membership", block + "  Office: [\n    home,\n    other\n  ]\n  Remaining: [home]\n", block + "  Remaining: [home]\n", false},
		{"commented nested include", block + "  # keep dashboard note\n  Office:\n    # keep membership note\n    $include: members.yml\n", block + "  # keep dashboard note\n    # keep membership note\n", true},
		{"nested membership include", block + "  Office:\n    $include: members.yml\n", block, true},
		{"flow last", "dashboards: {Default: [home], Office: [other]} # keep\n", "dashboards: {Default: [home]} # keep\n", false},
		{"flow first", "dashboards: {Office: [other], Default: [home]} # keep\n", "dashboards: {Default: [home]} # keep\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", pages+tc.before)
			writeEditSourceFixture(t, dir, "office.yml", "Office:\n  $include: members.yml\n")
			writeEditSourceFixture(t, dir, "members.yml", "- other\n")
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{dashboard: "Office", structure: configEditRemoveDashboard}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
			if err != nil {
				t.Fatal(err)
			}
			post := candidate.post
			if tc.graph {
				if !candidate.graphEdit || len(candidate.changes) != 1 || candidate.changes[0].source.path != root {
					t.Fatal("not a parent-only graph edit")
				}
				post = candidate.changes[0].post
			}
			if string(post) != pages+tc.after || len(candidate.compiled.config.Pages) != 2 {
				t.Fatalf("dashboard removal modified page definitions or unrelated bytes: %q", post)
			}
			for name, want := range map[string]string{"office.yml": "Office:\n  $include: members.yml\n", "members.yml": "- other\n"} {
				contents, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(contents) != want {
					t.Fatal("included dashboard source changed")
				}
			}
			inputs, err := freezeConfigEditInputs(document)
			if err != nil {
				t.Fatal(err)
			}
			baseline, err := inputs.compile("", nil)
			if err != nil {
				t.Fatal(err)
			}
			tree, err := configEditSyntaxTree(baseline.expanded.Contents)
			if err != nil {
				t.Fatal(err)
			}
			baseline.config.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{"Office": {}}
			if _, err := planConfigEditDashboard(document, baseline.config, tree, selector, true); !errors.Is(err, errConfigEditOperations) {
				t.Fatalf("named grant removal returned %v", err)
			}
			baseline.config.Auth.Access.Dashboards = nil
			baseline.config.Auth.Guest.Dashboards = map[string][]string{"Office": {"other"}}
			if _, err := planConfigEditDashboard(document, baseline.config, tree, selector, true); !errors.Is(err, errConfigEditOperations) {
				t.Fatalf("guest grant removal returned %v", err)
			}
			selector.dashboard = "Default"
			if _, err := planConfigEditDashboard(document, baseline.config, tree, selector, true); !errors.Is(err, errConfigEditOperations) {
				t.Fatalf("Default removal returned %v", err)
			}
		})
	}
}

func TestConfigEditOtherStructuralReferenceRemoval(t *testing.T) {
	const pages = "pages:\n  - name: Home\n    columns:\n      - size: full\n  - name: Other\n    columns:\n      - size: full\n"
	t.Run("membership", func(t *testing.T) {
		dir := t.TempDir()
		requireEditRoot(t, dir)
		const source = pages + "dashboards:\n  Default:\n    - home\n    $include: other.yml\n"
		root := writeEditSourceFixture(t, dir, "glance.yml", source)
		writeEditSourceFixture(t, dir, "other.yml", "- other\n")
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		selector := configEditSelector{dashboard: "Default", page: 1, structure: configEditDetachPage}
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
		if err != nil {
			t.Fatal(err)
		}
		if !candidate.graphEdit || len(candidate.changes) != 1 || string(candidate.changes[0].post) != strings.Replace(source, "    $include: other.yml\n", "", 1) || len(candidate.compiled.config.Pages) != 2 {
			t.Fatal("membership removal changed the definition")
		}
	})
	t.Run("empty column", func(t *testing.T) {
		dir := t.TempDir()
		requireEditRoot(t, dir)
		const source = "pages:\n  - name: Home\n    columns:\n      - size: full\n      $include: column.yml\n"
		root := writeEditSourceFixture(t, dir, "glance.yml", source)
		writeEditSourceFixture(t, dir, "column.yml", "- size: small\n")
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		selector := configEditSelector{column: 1, structure: configEditRemoveColumn}
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
		if err != nil {
			t.Fatal(err)
		}
		if !candidate.graphEdit || len(candidate.changes) != 1 || string(candidate.changes[0].post) != strings.Replace(source, "      $include: column.yml\n", "", 1) {
			t.Fatal("column removal did not detach its reference")
		}
	})
}

func TestConfigEditDashboardCommentedMembershipAppend(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const source = "pages:\n  - name: Home\n    columns: [{size: full}]\n  - name: Other\n    columns: [{size: full}]\ndashboards:\n  Default: [home]\n  Office:\n    # keep membership note\n    - other\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", source)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{scope: configEditDashboardScope, dashboard: "Office", structure: configEditAttachPage}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "0"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(candidate.post) != source+"    - \"home\"\n" {
		t.Fatalf("membership append changed unrelated bytes: %q", candidate.post)
	}
}
