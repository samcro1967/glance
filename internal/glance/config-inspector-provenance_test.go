package glance

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func replaceInspectorFixture(t *testing.T, path, from, to string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(from)) {
		t.Fatal("fixture replacement target missing")
	}
	writeInspectorFixture(t, path, strings.Replace(string(data), from, to, 1))
}

func writeInspectorFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigInspectorProtectedScalarProvenance(t *testing.T) {
	path := inspectorTestConfigCopy(t)
	inside := filepath.Join(filepath.Dir(path), "config-inspector")
	outside := t.TempDir()
	fragment := func(name, text string) string {
		file := filepath.Join(outside, name)
		writeInspectorFixture(t, file, text)
		return file
	}

	// The scalar starts in the widget include and continues through a
	// second in-root include before it reaches the protected fragment.
	nested := filepath.Join(inside, "continuation.yml")
	writeInspectorFixture(t, nested, "$include: "+fragment("plain.yml", "OPAQUEPLAIN")+"\n")
	widgets := filepath.Join(inside, "widgets.yml")
	replaceInspectorFixture(t, widgets, "  title: Daily tools\n", "  title: Daily tools\n    $include: continuation.yml\n")
	replaceInspectorFixture(t, widgets, "      title: Local clock\n", "      title: 'Local\n        $include: "+fragment("quoted.yml", "OPAQUEQUOTED clock'")+"\n")
	replaceInspectorFixture(t, widgets, "      title: Office clock\n", "      title: >-\n        Office\n        $include: "+fragment("block.yml", "OPAQUEBLOCK")+"\n")
	replaceInspectorFixture(t, widgets, "          title: Remote clock\n", "          title: &protected\n            $include: "+fragment("anchor.yml", "OPAQUEANCHOR")+"\n")
	replaceInspectorFixture(t, widgets, "      title: Notes\n      source: Protected fixture content.\n",
		"      review-ignored: &title source\n      *title : OPAQUEALIASKEY\n- type: clock\n  title: *protected\n")
	replaceInspectorFixture(t, widgets, "      title: \"\"\n", "      title: \"Safe\n        multiline clock\"\n")
	replaceInspectorFixture(t, filepath.Join(inside, "pages.yml"), "- name: Tools\n", "- name: Tools\n    $include: "+fragment("page.yml", "OPAQUEPAGE")+"\n")
	replaceInspectorFixture(t, path, "  Workbench: [home, tools]\n", "  ? \"Workbench\n    $include: "+fragment("dashboard.yml", "OPAQUEDASH\"")+"\n  : [home, tools]\n")
	replaceInspectorFixture(t, path, "      title: Footer clock\n", "      title: Footer\n        $include: "+fragment("footer.yml", "OPAQUEMICRO")+"\n")
	replaceInspectorFixture(t, path, "    hide-header: false\n", "    hide-header: false\n    title: Global\n      $include: "+fragment("global.yml", "OPAQUEGLOBAL")+"\n")
	replaceInspectorFixture(t, path, "      hide-header: true\n", "      hide-header: true\n      title: Default\n        $include: "+fragment("type.yml", "OPAQUETYPE")+"\n    hacker-news:\n      $include: "+fragment("defaults.yml", "limit: 831989423")+"\n")
	replaceInspectorFixture(t, widgets, "- type: split-column\n", "- type: hacker-news\n  title: Safe inherited limit\n- type: split-column\n")
	t.Setenv("GLANCE_INSPECTOR_TEST_SECRET", "OPAQUEVARIABLE")
	replaceInspectorFixture(t, widgets, "      hide-header: false\n", "      hide-header: false\n      title-url: ${GLANCE_INSPECTOR_TEST_SECRET}\n")
	replaceInspectorFixture(t, path, "footer-micro-widgets:\n", "theme:\n  custom-css-file: /assets/OPAQUETHEME.css\nfooter-micro-widgets:\n")

	state := inspectorTestApp(t, path).configInspector.Load()
	if state == nil || state.Unavailable {
		t.Fatal("mixed source ownership made the whole snapshot unavailable")
	}
	for _, value := range []string{"OPAQUE", "831989423", "GLANCE_INSPECTOR_TEST_SECRET", outside} {
		if bytes.Contains(state.response, []byte(value)) {
			t.Fatalf("protected provenance reached the serialized inspector response")
		}
	}
	for _, value := range []string{"Safe multiline clock", "Safe inherited limit", "source ambiguous", "Local time", "Default", "Global theme"} {
		if !bytes.Contains(state.response, []byte(value)) {
			t.Errorf("missing safe snapshot value or redaction state %q", value)
		}
	}
}

func TestConfigInspectorScalarRequiresCompleteProvenance(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "Safe", Line: 1, Column: 1}
	builder := configInspectorBuilder{
		input: &parsedYAMLConfig{
			Sources:              []configSourceLocation{{Line: 1}, {Line: 2}},
			inspector:            &configInspectorSources{occurrences: []configInspectorSource{{ID: 1}}},
			inspectorOccurrences: []uint16{1, 1},
		},
		occurrenceEnds: []uint32{2, 2},
	}
	if builder.safeScalar(node) {
		t.Fatal("a start location alone was accepted")
	}
	builder.scalarEnds = map[*yaml.Node]int{node: 2}
	if !builder.safeScalar(node) {
		t.Fatal("a complete trusted span was rejected")
	}
	builder.occurrenceEnds[0] = 1
	if builder.safeScalar(node) {
		t.Fatal("an ambiguous span was accepted")
	}
	builder.scalarSpans = map[*yaml.Node]yaml.ScalarSpan{
		node: {Start: yaml.ScalarPosition{Line: 1, Column: 1}, End: yaml.ScalarPosition{Line: 1, Column: 5}},
	}
	if !builder.safeScalar(node) {
		t.Fatal("precise span within a leaf occurrence was rejected")
	}
	span := builder.scalarSpans[node]
	span.End.Line = 2
	builder.scalarSpans[node] = span
	if builder.safeScalar(node) {
		t.Fatal("span crossing an include boundary was accepted")
	}
	node.Kind = yaml.AliasNode
	builder.occurrenceEnds[0] = 2
	if builder.safeScalar(node) {
		t.Fatal("an alias without target provenance was accepted")
	}
}

func TestConfigInspectorRootedFileIdentity(t *testing.T) {
	dir := t.TempDir()
	// Resolve the test sandbox's own path before constructing deliberate links.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "plain", "widgets.yml")
	if err := os.Mkdir(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	writeInspectorFixture(t, name, "fixture bytes")
	protected := filepath.Join(t.TempDir(), "widgets.yml")
	writeInspectorFixture(t, protected, "fixture bytes")
	for link, target := range map[string]string{"inside.yml": "plain/widgets.yml", "outside.yml": protected, "linked-dir": "plain"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	root := openInspectorRoot(dir)
	if root == nil {
		t.Skip("rooted no-symlink lookup is unavailable")
	}
	t.Cleanup(func() { _ = root.Close() })
	for _, test := range []struct {
		path  string
		plain bool
	}{
		{"plain/widgets.yml", true},
		{"inside.yml", false},
		{"outside.yml", false},
		{"linked-dir/widgets.yml", false},
	} {
		t.Run(test.path, func(t *testing.T) {
			file := filepath.Join(dir, test.path)
			opened, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = opened.Close() }()
			proven := inspectorRootedFile(root, file, opened)
			if proven != nil {
				_ = proven.Close()
			}
			if (proven != nil) != test.plain {
				t.Errorf("source disclosed = %t, want %t", proven != nil, test.plain)
			}
		})
	}
	if linked := openInspectorRoot(filepath.Join(dir, "linked-dir")); linked != nil {
		_ = linked.Close()
		t.Fatal("a symlinked configuration root was accepted")
	}
	readFile, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = readFile.Close() }()
	// Swap the path after opening it, with byte-identical content. Only
	// the read descriptor knows that the bytes came from the original file.
	replacement := filepath.Join(dir, "replacement.yml")
	writeInspectorFixture(t, replacement, "fixture bytes")
	if err := os.Rename(replacement, name); err != nil {
		t.Fatal(err)
	}
	if proven := inspectorRootedFile(root, name, readFile); proven != nil {
		_ = proven.Close()
		t.Fatal("a replaced path vouched for a different open file")
	}
	// Pin a successful proof too. Replacing the name must not redirect reads.
	local, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = local.Close() }()
	proven := inspectorRootedFile(root, name, local)
	if proven == nil {
		t.Fatal("an ordinary rooted file was not trusted")
	}
	defer func() { _ = proven.Close() }()
	writeInspectorFixture(t, replacement, "new bytes")
	if err := os.Rename(replacement, name); err != nil {
		t.Fatal(err)
	}
	var contents bytes.Buffer
	if _, err := contents.ReadFrom(proven); err != nil || contents.String() != "fixture bytes" {
		t.Fatal("replacing the path changed the bytes obtained from the proven descriptor")
	}
}

func TestConfigInspectorIncludesThroughSymlinksAreOpaque(t *testing.T) {
	path := inspectorTestConfigCopy(t)
	dir := filepath.Join(filepath.Dir(path), "config-inspector")
	widgets := filepath.Join(dir, "widgets.yml")
	if err := os.Remove(widgets); err != nil {
		t.Fatal(err)
	}
	writeInspectorFixture(t, filepath.Join(dir, "linked-target.yml"), "- type: clock\n  title: OPAQUELINK\n$include: nested.yml\n")
	writeInspectorFixture(t, filepath.Join(dir, "nested.yml"), "- type: clock\n  title: OPAQUENESTED\n")
	if err := os.Symlink("linked-target.yml", widgets); err != nil {
		t.Fatal(err)
	}
	input, err := readInspectorIncludes(path)
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := parseYAMLIncludesWithSources(path)
	if err != nil || ordinary.inspector != nil || !bytes.Equal(input.Contents, ordinary.Contents) {
		t.Fatal("inspection changed the ordinary include loader's input")
	}
	if !bytes.Contains(input.Contents, []byte("OPAQUELINK")) || !bytes.Contains(input.Contents, []byte("OPAQUENESTED")) {
		t.Fatal("canonical loading dropped a symlink or its nested include")
	}
	var nested int
	for _, source := range input.inspector.occurrences {
		if source.Parent != 0 && input.inspector.occurrences[source.Parent-1].Opaque {
			nested++
			if !source.Opaque || source.Definition != 0 {
				t.Fatal("a nested file regained exposure through a protected parent")
			}
		}
	}
	if nested == 0 {
		t.Fatal("test did not record a nested include under an opaque source")
	}
	state := inspectorTestApp(t, path).configInspector.Load()
	if state == nil || state.Unavailable || bytes.Contains(state.response, []byte("OPAQUE")) {
		t.Fatal("symlink provenance was not redacted in the available snapshot")
	}
	if input.inspector.occurrences[0].Definition != 0 && !bytes.Contains(state.response, []byte("Local time")) {
		t.Fatal("symlink redaction hid an unrelated ordinary value")
	}
}

func TestConfigInspectorOpaqueMappingKeysAndVariableStructure(t *testing.T) {
	path := inspectorTestConfigCopy(t)
	widgets := filepath.Join(filepath.Dir(path), "config-inspector", "widgets.yml")
	key := filepath.Join(t.TempDir(), "key.yml")
	writeInspectorFixture(t, key, "tle\"\n")
	replaceInspectorFixture(t, widgets, "      title: Local clock\n", "      ? \"ti\\\n        $include: "+key+"\n      : OPAQUEMAPPING\n")
	t.Setenv("GLANCE_INSPECTOR_TEST_STRUCTURE", "{type: clock, title: OPAQUESTRUCTURE}")
	replaceInspectorFixture(t, widgets, "- type: split-column\n", "- ${GLANCE_INSPECTOR_TEST_STRUCTURE}\n- type: split-column\n")
	t.Setenv("GLANCE_INSPECTOR_TEST_DASHBOARD", "OPAQUEDASHBOARDKEY")
	replaceInspectorFixture(t, path, "  Workbench:", "  ${GLANCE_INSPECTOR_TEST_DASHBOARD}:")
	app := inspectorTestApp(t, path)
	if !slices.ContainsFunc(app.dashboards, func(d *dashboard) bool { return d.Name == "OPAQUEDASHBOARDKEY" }) {
		t.Fatal("test did not configure a variable-driven dashboard name")
	}
	widgetsOnHome := app.Config.Pages[0].Columns[0].Widgets
	if len(widgetsOnHome) != 4 {
		t.Fatal("unexpected accepted widget structure in fixture")
	}
	configured, ok := widgetBaseOf(widgetsOnHome[2])
	if !ok || configured.Title != "OPAQUESTRUCTURE" {
		t.Fatal("test did not configure a widget through variable-driven structure")
	}
	configured, ok = widgetBaseOf(widgetsOnHome[0].(widgetContainer).childWidgets()[0])
	if !ok || configured.Title != "OPAQUEMAPPING" {
		t.Fatal("test did not configure a title through the protected mapping key")
	}
	state := app.configInspector.Load()
	if state == nil || state.Unavailable || bytes.Contains(state.response, []byte("OPAQUE")) || bytes.Contains(state.response, []byte("GLANCE_INSPECTOR_TEST_")) {
		t.Fatal("mapping key or variable structure reached the serialized snapshot")
	}
	if state.Snapshot != nil && bytes.Contains(state.response, []byte("Local time")) && !bytes.Contains(state.response, []byte(`"state":"redacted"`)) {
		t.Fatal("expected explicit redaction alongside the ordinary visible control")
	}
}

func TestConfigInspectorRuntimeCaptureMatchesAcceptedInput(t *testing.T) {
	path := inspectorTestConfigCopy(t)
	first, err := parseYAMLIncludesWithSources(path)
	if err != nil {
		t.Fatal(err)
	}
	if first.inspector != nil || len(first.inspectorOccurrences) != 0 {
		t.Fatal("ordinary loading collected inspector provenance")
	}
	accepted, enabled, err := compileRuntimeConfig(path, first)
	if err != nil || accepted == first || accepted.inspector == nil || !enabled.Server.ConfigInspector.Enabled || accepted.inspector.root != nil {
		t.Fatal("startup did not accept a captured, compiled input with closed handles")
	}
	replaceInspectorFixture(t, path, "enabled: true", "enabled: false")
	accepted, enabled, err = compileRuntimeConfig(path, first)
	if err != nil || accepted != first || accepted.inspector != nil || !enabled.Server.ConfigInspector.Enabled {
		t.Fatal("a changed filesystem read was associated with the original candidate")
	}
	accepted, disabled, err := readStartupConfig(path)
	if err != nil || disabled.Server.ConfigInspector.Enabled || accepted.inspector != nil || len(accepted.inspectorOccurrences) != 0 {
		t.Fatal("disabled startup collected inspector provenance")
	}
}
