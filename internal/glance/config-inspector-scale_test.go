package glance

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Generated from small, deterministic fragments so we can test the expanded
// workload without checking in a megabyte-scale YAML file.
func writeInspectorScaleFixture(t testing.TB, dir string) string {
	t.Helper()
	const pages = 16
	const widgetsPerPage = 48
	var names, pageYAML strings.Builder
	for i := 1; i <= pages; i++ {
		fmt.Fprintf(&names, ", page-%d", i)
		fmt.Fprintf(&pageYAML, "- name: Scale page %d\n  slug: page-%d\n  columns:\n    - size: full\n      widgets:\n        $include: region.yml\n", i, i)
	}
	root := `server:
  host: 127.0.0.1
  port: 18080
  config-inspector:
    enabled: true
auth:
  secret-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==
  users:
    inspector-admin:
      password: inspector-fixture-password
  config-inspector:
    local-users: [inspector-admin]
widget-defaults:
  global:
    hide-header: false
  types:
    clock:
      hide-header: true
footer-micro-widgets:
  left:
    - type: clock
      title: Scale footer clock
      position: 1
pages:
  $include: pages.yml
dashboards:
  Default: [page-1]
  Workbench: [` + names.String()[2:] + "]\n"
	widget := `- type: custom-api
  title: Scale fixture widget
  url: http://127.0.0.1:18089/visual-test-extension
  template: |
    {{/*
` + strings.Repeat("    SCALE_TEMPLATE_SENTINEL\n", 150) + "    */}}<p>Synthetic fixture</p>\n"
	for name, data := range map[string]string{
		"glance.yml":           root,
		"pages.yml":            pageYAML.String(),
		"region.yml":           "- type: group\n  title: Scale group\n  widgets:\n    $include: widgets.yml\n    $include: protected.yml\n",
		"widgets.yml":          strings.Repeat(widget, widgetsPerPage),
		"protected-source.yml": "- type: clock\n  title: SCALE_PROTECTED_SENTINEL\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("protected-source.yml", filepath.Join(dir, "protected.yml")); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "glance.yml")
}

func inspectorScaleSnapshot(t testing.TB, dir string) (*application, *parsedYAMLConfig) {
	t.Helper()
	path := writeInspectorScaleFixture(t, dir)
	input, cfg, err := readStartupConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if input.inspector == nil || len(input.Contents) < 4_500_000 || len(input.Sources) < 114_000 {
		t.Fatalf("undersized fixture or missing capture: %d bytes, %d lines", len(input.Contents), len(input.Sources))
	}
	app, err := newApplication(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return app, input
}

func TestConfigInspectorScale(t *testing.T) {
	dir := t.TempDir()
	if output := os.Getenv("GLANCE_INSPECTOR_SCALE_FIXTURE"); output != "" {
		dir = output
	}
	app, input := inspectorScaleSnapshot(t, dir)
	app.acceptInspectorSource(input, nil)
	state := app.configInspector.Load()
	if state == nil || state.Unavailable || len(state.Snapshot) == 0 {
		if state != nil && state.Diagnostic != nil {
			t.Fatalf("scale fixture unavailable: %+v", *state.Diagnostic)
		}
		t.Fatal("scale fixture unavailable without a diagnostic")
	}
	for _, safe := range []string{"Scale fixture widget", "Scale page 16", "Workbench", "Scale footer clock"} {
		if !bytes.Contains(state.Snapshot, []byte(safe)) {
			t.Errorf("missing safe fixture value %q", safe)
		}
	}
	for _, sentinel := range []string{"SCALE_TEMPLATE_SENTINEL", "SCALE_PROTECTED_SENTINEL", "inspector-fixture-password"} {
		if bytes.Contains(state.Snapshot, []byte(sentinel)) {
			t.Fatalf("protected fixture data reached the snapshot")
		}
	}
	if !bytes.Contains(state.Snapshot, []byte(`"opaque":true`)) {
		t.Fatal("protected source was not recorded")
	}
	t.Logf("source=%d bytes/%d occurrences expanded=%d bytes/%d lines snapshot=%d bytes response=%d bytes",
		input.inspector.readBytes, input.inspector.readCount, len(input.Contents), len(input.Sources), len(state.Snapshot), len(state.response))
}

func BenchmarkConfigInspectorScale(b *testing.B) {
	app, input := inspectorScaleSnapshot(b, b.TempDir())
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
	b.ReportMetric(float64(diagnostic.SyntaxDepth), "syntax-depth")
	b.ReportMetric(float64(diagnostic.Memberships), "memberships")
	b.ReportMetric(float64(diagnostic.ProjectionEntries), "entries")
}
