package glance

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestConfigEditReordersVerifiedSiblingSources(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const prefix = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n"
	const first = "          $include: first.yml\n"
	const second = "          $include: second.yml\n"
	const inline = "          - type: clock\n            title: Inline\n"
	const leaf = "- type: clock\n  title: First\n"
	writeEditSourceFixture(t, dir, "first.yml", leaf)
	writeEditSourceFixture(t, dir, "second.yml", "- type: clock\n  title: Second\n")
	for _, scenario := range []struct{ name, before, after string }{
		{"inline", first + "\n" + inline, inline + "\n" + first},
		{"includes", first + "\n" + second, second + "\n" + first},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+scenario.before)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditMoveDown}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
			if err != nil || !candidate.graphEdit || len(candidate.changes) != 1 || candidate.changes[0].source.path != root || string(candidate.changes[0].post) != prefix+scenario.after {
				t.Fatalf("verified include sibling reorder failed: %v", err)
			}
			if err := os.WriteFile(root, candidate.changes[0].post, 0600); err != nil {
				t.Fatal(err)
			}
			document, err = readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector.widgets, selector.structure = []int{1}, configEditMoveUp
			candidate, err = buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
			if err != nil || len(candidate.changes) != 1 || string(candidate.changes[0].post) != prefix+scenario.before {
				t.Fatalf("reverse include reorder failed: %v", err)
			}
			original, err := os.ReadFile(filepath.Join(dir, "first.yml"))
			if err != nil || string(original) != leaf {
				t.Fatal("included source changed")
			}
		})
	}
	writeEditSourceFixture(t, dir, "first.yml", leaf+"- type: clock\n  title: Another\n")
	root := writeEditSourceFixture(t, dir, "glance.yml", prefix+first+inline)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{1}, structure: configEditMoveDown}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}}); !errors.Is(err, errConfigEditSource) {
		t.Fatalf("partial include move returned %v", err)
	}
}

func TestConfigEditInlineDashboardMembership(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const pages = "pages:\n  - name: Home\n    columns: [{size: full}]\n  - name: Work\n    columns: [{size: full}]\n  - name: Third\n    columns: [{size: full}]\ndashboards:\n"
	for _, tc := range []struct {
		dashboard, other, action string
		page                     int
		value                    any
		want                     string
	}{
		{"Default", "Office", configEditPageDown, 0, true, `["work",  home]`},
		{"Default", "Office", configEditDetachPage, 1, true, `[home]`},
		{"Default", "Office", configEditAttachPage, 0, "2", ""},
		{"Office", "Default", configEditAttachPage, 0, "2", `[home,  "work", "third"]`},
	} {
		t.Run(tc.dashboard+"/"+tc.action, func(t *testing.T) {
			prefix := pages + "  " + tc.dashboard + ": "
			suffix := " # preserve\n  " + tc.other + ": [third]\n"
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+`[home,  "work"]`+suffix)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{dashboard: tc.dashboard, page: tc.page, structure: tc.action}
			if tc.action == configEditAttachPage {
				selector.scope = configEditDashboardScope
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, tc.value}})
			if tc.want == "" {
				if !errors.Is(err, errConfigEditOperations) {
					t.Fatalf("Default attachment returned %v", err)
				}
				return
			}
			if err != nil || string(candidate.post) != prefix+tc.want+suffix {
				t.Fatalf("inline membership transaction failed: %v", err)
			}
		})
	}
}

func TestConfigEditInlineCollectionOrder(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const prefix = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: monitor\n            sites:\n              - title: Site\n                url: https://example.org/\n                alt-status-codes: "
	root := writeEditSourceFixture(t, dir, "glance.yml", prefix+"[201,  204] # preserve\n")
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{0}, collection: true, structure: configEditMoveDown,
		parts: []configEditStep{{key: "sites"}, {index: 0}, {key: "alt-status-codes"}, {index: 0}}}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
	if err != nil || string(candidate.post) != prefix+"[204,  201] # preserve\n" {
		t.Fatalf("inline collection reorder failed: %v", err)
	}
}

func TestConfigEditNestedMicroWidgetOrder(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const prefix = "pages:\n  - name: Home\n    head-widgets:\n      - type: status-bar\n        widgets:\n"
	const suffix = "    columns:\n      - size: full\n"
	const original = "          - type: clock\n            position: 2\n          - type: clock\n            position: 1\n"
	const expected = "          - type: clock\n            position: 1\n          - type: clock\n            position: 2\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", prefix+original+suffix)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "head-widgets", widgets: []int{0, 0}, structure: configEditMoveDown}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
	if err != nil || string(candidate.post) != prefix+expected+suffix {
		t.Fatalf("sorted micro-widget reorder failed: %v", err)
	}
}

func TestConfigEditCommentedDashboardMembershipActions(t *testing.T) {
	const prefix = "pages:\n  - name: Home\n    columns: [{size: full}]\n  - name: Work\n    columns: [{size: full}]\n  - name: Third\n    columns: [{size: full}]\n  - name: Last\n    columns: [{size: full}]\ndashboards:\n  Default: [home]\n  Office:\n"
	const first = "    - home\n"
	const gap = "    # - disabled\n\n"
	const middle = "    - work # work note\n"
	const secondGap = "    # retain comment\n"
	const third = "    - third\n"
	const last = "    - last\n"
	const before = first + gap + middle + secondGap + third + last
	for _, tc := range []struct {
		name, action string
		page         int
		want         string
	}{
		{"first down", configEditPageDown, 0, middle + gap + first + secondGap + third + last},
		{"middle up", configEditPageUp, 1, middle + gap + first + secondGap + third + last},
		{"middle down", configEditPageDown, 1, first + gap + third + secondGap + middle + last},
		{"third up", configEditPageUp, 2, first + gap + third + secondGap + middle + last},
		{"third down", configEditPageDown, 2, first + gap + middle + secondGap + last + third},
		{"last up", configEditPageUp, 3, first + gap + middle + secondGap + last + third},
		{"middle detach", configEditDetachPage, 1, first + gap + secondGap + third + last},
		{"third detach", configEditDetachPage, 2, first + gap + middle + secondGap + last},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+before)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{dashboard: "Office", page: tc.page, structure: tc.action}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
			if err != nil {
				t.Fatal(err)
			}
			if string(candidate.post) != prefix+tc.want || len(candidate.compiled.config.Pages) != 4 {
				t.Fatalf("membership action changed unexpected bytes or page definitions: %q", candidate.post)
			}
		})
	}
}

func TestConfigEditCommentedIncludedDashboardMembership(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const prefix = "pages:\n  - name: Home\n    columns: [{size: full}]\n  - name: Work\n    columns: [{size: full}]\ndashboards:\n  Default: [home]\n  Office:\n"
	const first = "    - home\n"
	const gap = "    # preserve this comment\n"
	const ref = "    $include: work.yml\n"
	const leaf = "# included page reference\n- work\n"
	writeEditSourceFixture(t, dir, "work.yml", leaf)
	for _, tc := range []struct {
		action string
		want   string
	}{
		{configEditPageUp, ref + gap + first},
		{configEditDetachPage, first + gap},
	} {
		t.Run(tc.action, func(t *testing.T) {
			root := writeEditSourceFixture(t, dir, "glance.yml", prefix+first+gap+ref)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{dashboard: "Office", page: 1, structure: tc.action}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
			if err != nil {
				t.Fatal(err)
			}
			if !candidate.graphEdit || len(candidate.changes) != 1 || candidate.changes[0].source.path != root || string(candidate.changes[0].post) != prefix+tc.want {
				t.Fatal("expected a parent-only membership edit")
			}
			contents, err := os.ReadFile(filepath.Join(dir, "work.yml"))
			if err != nil || string(contents) != leaf {
				t.Fatal("included membership changed")
			}
		})
	}
}
