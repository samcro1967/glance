package glance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	glanceDocs "github.com/samcro1967/glance/docs"
)

func TestConfigReferenceWidgetCatalog(t *testing.T) {
	files, err := fs.Glob(glanceDocs.Files, "widgets/*.md")
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[string]bool)
	for name := range widgetRegistry {
		want["widgets/"+widgetDocumentationName(name)+".md"] = true
	}
	reportSetDifferences(t, "widget document", want, files)

	// The footer reference owns the public list for both micro-widget containers.
	// Check the list itself, independent of examples and explanatory prose.
	configuration := referenceSection(t, "configuration.md", "## Footer micro-widgets")
	var documented []string
	for line := range strings.SplitSeq(configuration, "\n") {
		if strings.HasPrefix(line, "Supported types are ") {
			parts := strings.Split(line, "`")
			for index := 1; index < len(parts); index += 2 {
				documented = append(documented, parts[index])
			}
			break
		}
	}
	want = make(map[string]bool)
	for name := range microWidgetRegistry {
		want[name] = true
	}
	reportSetDifferences(t, "documented micro-widget", want, documented)
}

func TestConfigReferenceExpandedWidgetCatalog(t *testing.T) {
	data, err := glanceDocs.Files.ReadFile("expanded-views.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, descriptor := range widgetRegistry {
		if _, expands := descriptor.constructor().(expandedWidget); !expands {
			continue
		}
		if link := "(widgets/" + widgetDocumentationName(name) + ".md)"; !strings.Contains(string(data), link) {
			t.Errorf("expanded view reference for %s is missing %s", name, link)
		}
	}
}

func TestConfigReferenceWidgetPropertyNames(t *testing.T) {
	scanner := configPropertyScanner{fields: make(map[reflect.Type]map[string]configPropertyField)}
	seen := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(widgetRegistry)) {
		file := "widgets/" + widgetDocumentationName(name) + ".md"
		if seen[file] {
			continue
		}
		seen[file] = true
		// Some static widgets have no widget-specific configuration section.
		// check_docs.py enforces the required headings for the other pages.
		if name == "calculator" || name == "unit-converter" {
			continue
		}
		owner := reflect.TypeOf(widgetRegistry[name].constructor()).Elem()
		fields := scanner.structFields(owner)
		for _, cells := range referencePropertyRows(referenceSection(t, file, "## Configuration")) {
			key := strings.Trim(strings.TrimSpace(cells[1]), "`")
			if _, ok := fields[key]; !ok {
				t.Errorf("%s: obsolete or unknown property %s", file, key)
			}
		}
	}
}

func reportSetDifferences(t *testing.T, label string, want map[string]bool, found []string) {
	t.Helper()
	seen := make(map[string]bool)
	for _, item := range found {
		if seen[item] {
			t.Errorf("duplicate %s %q", label, item)
		}
		if !want[item] {
			t.Errorf("obsolete %s %q", label, item)
		}
		seen[item] = true
	}
	for _, item := range slices.Sorted(maps.Keys(want)) {
		if !seen[item] {
			t.Errorf("missing %s %q", label, item)
		}
	}
}

func TestConfigReferencePropertyTables(t *testing.T) {
	scanner := configPropertyScanner{fields: make(map[reflect.Type]map[string]configPropertyField)}
	global := scanner.structFields(reflect.TypeFor[config]())
	pageFields := scanner.structFields(reflect.TypeFor[page]())
	shared := scanner.structFields(reflect.TypeFor[widgetBase]())
	for _, contract := range []struct {
		file, heading string
		owner         reflect.Type
		exclude       func(string, configPropertyField) bool
	}{
		{"widgets.md", "## Shared properties", reflect.TypeFor[widgetBase](), func(key string, _ configPropertyField) bool {
			// Operator profile operations persist this internal marker. Its security
			// contract lives under Approved provider profiles in configuration.md.
			return key == "editor-provider-policy"
		}},
		{"configuration.md", "## Server", global["server"].typeOf, nil},
		{"configuration.md", "## Branding", global["branding"].typeOf, nil},
		{"configuration.md", "### Pages", reflect.TypeFor[page](), nil},
		{"configuration.md", "### Columns", pageFields["columns"].typeOf.Elem(), nil},
		{"widgets/rss.md", "## Configuration", reflect.TypeFor[rssWidget](), func(key string, _ configPropertyField) bool { return shared[key].typeOf != nil }},
		{"widgets/rss.md", "## Feed configuration", reflect.TypeFor[rssFeedRequest](), nil},
		{"widgets/status-bar.md", "## Configuration", reflect.TypeFor[statusBarWidget](), func(key string, _ configPropertyField) bool { return shared[key].typeOf != nil }},
		{"widgets/extension.md", "## Configuration", reflect.TypeFor[extensionWidget](), func(key string, _ configPropertyField) bool { return shared[key].typeOf != nil }},
		{"widgets/markdown.md", "## Configuration", reflect.TypeFor[markdownWidget](), func(key string, _ configPropertyField) bool { return shared[key].typeOf != nil }},
		{"widgets/calendar.md", "## Configuration", reflect.TypeFor[calendarWidget](), func(key string, _ configPropertyField) bool {
			// Calendar documents the source-dependent cache interval in its table.
			return shared[key].typeOf != nil && key != "cache"
		}},
		{"widgets/calendar.md", "### `sources`", reflect.TypeFor[icsEventSource](), nil},
		{"widgets/ics-events.md", "### `sources`", reflect.TypeFor[icsEventSource](), nil},
		{"widgets/change-detection.md", "## Configuration", reflect.TypeFor[changeDetectionWidget](), func(key string, _ configPropertyField) bool { return shared[key].typeOf != nil }},
		{"widgets/custom-api.md", "## Configuration", reflect.TypeFor[customAPIWidget](), func(key string, _ configPropertyField) bool {
			// The restricted template authoring section documents this derived field.
			return shared[key].typeOf != nil || key == "editor-template-json-fields"
		}},
	} {
		t.Run(contract.file+"/"+contract.heading, func(t *testing.T) {
			fields := maps.Clone(scanner.structFields(contract.owner))
			if contract.exclude != nil {
				maps.DeleteFunc(fields, contract.exclude)
			}
			for _, issue := range referencePropertyIssues(fields, referenceSection(t, contract.file, contract.heading)) {
				t.Error(issue)
			}
		})
	}
}

func referenceSection(t *testing.T, file, heading string) string {
	t.Helper()
	data, err := glanceDocs.Files.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	level := strings.IndexByte(heading, ' ')
	inside, fenced := false, false
	var result strings.Builder
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if !inside {
			inside = line == heading
			continue
		}
		if headingLevel := strings.IndexByte(line, ' '); headingLevel > 0 && headingLevel <= level && strings.Trim(line[:headingLevel], "#") == "" {
			break
		}
		result.WriteString(line + "\n")
	}
	if !inside {
		t.Fatalf("%s: missing heading %q", file, heading)
	}
	return result.String()
}

// The first property table in a section can be matched to a single owner.
// Other tables can describe nested settings, runtime payloads or examples.
func referencePropertyRows(section string) [][]string {
	var rows [][]string
	inside := false
	for line := range strings.SplitSeq(section, "\n") {
		if !strings.HasPrefix(line, "|") {
			if inside {
				break
			}
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 5 {
			continue
		}
		if !inside {
			name := strings.TrimSpace(cells[1])
			inside = (name == "Name" || name == "Property") && strings.TrimSpace(cells[2]) == "Type"
			continue
		}
		name := strings.Trim(strings.TrimSpace(cells[1]), "`")
		if strings.HasPrefix(name, "-") {
			continue
		}
		rows = append(rows, cells)
	}
	return rows
}

func referencePropertyIssues(fields map[string]configPropertyField, section string) []string {
	var issues []string
	seen := make(map[string]bool)
	for _, cells := range referencePropertyRows(section) {
		name := strings.Trim(strings.TrimSpace(cells[1]), "`")
		if seen[name] {
			issues = append(issues, "duplicate property "+name)
		}
		seen[name] = true
		field, ok := fields[name]
		if !ok {
			issues = append(issues, "obsolete or unknown property "+name)
			continue
		}
		docType := strings.Trim(strings.TrimSpace(cells[2]), "`")
		if !slices.Contains(referenceYAMLTypes(field.typeOf), docType) {
			issues = append(issues, fmt.Sprintf("%s type %q does not describe %s", name, docType, field.typeOf))
		}
		if len(cells) >= 6 && field.choiceDefault != "" {
			docDefault := strings.Trim(strings.TrimSpace(cells[4]), "`")
			if docDefault != field.choiceDefault {
				issues = append(issues, fmt.Sprintf("%s default %q, want %q", name, docDefault, field.choiceDefault))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if !seen[name] {
			issues = append(issues, "missing property "+name)
		}
	}
	return issues
}

func referenceYAMLTypes(owner reflect.Type) []string {
	owner = configEditorValueType(owner)
	switch owner {
	case reflect.TypeFor[durationField]():
		return []string{"duration", "duration string"}
	case reflect.TypeFor[customIconField]():
		return []string{"string"}
	case reflect.TypeFor[queryParametersField]():
		return []string{"map"}
	}
	switch owner.Kind() {
	case reflect.Bool:
		return []string{"boolean", "bool"}
	case reflect.String:
		return []string{"string"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return []string{"integer", "number"}
	case reflect.Float32, reflect.Float64:
		return []string{"float", "number"}
	case reflect.Array, reflect.Slice:
		if owner.Elem().Kind() == reflect.String {
			return []string{"array", "list", "array of strings"}
		}
		return []string{"array", "list"}
	case reflect.Map:
		return []string{"map", "key-value map", "key & value"}
	case reflect.Struct:
		return []string{"object"}
	case reflect.Interface:
		return []string{"any"}
	default:
		return nil
	}
}

func TestConfigReferencePropertyIssueDetection(t *testing.T) {
	fields := map[string]configPropertyField{
		"mode": {typeOf: reflect.TypeFor[string](), choiceDefault: "ticker"},
		"show": {typeOf: reflect.TypeFor[bool]()},
	}
	section := "| Property | Type | Required | Default |\n" +
		"| --- | --- | --- | --- |\n" +
		"| `mode` | boolean | no | `wrap` |\n" +
		"| `retired` | string | no | — |\n"
	want := []string{"mode type \"boolean\" does not describe string", "mode default \"wrap\", want \"ticker\"", "obsolete or unknown property retired", "missing property show"}
	if got := referencePropertyIssues(fields, section); !slices.Equal(got, want) {
		t.Fatalf("issues = %v, want %v", got, want)
	}
}

func TestConfigReferenceExamples(t *testing.T) {
	examples, err := fs.Glob(glanceDocs.Files, "examples/custom-api/*/example.yml")
	if err != nil || len(examples) == 0 {
		t.Fatalf("configuration examples = %v, error = %v", examples, err)
	}
	for _, example := range examples {
		t.Run(example, func(t *testing.T) {
			root := t.TempDir()
			main := filepath.Join(root, filepath.FromSlash(example))
			read := func(path string, _ int) ([]byte, bool, os.FileInfo, error) {
				relative, err := filepath.Rel(root, path)
				if err != nil || !filepath.IsLocal(relative) || filepath.Dir(path) != filepath.Dir(main) {
					return nil, false, nil, fmt.Errorf("include outside example directory: %s", path)
				}
				data, err := glanceDocs.Files.ReadFile(filepath.ToSlash(relative))
				if err != nil || path != main {
					return data, false, nil, err
				}
				var config strings.Builder
				config.WriteString("pages:\n  - name: Documentation example\n    columns:\n      - size: full\n        widgets:\n")
				for line := range strings.SplitSeq(string(data), "\n") {
					if line != "" {
						config.WriteString("          " + line + "\n")
					}
				}
				return []byte(config.String()), false, nil, nil
			}
			parsed, err := expandConfigIncludes(main, nil, 0, nil, 0, 0, read)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err = expandConfigVariables(parsed, configVariableReads{
				lookupEnv: func(name string) (string, bool) { return "https://example.com", name == "ALERTMANAGER_URL" },
				readFile:  func(string) ([]byte, error) { return nil, fs.ErrPermission },
			})
			if err != nil {
				t.Fatal(err)
			}
			validateReferenceConfig(t, parsed)
		})
	}
}

func TestConfigReferenceMonitoringPresentation(t *testing.T) {
	const directory = "examples/custom-api/monitoring/"
	presentation, err := glanceDocs.Files.ReadFile(directory + "template.yml")
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(glanceDocs.Files, directory+"integrations/*/example.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("monitoring integration fixtures = %v, error = %v", files, err)
	}
	files = append(files, directory+"example.json")
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			fixture, err := glanceDocs.Files.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var expected struct {
				Message         string
				ExpandableLabel string `json:"expandable_label"`
				ExpandableItems []any  `json:"expandable_items"`
			}
			if err := json.Unmarshal(fixture, &expected); err != nil || expected.Message == "" {
				t.Fatalf("invalid monitoring example message %q: %v", expected.Message, err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(fixture)
			}))
			defer server.Close()
			const yamlFormat = `pages:
  - name: Monitoring example
    columns:
      - size: full
        widgets:
          - type: custom-api
            url: %s
            template: |
              %s`
			templateYAML := strings.ReplaceAll(string(presentation), "\n", "\n              ")
			configuration := validateReferenceConfig(t, &parsedYAMLConfig{Contents: []byte(fmt.Sprintf(yamlFormat, server.URL, templateYAML))})
			widget, ok := configuration.Pages[0].Columns[0].Widgets[0].(*customAPIWidget)
			if !ok {
				t.Fatal("monitoring widget did not initialize")
			}
			widget.update(context.Background())
			if widget.Error != nil {
				t.Fatal(widget.Error)
			}
			rendered := string(widget.Render())
			if !strings.Contains(rendered, html.EscapeString(expected.Message)) {
				t.Errorf("monitoring presentation did not render message %q", expected.Message)
			}
			if len(expected.ExpandableItems) > 0 && (expected.ExpandableLabel == "" || !strings.Contains(rendered, html.EscapeString(expected.ExpandableLabel))) {
				t.Errorf("monitoring presentation did not render disclosure %q", expected.ExpandableLabel)
			}
		})
	}
}

func TestConfigReferenceYAMLAnchors(t *testing.T) {
	for _, example := range []struct {
		file, section string
		widgetSnippet bool
	}{
		{"widgets/group.md", "## Reusing configuration with YAML anchors", true},
		{"widgets/split-column.md", "### Masonry layout", false},
	} {
		t.Run(example.file, func(t *testing.T) {
			data, err := glanceDocs.Files.ReadFile(example.file)
			if err != nil {
				t.Fatal(err)
			}
			_, rest, hasSection := strings.Cut(string(data), example.section+"\n")
			_, rest, hasFence := strings.Cut(rest, "```yaml\n")
			yaml, _, hasClose := strings.Cut(rest, "\n```")
			if !hasSection || !hasFence || !hasClose || !strings.Contains(yaml, "<<: *") {
				t.Fatal("YAML anchor example is missing")
			}
			if example.widgetSnippet {
				yaml = "pages:\n  - name: Anchor example\n    columns:\n      - size: full\n        widgets:\n          " + strings.ReplaceAll(yaml, "\n", "\n          ") + "\n"
			}
			validateReferenceConfig(t, &parsedYAMLConfig{Contents: []byte(yaml)})
		})
	}
}

func TestConfigReferenceApprovedProviderProfile(t *testing.T) {
	data, err := glanceDocs.Files.ReadFile("configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n#### Approved provider profiles\n")
	if !found {
		t.Fatal("approved provider profile reference is missing")
	}
	section, _, _ = strings.Cut(section, "\n#### Approved stylesheets\n")
	_, block, found := strings.Cut(section, "\n```yaml\n")
	example, _, closed := strings.Cut(block, "\n```")
	if !found || !closed {
		t.Fatal("approved provider profile example is missing")
	}
	example = strings.Replace(example, "  config-inspector:\n", "  config-inspector:\n    enabled: true\n", 1)
	example = strings.Replace(example, "    editor:\n", "    editor:\n      enabled: true\n      origin: https://glance.example.test\n      recovery-directory: /glance/private-recovery\n      coordination: cooperative\n", 1)
	sessionKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("s", AUTH_SECRET_KEY_LENGTH)))
	example = strings.Replace(example, "auth:\n", "auth:\n  secret-key: "+sessionKey+"\n  users:\n    dashboard-editor:\n      password: synthetic-documentation-password\n  config-inspector-writers:\n    local-users: [dashboard-editor]\n", 1)
	example += "\npages: [{name: Home, columns: [{size: full}]}]\n"
	parsed, err := expandConfigVariables(&parsedYAMLConfig{Contents: []byte(example)}, configVariableReads{
		lookupEnv: func(name string) (string, bool) {
			return "Bearer synthetic-documentation-token", name == "GLANCE_STATUS_AUTHORIZATION"
		},
		readFile: func(string) ([]byte, error) { return nil, fs.ErrPermission },
	})
	if err != nil {
		t.Fatal(err)
	}
	compiled := validateReferenceConfig(t, parsed)
	profiles := compiled.Server.ConfigInspector.Editor.ProviderProfiles
	if profile, ok := profiles["operations-status"]; !ok || profile.Type != "custom-api" || profile.Disabled || profile.Micro {
		t.Fatalf("unexpected operations-status recipe: %+v", profile)
	}
}

func TestConfigReferenceStarterPages(t *testing.T) {
	starter, err := glanceDocs.Files.ReadFile("glance.yml")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("starter configuration", func(t *testing.T) {
		validateReferenceConfig(t, &parsedYAMLConfig{Contents: starter})
	})
	data, err := glanceDocs.Files.ReadFile("preconfigured-pages.md")
	if err != nil {
		t.Fatal(err)
	}
	for index, rest := range strings.Split(string(data), "\n```yaml\n")[1:] {
		t.Run(fmt.Sprintf("preconfigured page %d", index+1), func(t *testing.T) {
			page, _, closed := strings.Cut(rest, "\n```")
			if !closed || !strings.HasPrefix(page, "- name:") {
				t.Fatal("expected a page list in a closed YAML block")
			}
			validateReferenceConfig(t, &parsedYAMLConfig{Contents: []byte("pages:\n  " + strings.ReplaceAll(page, "\n", "\n  ") + "\n")})
		})
	}
	if !strings.Contains(string(data), "\n```yaml\n") {
		t.Fatal("preconfigured page examples are missing")
	}
}

func validateReferenceConfig(t *testing.T, parsed *parsedYAMLConfig) *config {
	t.Helper()
	config, err := compileExpandedConfig(parsed, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range configValidationIssues(config) {
		t.Error(issue)
	}
	return config
}
