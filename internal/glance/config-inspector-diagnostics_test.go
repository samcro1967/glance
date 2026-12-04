package glance

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestConfigInspectorSnapshotDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		code string
		edit func(*parsedYAMLConfig)
	}{
		{"source-unavailable", func(p *parsedYAMLConfig) { p.inspector = nil }},
		{"source-bytes", func(p *parsedYAMLConfig) {
			p.inspector.add("", make([]byte, configInspectorMaxSourceBytes+1), 0, 0, false)
		}},
		{"source-occurrences", func(p *parsedYAMLConfig) {
			for range configInspectorMaxOccurrences + 1 {
				p.inspector.add("", nil, 0, 0, false)
			}
		}},
		{"expanded-bytes", func(p *parsedYAMLConfig) { p.Contents = make([]byte, configInspectorMaxYAMLBytes+1) }},
		{"expanded-lines", func(p *parsedYAMLConfig) { p.Sources = make([]configSourceLocation, configInspectorMaxLines+1) }},
		{"source-map", func(p *parsedYAMLConfig) { p.inspectorOccurrences[0] = 2 }},
		{"yaml-syntax", func(p *parsedYAMLConfig) { p.Contents = []byte("PRIVATE_SYNTHETIC_SENTINEL: [") }},
	} {
		t.Run(tc.code, func(t *testing.T) {
			app := &application{}
			app.Config.Server.ConfigInspector.Enabled = true
			input := &parsedYAMLConfig{
				Contents: []byte("pages: []"), Sources: make([]configSourceLocation, 1),
				inspectorOccurrences: []uint16{1},
				inspector:            &configInspectorSources{hash: sha256.New(), occurrences: []configInspectorSource{{ID: 1, Opaque: true}}},
			}
			tc.edit(input)
			app.acceptInspectorSource(input, nil)
			state := app.configInspector.Load()
			if !state.Unavailable || len(state.Snapshot) > 0 || state.Diagnostic == nil || state.Diagnostic.Code != tc.code {
				t.Fatalf("unexpected diagnostic for %s: %+v", tc.code, state.Diagnostic)
			}
			if bytes.Contains(state.response, []byte("PRIVATE_SYNTHETIC_SENTINEL")) {
				t.Fatal("raw configuration reached the serialized response")
			}
			var response configInspectorState
			if err := json.Unmarshal(state.response, &response); err != nil || response.Diagnostic == nil || response.Diagnostic.Code != tc.code {
				t.Fatal("diagnostic did not reach the serialized response")
			}
		})
	}
}

func TestConfigInspectorSnapshotDiagnosticRepeatedIncludes(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "glance.yml")
	writeInspectorFixture(t, root, "pages:\n  $include: nested.yml\n# Root adds lines after the nested expansion\n")
	writeInspectorFixture(t, filepath.Join(dir, "nested.yml"), strings.Repeat("$include: child.yml\n", 2))
	writeInspectorFixture(t, filepath.Join(dir, "child.yml"), strings.Repeat("# fixture\n", configInspectorMaxLines/2))
	plain, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := readInspectorIncludes(root)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain.Contents, captured.Contents) || captured.inspector.failure.Code != "expanded-lines" ||
		captured.inspector.failure.Observed != len(plain.Sources) || captured.inspector.readCount != 4 || len(captured.inspectorOccurrences) != 0 {
		t.Fatal("repeated sources did not report the expanded line budget independently of normal loading")
	}
}

func TestConfigInspectorSnapshotDiagnosticSyntaxPosition(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Line: 2, Column: 1}
	var diagnostic configInspectorSnapshotDiagnostic
	ends := inspectorScalarEnds(node, 1, &diagnostic)
	if diagnostic.Code != "syntax-position" || len(ends) != 0 {
		t.Fatal("ambiguous position was not reported or exposed")
	}
}

func TestConfigInspectorSnapshotDiagnosticSyntaxAndProjectionBudgets(t *testing.T) {
	leaf := &yaml.Node{Kind: yaml.ScalarNode, Line: 1, Column: 1}
	root := &yaml.Node{Kind: yaml.SequenceNode, Line: 1, Column: 1, Content: make([]*yaml.Node, configInspectorMaxSyntaxNodes)}
	for i := range root.Content {
		root.Content[i] = leaf
	}
	var diagnostic configInspectorSnapshotDiagnostic
	inspectorScalarEnds(root, 1, &diagnostic)
	if diagnostic.configInspectorFailure != (configInspectorFailure{"syntax-nodes", configInspectorMaxSyntaxNodes + 1, configInspectorMaxSyntaxNodes}) {
		t.Fatalf("unexpected syntax node budget diagnostic: %+v", diagnostic.configInspectorFailure)
	}
	builder := configInspectorBuilder{remaining: configInspectorMaxNodes}
	region := builder.widgetRegion("Widgets", nil, make(widgets, configInspectorMaxNodes+1), "widget", 0)
	if len(region.Children) != 0 || builder.failure != (configInspectorFailure{"projection-entries", configInspectorMaxNodes + 1, configInspectorMaxNodes}) {
		t.Fatalf("unexpected projection budget diagnostic: %+v", builder.failure)
	}
}

func TestConfigInspectorSnapshotDiagnosticExactLineBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "glance.yml")
	text := "pages: []\n" + strings.Repeat("#\n", configInspectorMaxLines-2)
	writeInspectorFixture(t, path, text)
	input, err := readInspectorIncludes(path)
	if err != nil {
		t.Fatal(err)
	}
	var diagnostic configInspectorSnapshotDiagnostic
	if (&application{}).buildInspectorProjection(input, &diagnostic) == nil ||
		len(input.inspectorOccurrences) != configInspectorMaxLines {
		t.Fatalf("configuration exactly at the line budget did not project: %+v", diagnostic)
	}
}

func BenchmarkConfigInspectorLargeProjection(b *testing.B) {
	dir := b.TempDir()
	root := filepath.Join(dir, "glance.yml")
	fixtures := map[string]string{
		"glance.yml": `server:
  config-inspector:
    enabled: true
auth:
  secret-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==
  users:
    fixture-admin:
      password: fixture-password
  config-inspector:
    local-users: [fixture-admin]
widget-defaults:
  global:
    hide-header: false
  types:
    clock:
      hide-header: true
dashboards:
  Default: [large-one]
  Workbench: [large-one, large-two]
pages:
  - name: Large one
    slug: large-one
    columns:
      - size: full
        widgets:
          $include: widgets.yml
  - name: Large two
    slug: large-two
    columns:
      - size: full
        widgets:
          $include: widgets.yml
`,
		"widgets.yml": strings.Repeat("- type: clock\n  title: Fixture clock\n  hide-header: false\n", 400),
	}
	for name, contents := range fixtures {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			b.Fatal(err)
		}
	}
	input, cfg, err := readStartupConfig(root)
	if err != nil {
		b.Fatal(err)
	}
	app, err := newApplication(cfg)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	var diagnostic configInspectorSnapshotDiagnostic
	for b.Loop() {
		diagnostic = configInspectorSnapshotDiagnostic{}
		if app.buildInspectorProjection(input, &diagnostic) == nil {
			b.Fatalf("projection failed: %+v", diagnostic)
		}
	}
	b.ReportMetric(float64(diagnostic.JSONBytes), "snapshot-B")
	b.ReportMetric(float64(diagnostic.SyntaxNodes), "syntax-nodes")
	b.ReportMetric(float64(diagnostic.ProjectionEntries), "entries")
}
