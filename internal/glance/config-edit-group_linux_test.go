package glance

import (
	"strings"
	"testing"
)

func TestConfigEditUngroup(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	header := "pages:\r\n  - name: Home\r\n    columns:\r\n      - size: full # keep\r\n        widgets:\r\n"
	items := "          - type: clock\r\n            title: 'First'\r\n          - type: clock\r\n            title: Two\r\n"
	tail := "          - type: clock\r\n            title: Third # keep\r\n"
	group := "          - type: group\r\n            widgets:\r\n              - type: clock\r\n                title: 'First'\r\n              - type: clock\r\n                title: Two\r\n"
	base := header + items + tail
	for _, scenario := range []struct {
		name    string
		initial string
		action  string
		value   any
		want    string
	}{
		{"ungroup preserves order and bytes", header + group + tail, configEditUngroup, true, base},
		{"reject former grouping operation", base, "group-siblings", "2", ""},
		{"reject former grouping with boolean value", base, "group-siblings", true, ""},
		{"reject ungrouping non-group", base, configEditUngroup, true, ""},
		{"reject ungrouping a shared source", header + "          $include: groups.yml\r\n          $include: groups.yml\r\n" + tail, configEditUngroup, true, ""},
		{"reject invalid ungroup value", header + group + tail, configEditUngroup, "2", ""},
		{"reject ungrouping configured wrapper settings", header + strings.Replace(group, "            widgets:", "            hide-header: true\r\n            widgets:", 1) + tail, configEditUngroup, true, ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := writeEditSourceFixture(t, dir, "glance.yml", scenario.initial)
			writeEditSourceFixture(t, dir, "groups.yml", strings.ReplaceAll(group, "          ", ""))
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: scenario.action}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, scenario.value}})
			if scenario.want == "" {
				if err == nil {
					t.Fatal("unsupported group change was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := string(candidate.post); got != scenario.want {
				t.Fatalf("unexpected source\n%q\nwant\n%q", got, scenario.want)
			}
		})
	}
}

func TestConfigEditWidgetRangeTransfer(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	first := "          - type: clock\n            title: 'One'\n"
	second := "          - type: clock\n            title: Two\n"
	third := "          - type: clock\n            title: 'Existing' # keep\n"
	head := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n"
	between := "      - size: small\n        widgets:\n"
	for _, scenario := range []struct {
		label, value, want string
	}{
		{"append atomically", "2 | Column 2", head + "          []\n" + between + third + first + second},
		{"prepend atomically", "2 | Column 2 / Beginning", head + "          []\n" + between + first + second + third},
		{"reject same list", "2 | Column 1", ""},
		{"reject missing member", "3 | Column 2", ""},
		{"reject disguised numbers", "02 | Column 2", ""},
	} {
		t.Run(scenario.label, func(t *testing.T) {
			root := writeEditSourceFixture(t, dir, "glance.yml", head+first+second+between+third)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditMoveWidgetRange}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, scenario.value}})
			if scenario.want == "" {
				if err == nil {
					t.Fatal("unsupported move was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := string(candidate.post); got != scenario.want {
				t.Fatalf("unexpected source\n%q\nwant\n%q", got, scenario.want)
			}
		})
	}
}
