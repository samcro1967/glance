package glance

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const retiredIntegrationRoot = `playwright:
  endpoint: http://SECRET_LEGACY_HOST:9222
  reddit:
    username: ${GLANCE_TEST_RETIRED_UNSET_USER}
    password: ${secret:glance-test-retired-missing-secret}
widget-defaults:
  global:
    proxy: "${GLANCE_TEST_RETIRED_PROXY}"
  types:
    reddit:
      limit: ${GLANCE_TEST_RETIRED_LIMIT}
    rss:
      limit: 5
pages:
  - name: Home
    center-vertically: false
    columns:
      - size: full
        widgets:
          $include: widgets.yml
`

const retiredIntegrationWidgets = `- type: group
  widgets:
    - type: reddit
      subreddit: selfhosted
      app-auth:
        secret: ${GLANCE_TEST_RETIRED_WIDGET_SECRET}
    - type: clock
- type: rss
  feeds:
    - url: http://127.0.0.1:9/feed.xml
      use-playwright: ${GLANCE_TEST_RETIRED_BROWSER}
- type: clock
`

const retiredIntegrationProfiles = `      provider-profiles:
        old-reddit:
          type: reddit
          settings:
            app-auth:
              secret: ${GLANCE_TEST_RETIRED_PROFILE_SECRET}
        rss-service:
          type: rss
          settings:
            feeds: [{url: "http://127.0.0.1:9/feed.xml"}]
`

func TestRetiredIntegrationsConfigurationMigration(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "glance.yml")
	widgetsPath := filepath.Join(dir, "widgets.yml")
	writeConfigTestFile(t, root, "server:\n  config-inspector:\n    editor:\n"+retiredIntegrationProfiles+retiredIntegrationRoot)
	writeConfigTestFile(t, widgetsPath, retiredIntegrationWidgets)
	parsed, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("legacy configuration should load despite retired missing credentials: %v", err)
	}
	if issues := configValidationIssues(cfg); len(issues) != 0 {
		t.Fatalf("retired entries must be warning-only: %v", issues)
	}
	want := map[string]bool{
		"playwright":                                                  false,
		"widget-defaults.global.proxy":                                false,
		"widget-defaults.types.reddit":                                false,
		"pages[0].columns[0].widgets[0].widgets[0]":                   false,
		"pages[0].columns[0].widgets[1].feeds[0].use-playwright":      false,
		"server.config-inspector.editor.provider-profiles.old-reddit": false,
	}
	for _, d := range cfg.propertyDiagnostics {
		if _, ok := want[d.Path]; !ok || !d.Retired || d.deprecated() || d.Line < 1 {
			t.Fatalf("unexpected migration diagnostic: %+v", d)
		}
		file := root
		if strings.HasPrefix(d.Path, "pages[") {
			file = widgetsPath
		}
		if d.File != file || strings.Contains(d.Message, "SECRET_") {
			t.Fatalf("incorrect diagnostic source or leaked value: %+v", d)
		}
		want[d.Path] = true
	}
	for path, seen := range want {
		if !seen {
			t.Fatalf("missing migration diagnostic for %s", path)
		}
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	logConfigPropertyDiagnostics(cfg.propertyDiagnostics)
	if strings.Contains(logs.String(), "SECRET_") || strings.Count(logs.String(), `"status":"retired"`) != len(want) ||
		strings.Count(logs.String(), `"action":"ignored"`) != len(want) {
		t.Fatal("retirement warnings missing or unsafe")
	}
	if _, exists := cfg.WidgetDefaults.Types["reddit"]; exists || len(cfg.WidgetDefaults.Types) != 1 {
		t.Fatal("retired defaults retained or active defaults lost")
	}
	if _, exists := cfg.Server.ConfigInspector.Editor.ProviderProfiles["old-reddit"]; exists || len(cfg.Server.ConfigInspector.Editor.ProviderProfiles) != 1 {
		t.Fatal("retired profile retained or active profile lost")
	}
	widgets := cfg.Pages[0].Columns[0].Widgets
	children := widgets[0].(*groupWidget).Widgets
	if _, ok := children[0].(*invalidConfiguredWidget); !ok || !strings.Contains(string(children[0].Render()), "retired") {
		t.Fatal("removed widget did not retain an informative placeholder")
	}
	if _, ok := children[1].(*clockWidget); !ok {
		t.Fatal("valid nested sibling widget was disabled")
	}
	if rss, ok := widgets[1].(*rssWidget); !ok || rss.Limit != 5 || len(rss.FeedRequests) != 1 {
		t.Fatal("ordinary RSS or defaults disabled")
	}
	if _, ok := widgets[2].(*clockWidget); !ok {
		t.Fatal("valid sibling widget was disabled")
	}
	if _, err := newWidget("reddit"); err == nil || configEditorProviderProfileType("reddit") {
		t.Fatal("retired widget or provider profile remains registered")
	}
	withCLIArgs(t, "--config", root, "config:validate")
	if got := Main(); got != 0 {
		t.Fatalf("config:validate exit status = %d", got)
	}
}

func TestRetiredIntegrationsDoNotRelaxStrictValidation(t *testing.T) {
	for _, test := range []struct {
		name, widget string
	}{
		{"unknown-property", "- type: clock\n  typo: true\n"},
		{"unknown-widget", "- type: redditt\n"},
		{"invalid-value", "- type: clock\n  hour-format: invalid\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "glance.yml")
			writeConfigTestFile(t, root, retiredIntegrationRoot)
			writeConfigTestFile(t, filepath.Join(filepath.Dir(root), "widgets.yml"), retiredIntegrationWidgets+test.widget)
			withCLIArgs(t, "--config", root, "config:validate")
			if got := Main(); got != 1 {
				t.Fatalf("unrelated error did not fail validation: %d", got)
			}
		})
	}
	// Missing active variables still fail, even when the exact same name occurs
	// in a retired setting or when an anchor is shared with an active setting.
	for _, input := range []string{
		"playwright: {endpoint: '${GLANCE_TEST_RETIRED_MISSING}'}\nbranding: {logo-text: '${GLANCE_TEST_RETIRED_MISSING}'}\n",
		"playwright: {endpoint: &shared '${GLANCE_TEST_RETIRED_MISSING}'}\nbranding: {logo-text: *shared}\n",
	} {
		reads := configVariableReads{lookupEnv: func(string) (string, bool) { return "", false }, readFile: os.ReadFile}
		if _, err := reads.expand([]byte(input), nil); err == nil {
			t.Fatal("active or potentially shared variable was ignored")
		}
	}
	// Active variable expansion can alter the YAML tree: never allow a skipped
	// retired scalar to become part of an active multiline scalar.
	reads := configVariableReads{lookupEnv: func(name string) (string, bool) {
		return `"test`, name == "GLANCE_TEST_OPEN_QUOTE"
	}, readFile: os.ReadFile}
	input := "branding:\n  logo-text: ${GLANCE_TEST_OPEN_QUOTE}\nplaywright:\n  endpoint: '${GLANCE_TEST_RETIRED_MISSING}'\n"
	if _, err := reads.expand([]byte(input), nil); err == nil {
		t.Fatal("unverified retired variable context accepted")
	}
}

func TestRetiredIntegrationsVariableReads(t *testing.T) {
	// Includes and aliases are resolved by the normal compiler. Only physical
	// retired tokens may skip expansion; active tokens must still be resolved.
	input := `playwright:
  endpoint: "${GLANCE_TEST_RETIRED_ENDPOINT}"
  reddit:
    password: ${secret:retired-secret}
branding:
  logo-text: "${GLANCE_TEST_ACTIVE_BRANDING}"
`
	var lookedUp []string
	reads := configVariableReads{
		lookupEnv: func(name string) (string, bool) {
			lookedUp = append(lookedUp, name)
			return "Active branding", name == "GLANCE_TEST_ACTIVE_BRANDING"
		},
		readFile: func(string) ([]byte, error) {
			t.Fatal("retired secret file was read")
			return nil, nil
		},
	}
	expanded, err := reads.expand([]byte(input), nil)
	if err != nil || len(lookedUp) != 1 || lookedUp[0] != "GLANCE_TEST_ACTIVE_BRANDING" ||
		string(expanded) != strings.Replace(input, "${GLANCE_TEST_ACTIVE_BRANDING}", "Active branding", 1) {
		t.Fatalf("retired or active variable expansion was incorrect: %v, %v", err, lookedUp)
	}
}

func TestRetiredIntegrationsPreserveMergedDefaults(t *testing.T) {
	input := `widget-defaults:
  types:
    <<: &old-defaults
      reddit: {limit: 5}
      rss: {limit: 8}
    rss: {limit: 3}
    monitor: {cache: 1m}
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: clock
`
	cfg, err := newConfigFromParsedYAML(&parsedYAMLConfig{Contents: []byte(input)})
	if err != nil {
		t.Fatal(err)
	}
	if len(configValidationIssues(cfg)) != 0 || len(cfg.propertyDiagnostics) != 1 || !cfg.propertyDiagnostics[0].Retired {
		t.Fatal("legacy merged defaults did not produce one retirement warning")
	}
	if len(cfg.WidgetDefaults.Types) != 2 || cfg.WidgetDefaults.Types["rss"].Limit == nil || *cfg.WidgetDefaults.Types["rss"].Limit != 3 {
		t.Fatal("retired default filtering changed active merge precedence")
	}
}

func TestRetiredIntegrationsPreserveOtherProfileAndDefaultValidation(t *testing.T) {
	for _, tc := range []struct {
		name, replacement string
	}{
		{"unknown-provider", "type: not-a-provider"},
		{"invalid-profile-setting", "type: rss\n          micro: false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "glance.yml")
			profiles := strings.Replace(retiredIntegrationProfiles, "type: rss", tc.replacement, 1)
			if tc.name == "invalid-profile-setting" {
				profiles = strings.Replace(profiles, "feeds:", "unknown-setting:", 1)
			}
			writeConfigTestFile(t, root, "server:\n  config-inspector:\n    editor:\n"+profiles+retiredIntegrationRoot)
			writeConfigTestFile(t, filepath.Join(filepath.Dir(root), "widgets.yml"), retiredIntegrationWidgets)
			withCLIArgs(t, "--config", root, "config:validate")
			if got := Main(); got != 1 {
				t.Fatalf("unrelated invalid profile did not fail validation: %d", got)
			}
		})
	}
	root := filepath.Join(t.TempDir(), "glance.yml")
	writeConfigTestFile(t, root, strings.Replace(retiredIntegrationRoot, "    rss:\n      limit: 5", "    unknown:\n      limit: 5", 1))
	writeConfigTestFile(t, filepath.Join(filepath.Dir(root), "widgets.yml"), retiredIntegrationWidgets)
	withCLIArgs(t, "--config", root, "config:validate")
	if got := Main(); got != 1 {
		t.Fatalf("unrelated unknown widget defaults did not fail validation: %d", got)
	}
}
