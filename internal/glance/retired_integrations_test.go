package glance

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRetiredIntegrationsConfigurationMigration(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "glance.yml")
	widgetsPath := filepath.Join(dir, "widgets.yml")
	writeConfigTestFile(t, root, "playwright:\n  endpoint: http://SECRET_LEGACY_HOST:9222\nwidget-defaults:\n  types:\n    reddit:\n      limit: 5\npages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n")
	writeConfigTestFile(t, widgetsPath, "- type: reddit\n  subreddit: selfhosted\n- type: rss\n  feeds:\n    - url: https://example.org/feed.xml\n      use-playwright: true\n- type: clock\n")
	parsed, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("legacy configuration should retain recoverable diagnostics: %v", err)
	}
	var topLevel, feed, removedWidget, removedDefaults bool
	for _, d := range cfg.propertyDiagnostics {
		switch d.Property {
		case "playwright":
			topLevel = d.File == root && d.Line == 1
		case "use-playwright":
			feed = d.File == widgetsPath && d.Line == 6
		}
		if strings.Contains(d.Message, "SECRET_LEGACY_HOST") {
			t.Fatal("legacy configuration value leaked into diagnostic")
		}
	}
	for _, issue := range configValidationIssues(cfg) {
		message := issue.Error()
		removedWidget = removedWidget || strings.Contains(message, "unknown widget type: reddit")
		removedDefaults = removedDefaults || strings.Contains(message, "unknown widget type") && strings.Contains(message, "reddit") && strings.Contains(message, "widget-defaults")
	}
	if !topLevel || !feed || !removedWidget || !removedDefaults {
		t.Fatalf("missing migration diagnostics: properties=%+v issues=%v", cfg.propertyDiagnostics, configValidationIssues(cfg))
	}
	widgets := cfg.Pages[0].Columns[0].Widgets
	if _, ok := widgets[0].(*invalidConfiguredWidget); !ok {
		t.Fatal("removed widget did not retain its recoverable error presentation")
	}
	if _, ok := widgets[1].(*rssWidget); !ok {
		t.Fatal("ordinary RSS widget must remain available")
	}
	if _, ok := widgets[2].(*invalidConfiguredWidget); ok {
		t.Fatal("valid sibling widget was disabled")
	}
	if _, err := newWidget("reddit"); err == nil || configEditorProviderProfileType("reddit") {
		t.Fatal("retired widget or provider profile remains registered")
	}
	writeConfigTestFile(t, root, "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n")
	writeConfigTestFile(t, widgetsPath, "- type: rss\n  feeds:\n    - url: https://example.org/feed.xml\n- type: clock\n")
	parsed, err = parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if issues := configValidationIssues(cfg); len(issues) != 0 {
		t.Fatalf("migrated configuration must validate: %v", issues)
	}
}
