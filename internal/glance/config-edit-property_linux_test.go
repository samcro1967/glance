package glance

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestConfigEditNewOrdinaryFieldNeedsNoEditorRegistration(t *testing.T) {
	type testConfig struct {
		DisplayInterval int    `yaml:"display-interval"`
		DisplayCaption  string `yaml:"display-caption"`
		ServiceToken    string `yaml:"service-token"`
		PrivateFlag     bool   `yaml:"private-flag" editor:"protected"`
	}
	owner := reflect.ValueOf(testConfig{7, "Morning", "protected", true})
	var names []string
	visitConfigEditorScalars(owner, nil, func(_ []configEditStep, field string) bool {
		names = append(names, field)
		return true
	})
	if !slices.Equal(names, []string{"display-caption", "display-interval"}) {
		t.Fatalf("unexpected discovered editable fields: %v", names)
	}
	field, ok := readConfigEditorScalar(owner, "display-caption")
	if encoded, valid := field.encode("Afternoon", 0); !ok || !valid || encoded != `"Afternoon"` {
		t.Fatal("generic string write encoding did not follow reflected YAML metadata")
	}
}

func TestConfigEditDiscoveredPropertyAndNestedValues(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: nested/widgets.yml\n")
	widgets := "- type: analog-clock\r\n  hide-date: false # keep\r\n- type: clock\r\n  timezones:\r\n    - timezone: UTC\r\n      label: 'Before' # keep\r\n"
	writeEditSourceFixture(t, dir, "nested/widgets.yml", widgets)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := inputs.compile("", nil)
	if err != nil {
		t.Fatal(err)
	}
	selectors := configEditorSelectors(baseline.config, nil)
	find := func(name string) configEditSelector {
		t.Helper()
		for _, selector := range selectors {
			if selector.region == "widgets" && selector.propertyName() == name {
				return selector
			}
		}
		t.Fatalf("did not discover %s from its YAML tag", name)
		return configEditSelector{}
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{
		{find("hide-date"), true},
		{find("timezones[1].label"), "After"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.ReplaceAll([]byte(widgets), []byte("false"), []byte("true"))
	want = bytes.ReplaceAll(want, []byte("'Before'"), []byte("'After'"))
	if !bytes.Equal(want, candidate.post) {
		t.Fatal("edit changed unrelated YAML bytes or CRLF")
	}
}

func TestConfigEditWidgetStructurePreservesSource(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n")
	first := "- type: analog-clock\r\n  title: Before # preserve\r\n"
	second := "- type: clock\r\n  hour-format: '12h'\r\n"
	writeEditSourceFixture(t, dir, "widgets.yml", first+second)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ action, want string }{
		{configEditMoveDown, second + first},
		{configEditRemove, second},
	} {
		t.Run(tc.action, func(t *testing.T) {
			selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: tc.action}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
			if err != nil {
				t.Fatal(err)
			}
			if string(candidate.post) != tc.want {
				t.Fatalf("changed bytes %q, want %q", candidate.post, tc.want)
			}
		})
	}
	add := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditAdd}
	added, err := buildConfigEditCandidate(document, []configEditOperation{{add, "clock"}})
	if err != nil || string(added.post) != first+"- type: clock\r\n"+second {
		t.Fatalf("adding a registered widget did not preserve the surrounding list: %v", err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{add, "invented-type"}}); !errors.Is(err, errConfigEditOperations) {
		t.Fatalf("adding an unknown widget returned %v", err)
	}
	writeEditSourceFixture(t, dir, "widgets.yml", first+"# This comment belongs to the next widget.\r\n"+second)
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	move := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditMoveDown}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{move, true}}); !errors.Is(err, errConfigEditSource) {
		t.Fatalf("ambiguous widget comment ownership allowed: %v", err)
	}
}

func TestConfigEditInheritedOverrideAndResetOnSharedPage(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "widget-defaults: {global: {hide-header: true}}\n"+
		"dashboards: {Default: [home], Office: [home]}\npages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n")
	fixture := "- type: clock # preserve\n  hour-format: '12h'\n"
	path := writeEditSourceFixture(t, dir, "widgets.yml", fixture)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{0}, property: "hide-header"}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, false}}); !errors.Is(err, errConfigEditOperations) {
		t.Fatalf("shared edit without confirmation returned %v", err)
	}
	selector.allowShared = true
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, false}})
	if err != nil {
		t.Fatal(err)
	}
	want := "- type: clock # preserve\n  hide-header: false\n  hour-format: '12h'\n"
	if string(candidate.post) != want {
		t.Fatalf("inserted bytes %q, want %q", candidate.post, want)
	}
	writeEditSourceFixture(t, dir, "widgets.yml", want)
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	reset, err := buildConfigEditCandidate(document, []configEditOperation{{selector, configEditReset{}}})
	if err != nil {
		t.Fatal(err)
	}
	choice, _, value, ok := selector.resolve(reset.compiled.config)
	if string(reset.post) != fixture || reset.target.path != path || !ok || value.value != true ||
		!slices.Contains(choice, configEditStep{key: "widgets"}) {
		t.Fatal("removing the override did not restore the inherited value in the same file")
	}
}

func TestConfigEditOrdinaryWidgetCollections(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n")
	first := "    - timezone: UTC\n      label: First # keep\n"
	second := "    - timezone: Europe/London\n      label: Second\n"
	clock := "- type: clock\n  timezones:\n"
	lobsters := "- type: lobsters\n  tags:\n    - go # keep\n    - python\n"
	writeEditSourceFixture(t, dir, "widgets.yml", clock+first+second+lobsters)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		t.Fatal(err)
	}
	config, err := inputs.compile("", nil)
	if err != nil {
		t.Fatal(err)
	}
	selectors := configEditorSelectors(config.config, nil)
	for _, tc := range []struct {
		control, want string
		value         any
	}{
		{"timezones[1].move-down", clock + second + first + lobsters, true},
		{"timezones[1].remove-item", clock + second + lobsters, true},
		{"tags[1].add-item-after", clock + first + second + "- type: lobsters\n  tags:\n    - go # keep\n    - \"rust\"\n    - python\n", "rust"},
	} {
		t.Run(tc.control, func(t *testing.T) {
			index := slices.IndexFunc(selectors, func(s configEditSelector) bool { return s.propertyName() == tc.control })
			if index < 0 {
				t.Fatal("collection control was not discovered")
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selectors[index], tc.value}})
			if err != nil {
				t.Fatal(err)
			}
			if string(candidate.post) != tc.want {
				t.Fatalf("unexpected bytes %q", candidate.post)
			}
		})
	}
}

func TestConfigEditReordersBookmarksWithoutExposingTheirURLs(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	prefix := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: bookmarks\n            groups:\n              - title: References\n                links:\n"
	first := "                  - title: One\n                    url: https://one.example/\n"
	second := "                  - title: Two\n                    url: https://two.example/ # keep\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", prefix+first+second)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{0}, collection: true, structure: configEditMoveDown,
		parts: []configEditStep{{key: "groups"}, {index: 0}, {key: "links"}, {index: 0}}}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
	if err != nil || string(candidate.post) != prefix+second+first {
		t.Fatalf("bookmark reorder did not preserve opaque values and comments: %v", err)
	}
	selector.structure = configEditDuplicateItem
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}}); !errors.Is(err, errConfigEditOperations) {
		t.Fatalf("retired duplication returned %v", err)
	}
}

func TestConfigEditReordersCompleteNestedWidgetEntries(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n")
	first := "- type: bookmarks\n  groups:\n    - title: Reference\n      links:\n        - title: Glance\n          url: https://example.org/ # stays with the link\n"
	second := "- type: clock\n  title: \"A multiline\n    title\"\n"
	writeEditSourceFixture(t, dir, "widgets.yml", first+second)
	edit := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditMoveDown}
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{edit, true}})
	if err != nil || string(candidate.post) != second+first {
		t.Fatalf("expected the original nested entries to swap intact: %v", err)
	}
	writeEditSourceFixture(t, dir, "widgets.yml", "- type: bookmarks\n  groups:\n    $include: groups.yml\n"+second)
	writeEditSourceFixture(t, dir, "groups.yml", "- title: Reference\n  links:\n    - title: Glance\n      url: https://example.org/\n")
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err = buildConfigEditCandidate(document, []configEditOperation{{edit, true}})
	want := second + "- type: bookmarks\n  groups:\n    $include: groups.yml\n"
	if err != nil || !candidate.graphEdit || len(candidate.changes) != 1 || string(candidate.changes[0].post) != want ||
		!strings.HasSuffix(candidate.changes[0].source.path, "/widgets.yml") {
		t.Fatalf("verified nested include reorder returned %v", err)
	}
}

func TestConfigEditAppendsToEmptyOrOmittedWidgetList(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	prefix := "pages:\r\n  - name: Home\r\n    columns:\r\n      - size: full # retain\r\n"
	widget := "          - type: clock\r\n"
	for _, scenario := range []struct{ source, want string }{
		{"", "        widgets:\r\n" + widget},
		{"        widgets: [] # retain\r\n", "        widgets:  # retain\r\n" + widget},
		{"        widgets:\r\n          []\r\n", "        widgets:\r\n" + widget},
	} {
		root := writeEditSourceFixture(t, dir, "glance.yml", prefix+scenario.source)
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		appendWidget := configEditSelector{region: "widgets", structure: configEditAppendWidget}
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{{appendWidget, "clock"}})
		if err != nil || string(candidate.post) != prefix+scenario.want {
			t.Fatalf("failed to append to the empty widget list without changing unrelated YAML: %v", err)
		}
	}
}

func TestConfigEditDoesNotConfuseSortedFooterWithYAMLOrder(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", "footer-micro-widgets:\n  left:\n    - type: clock\n      position: 2\n    - type: clock\n      position: 1\npages:\n  - name: Home\n    columns:\n      - size: full\n")
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	remove := configEditSelector{scope: configEditorFooterScope, region: "left", widgets: []int{0}, structure: configEditRemove}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{remove, true}})
	if err != nil || bytes.Contains(candidate.post, []byte("position: 1")) || !bytes.Contains(candidate.post, []byte("position: 2")) {
		t.Fatalf("footer removal did not resolve the sorted entry back to its YAML location: %v", err)
	}
	move := remove
	move.structure = configEditMoveDown
	candidate, err = buildConfigEditCandidate(document, []configEditOperation{{move, true}})
	if err != nil || !bytes.Contains(candidate.post, []byte("position: 1\n    - type: clock\n      position: 2")) {
		t.Fatalf("footer movement did not swap the original position tokens: %v", err)
	}
}

func TestConfigEditPageColumnAndMembershipSingleFile(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	prefix := "pages:\n  - name: Home\n    columns:\n      - size: full # preserve\n"
	end := "dashboards:\n  Default:\n    - home # preserve\n"
	config := prefix + end
	addPage := configEditSelector{structure: configEditCreatePage, dashboard: "Default"}
	addColumn := configEditSelector{structure: configEditAddColumn}
	addDashboard := configEditSelector{structure: configEditCreateDashboard, dashboard: "Default"}
	for _, scenario := range []struct {
		selector configEditSelector
		value    any
		want     string
	}{
		{addPage, "RSS? Feeds", prefix + "  - name: \"RSS? Feeds\"\n    columns:\n      - size: full\n" + end + "    - \"rss-feeds\"\n"},
		{addDashboard, []any{"item", "name", "Media # News", "initial-page", "existing", "page", "0"}, config + "  \"Media # News\":\n    - \"home\"\n"},
		{addPage, "New page", prefix + "  - name: \"New page\"\n    columns:\n      - size: full\n" + end + "    - \"new-page\"\n"},
		{addColumn, "small", prefix + "      - size: small\n" + end},
		{configEditSelector{structure: configEditInsertColumnBefore, scope: configEditorColumnScope}, "small",
			"pages:\n  - name: Home\n    columns:\n      - size: small\n      - size: full # preserve\n" + end},
		{configEditSelector{structure: configEditInsertColumnAfter, scope: configEditorColumnScope}, "small",
			prefix + "      - size: small\n" + end},
		{addDashboard, []any{"item", "name", "Operations", "initial-page", "existing", "page", "0"}, config + "  \"Operations\":\n    - \"home\"\n"},
	} {
		t.Run(scenario.selector.structure, func(t *testing.T) {
			root := writeEditSourceFixture(t, dir, "glance.yml", config)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{scenario.selector, scenario.value}})
			if err != nil || string(candidate.post) != scenario.want {
				t.Fatalf("structural transaction did not preserve unrelated YAML: %v", err)
			}
		})
	}
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  $include: pages.yml\n"+end)
	writeEditSourceFixture(t, dir, "pages.yml", "- name: Home\n  columns:\n    - size: full\n")
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{addPage, "New page"}})
	want := "pages:\n  - name: \"New page\"\n    columns:\n      - size: full\n  $include: pages.yml\n" + end + "    - \"new-page\"\n"
	if err != nil || string(candidate.post) != want {
		t.Fatalf("creating an inline page next to existing includes failed: %v", err)
	}
	root = writeEditSourceFixture(t, dir, "glance.yml", "$include: separate-pages.yml\n"+end)
	writeEditSourceFixture(t, dir, "separate-pages.yml", prefix)
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := buildConfigEditCandidate(document, []configEditOperation{{addPage, "New page"}})
	if err != nil || len(batch.changes) != 2 {
		t.Fatalf("cross-file page creation returned %v", err)
	}
	for _, change := range batch.changes {
		want := "$include: separate-pages.yml\n" + end + "    - \"new-page\"\n"
		if strings.HasSuffix(change.source.path, "/separate-pages.yml") {
			want = prefix + "  - name: \"New page\"\n    columns:\n      - size: full\n"
		}
		if string(change.post) != want {
			t.Fatal("cross-file page creation changed unrelated bytes")
		}
	}
	withInclude := prefix + "        widgets:\n          $include: widgets.yml\n" + end
	root = writeEditSourceFixture(t, dir, "glance.yml", withInclude)
	writeEditSourceFixture(t, dir, "widgets.yml", "- type: clock\n")
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err = buildConfigEditCandidate(document, []configEditOperation{{addPage, "New page"}})
	want = "pages:\n  - name: \"New page\"\n    columns:\n      - size: full\n" +
		withInclude[len("pages:\n"):] + "    - \"new-page\"\n"
	if err != nil || string(candidate.post) != want {
		t.Fatalf("creating a page alongside an included widget list changed unrelated YAML: %v", err)
	}

}

func TestConfigEditDashboardManagementAndPageRename(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	pages := "pages:\n  - name: Home # keep the name comment\n    columns:\n      - size: full\n"
	defaultDashboard := "dashboards:\n  Default: [home] # keep\n"
	operations := "  Operations:\n    - home\n"
	source := pages + defaultDashboard + operations
	for _, tt := range []struct {
		action string
		value  any
		want   string
	}{
		{configEditRenameDashboard, []any{"item", "name", "Media # News"}, pages + defaultDashboard + "  \"Media # News\":\n    - home\n"},
		{configEditRenamePage, "RSS? Feeds",
			strings.Replace(source, "name: Home # keep the name comment\n", "name: \"RSS? Feeds\" # keep the name comment\n    slug: \"home\"\n", 1)},
		{configEditRenameDashboard, []any{"item", "name", "Work"}, pages + defaultDashboard + "  \"Work\":\n    - home\n"},
		{configEditDashboardUp, true, pages + "dashboards:\n" + operations + "  Default: [home] # keep\n"},
		{configEditRenamePage, "Welcome",
			strings.Replace(source, "name: Home # keep the name comment\n", "name: \"Welcome\" # keep the name comment\n    slug: \"home\"\n", 1)},
	} {
		t.Run(tt.action, func(t *testing.T) {
			root := writeEditSourceFixture(t, dir, "glance.yml", source)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{structure: tt.action, dashboard: "Operations"}
			if tt.action == configEditRenamePage {
				selector.dashboard = ""
				selector.allowShared = true
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, tt.value}})
			if err != nil || string(candidate.post) != tt.want {
				t.Fatalf("management edit changed unrelated bytes or failed: %v", err)
			}
			if got := candidate.compiled.config.Pages[0].Slug; got != "home" {
				t.Fatalf("management edit changed page slug to %q", got)
			}
		})
	}
	root := writeEditSourceFixture(t, dir, "glance.yml", source)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{configEditSelector{scope: configEditDashboardScope, dashboard: "Operations", structure: "duplicate-dashboard"}, "Copy"}}); !errors.Is(err, errConfigEditOperations) {
		t.Fatalf("retired dashboard duplication returned %v", err)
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
	compiled.config.Auth.Guest.Dashboards = map[string][]string{"Operations": {"home"}}
	for _, action := range []string{configEditRenameDashboard, configEditRemoveDashboard} {
		selector := configEditSelector{structure: action, dashboard: "Operations"}
		if _, err := planConfigEditDashboard(document, compiled.config, tree, selector, nil); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("management operation %s on a guest-granted dashboard returned %v", action, err)
		}
	}
}

func TestConfigEditLayoutTitleSlugNormalization(t *testing.T) {
	for _, tt := range []struct {
		title   string
		slug    string
		allowed bool
	}{
		{"Media # News", "media-news", true},
		{"RSS? Feeds", "rss-feeds", true},
		{"100% Uptime", "100-uptime", true},
		{"Media / News", "", false},
		{`Media\News`, "", false},
		{"?#%", "", false},
		{"${SECRET}", "", false},
		{"<script>", "", false},
		{"Media: News", "", false},
	} {
		t.Run(tt.title, func(t *testing.T) {
			title, allowed := configEditLayoutText(tt.title)
			if allowed != tt.allowed {
				t.Fatalf("allowed = %v, want %v", allowed, tt.allowed)
			}
			if allowed && titleToSlug(title) != tt.slug {
				t.Fatalf("slug = %q, want %q", titleToSlug(title), tt.slug)
			}
		})
	}
}

func TestConfigEditDashboardMovementPreservesMembershipComments(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	prefix := "pages:\n  - name: Home\n    columns:\n      - size: full\n  - name: News\n    columns:\n      - size: full\ndashboards:\n"
	defaultBlock := "  Default:\n    - home\n"
	testBlock := "  \"Test\":\n    - \"home\"\n"
	adminBlock := "  Admin:\n    - news\n    # - reddit\n    - home # keep\n"
	original := prefix + defaultBlock + testBlock + "\n" + adminBlock
	swapped := prefix + defaultBlock + adminBlock + "\n" + testBlock
	for _, action := range []struct {
		name, dashboard, direction, reverse, before, after string
	}{
		{"Test down", "Test", configEditDashboardDown, configEditDashboardUp, original, swapped},
		{"Admin up", "Admin", configEditDashboardUp, configEditDashboardDown, original, swapped},
		{"Test up", "Test", configEditDashboardUp, configEditDashboardDown, original, prefix + testBlock + defaultBlock + "\n" + adminBlock},
		{"Default down", "Default", configEditDashboardDown, configEditDashboardUp, original, prefix + testBlock + defaultBlock + "\n" + adminBlock},
	} {
		t.Run(action.name, func(t *testing.T) {
			root := writeEditSourceFixture(t, dir, "glance.yml", action.before)
			apply := func(direction, want string) {
				t.Helper()
				document, err := readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
				selector := configEditSelector{scope: configEditDashboardScope, dashboard: action.dashboard, structure: direction}
				candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
				if err != nil {
					t.Fatal(err)
				}
				if string(candidate.post) != want {
					t.Fatalf("dashboard move changed unrelated bytes: %q", candidate.post)
				}
				writeEditSourceFixture(t, dir, "glance.yml", string(candidate.post))
			}
			apply(action.direction, action.after)
			apply(action.reverse, action.before)
		})
	}
	// Comments at the mapping boundary have ambiguous ownership and must not
	// become movable just because comments inside a membership are supported.
	root := writeEditSourceFixture(t, dir, "glance.yml", prefix+defaultBlock+testBlock+"  # dashboard boundary\n"+adminBlock)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{configEditSelector{scope: configEditDashboardScope, dashboard: "Test", structure: configEditDashboardDown}, true}}); !errors.Is(err, errConfigEditSource) {
		t.Fatalf("ambiguous boundary movement returned %v", err)
	}
}

func TestConfigEditWidgetAddBeforeUnboundedTail(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	source := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n" +
		"          - type: clock\n          - type: bookmarks\n            groups: [{title: Dev, links: []}]\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", source)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	add := configEditSelector{region: "widgets", structure: configEditAppendWidget}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{add, "clock"}})
	want := strings.Replace(source, "          - type: clock\n", "          - type: clock\n          - type: clock\n", 1)
	if err != nil || string(candidate.post) != want {
		t.Fatalf("adding beside an unbounded tail failed or rewrote unrelated YAML: %v", err)
	}
}

func TestConfigEditCreatesStructuredBookmarkFromReflectedFields(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	config := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: bookmarks\n            groups:\n              - title: Documentation\n                links: [] # keep\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", config)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditAppendCollection,
		parts: []configEditStep{{key: "groups"}, {index: 0}, {key: "links"}}}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, []any{"item", "title", "Glance", "url", "https://example.org/"}}})
	want := string(bytes.ReplaceAll([]byte(config), []byte("links: [] # keep\n"), []byte("links:  # keep\n                  - title: \"Glance\"\n                    url: \"https://example.org/\"\n")))
	if err != nil || string(candidate.post) != want {
		t.Fatalf("structured collection insertion lost layout: %v", err)
	}
	for _, input := range [][]any{
		{"item", "title", "Missing URL"},
		{"item", "url", "https://example.org/?token=private"},
		{"item", "url", "javascript:alert(1)"},
		{"item", "url", "https://example.org/", "unknown-key", "value"},
	} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, input}}); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("invalid creation values returned %v", err)
		}
	}
}
