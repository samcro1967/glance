package glance

import (
	"encoding/json"
	"html/template"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type editorCoverageRow struct {
	Path, Type, Status, Reason, Control string
	Choices                             []string
	GoOwner, GoField, ChoiceDefault     string
}

const (
	editorCovered    = "supported"
	editorProtected  = "security-protected"
	editorPolicy     = "policy-restricted"
	editorDeprecated = "deprecated-alias"
	editorInvalid    = "canonical-invalid"
	editorContainer  = "structural-container"
	editorRestricted = "source-restricted"
	editorPending    = "unsupported"
)

func TestConfigEditorCoverageInventory(t *testing.T) {
	scanner := configPropertyScanner{fields: make(map[reflect.Type]map[string]configPropertyField)}
	var rows []editorCoverageRow
	type scalarOwner struct {
		owner reflect.Type
		key   string
	}
	probed := make(map[scalarOwner]bool)
	construct := make(map[reflect.Type]func() reflect.Value)
	active := make(map[reflect.Type]bool)
	namedLeafOwners := make(map[string]reflect.Type)
	var walk func(reflect.Type, string, string, string)
	walk = func(owner reflect.Type, path, inheritedStatus, inheritedReason string) {
		owner = configEditorValueType(owner)
		if active[owner] || owner == reflect.TypeFor[widgets]() || owner == reflect.TypeFor[microWidgets]() {
			return // Registry roots enumerate each concrete widget shape once.
		}
		switch owner.Kind() {
		case reflect.Map:
			if projected, ok := configEditorNamedSettingsType(owner); ok && owner.PkgPath() != "" && configEditorNamedLeavesType(owner) == nil {
				walk(projected, path+".<key>", inheritedStatus, inheritedReason)
			} else if path == "widget-defaults.types" {
				for _, name := range slices.Sorted(maps.Keys(widgetRegistry)) {
					walk(owner.Elem(), path+"."+name, inheritedStatus, inheritedReason)
				}
			} else {
				walk(owner.Elem(), path+".<key>", inheritedStatus, inheritedReason)
			}
			return
		case reflect.Array, reflect.Slice:
			walk(owner.Elem(), path+"[]", inheritedStatus, inheritedReason)
			return
		case reflect.Struct:
			if ordered, ok := reflect.New(owner).Interface().(configPropertyMap); ok {
				walk(ordered.configPropertyValueType(), path+".<key>", inheritedStatus, inheritedReason)
				return
			}
		default:
			return
		}
		active[owner] = true
		defer delete(active, owner)
		fields := scanner.structFields(owner)
		for i := range owner.NumField() {
			declared := owner.Field(i)
			key, options, _ := strings.Cut(declared.Tag.Get("yaml"), ",")
			if !declared.IsExported() || key == "-" || slices.Contains(strings.Split(options, ","), "inline") {
				continue
			}
			if key == "" {
				key = strings.ToLower(declared.Name)
			}
			if _, found := fields[key]; !found {
				t.Errorf("%s.%s is declared in Go/YAML but missing from configuration introspection", owner, key)
			}
		}
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			field := fields[key]
			probeOwner, probeField := owner, field
			name := configPropertyPath(path, key)
			row, childStatus, childReason := classifyEditorCoverage(owner, key, field, name, inheritedStatus, inheritedReason)
			fieldType := configEditorValueType(field.typeOf)
			if projection := namedLeafOwners[path]; projection != nil && row.Status == editorPending {
				if projection == reflect.TypeFor[configEditorMountpointDisplay]() && key == "hide" {
					row.Status, row.Reason = editorRestricted, "requires an authorized exact local or agent mountpoint profile and source-proven visibility operation"
				}
				if leaf, ok := configEditorFields()(projection)[key]; ok {
					if control := configEditorScalarField(projection, key, leaf); control != "" {
						row.Status, row.Reason = editorCovered, "typed leaf of an existing entry; membership and other fields require separate capabilities"
						row.Control, row.Choices = control, configEditorOptions(projection, key)
						probeOwner, probeField = projection, leaf
					}
				}
			}
			if row.Status == editorContainer && field.semantic == "named-settings-leaves" {
				namedLeafOwners[name+".<key>"] = configEditorNamedLeavesType(fieldType)
				childStatus, childReason = editorPending, "named settings projection covers only explicitly allowed leaves"
			}
			if fieldType.Kind() == reflect.Struct && active[fieldType] && row.Status == editorContainer {
				row.Status, row.Reason = editorPending, "recursive shape stops at its repeated type"
			}
			if row.Status == editorCovered && row.Control == "" {
				t.Errorf("%s is an ordinary supported type with no editor control", row.Path)
			}
			if row.Control != "" {
				id := scalarOwner{probeOwner, key}
				if !probed[id] {
					factory := construct[probeOwner]
					if factory == nil {
						factory = func() reflect.Value { return reflect.New(probeOwner) }
					}
					probeEditorCoverageScalar(t, factory(), key, probeField, row)
					probed[id] = true
				}
			}
			rows = append(rows, row)
			if row.Control == "" && fieldType != reflect.TypeFor[hslColorField]() && fieldType != reflect.TypeFor[customIconField]() {
				walk(field.typeOf, name, childStatus, childReason)
			}
		}
	}
	walk(reflect.TypeFor[config](), "", "", "")

	for _, catalog := range []struct {
		label, kind string
		names       []string
	}{
		{"widgets", "widget", slices.Sorted(maps.Keys(widgetRegistry))},
		{"micro-widgets", "micro", slices.Sorted(maps.Keys(microWidgetRegistry))},
	} {
		for _, name := range catalog.names {
			owner := configEditWidgetOwner(name, catalog.kind == "micro")
			if !owner.IsValid() {
				t.Fatalf("%s %q has no editor schema owner", catalog.label, name)
			}
			index := slices.IndexFunc(configInspectorSchema(), func(item configInspectorType) bool {
				return item.Type == name && item.Kind == catalog.kind
			})
			if index < 0 {
				t.Fatalf("%s %q is missing from the inspector schema", catalog.label, name)
			}
			typ := owner.Elem().Type()
			want := slices.Sorted(maps.Keys(scanner.structFields(typ)))
			var projected []string
			for _, property := range configInspectorSchema()[index].Properties {
				projected = append(projected, property.Name)
			}
			if !slices.Equal(projected, want) {
				t.Fatalf("%s %q inspector properties differ from configuration fields", catalog.label, name)
			}
			construct[typ] = func() reflect.Value { return configEditWidgetOwner(name, catalog.kind == "micro") }
			checkEditorCoverageCreation(t, owner, name)
			walk(typ, catalog.label+"."+name, "", "")
		}
	}
	checkEditorCoverageCatalogs(t)
	checkEditorCoverageExceptions(t, rows)
	seen := make(map[string]string)
	for _, row := range rows {
		if seen[row.Path] != "" || row.Reason == "" {
			t.Errorf("duplicate or unexplained inventory classification for %s", row.Path)
		}
		seen[row.Path] = row.Status
		switch row.Status {
		case editorCovered, editorProtected, editorRestricted, editorPending, editorPolicy, editorDeprecated, editorInvalid, editorContainer:
		default:
			t.Errorf("unclassified configuration property %s", row.Path)
		}
	}
	for path, want := range map[string]string{
		"widget-defaults.global.limit":                                   editorInvalid,
		"auth.secret-key":                                                editorProtected,
		"widgets.markets.stocks":                                         editorDeprecated,
		"theme.presets":                                                  editorContainer,
		"pages[].columns":                                                editorContainer,
		"pages[].name":                                                   editorRestricted,
		"pages[].slug":                                                   editorRestricted,
		"branding.logo-url":                                              editorCovered,
		"branding.favicon-url":                                           editorCovered,
		"branding.app-icon-url":                                          editorCovered,
		"widgets.html.source":                                            editorRestricted,
		"widgets.custom-api.template":                                    editorRestricted,
		"widgets.custom-api.expanded-template":                           editorRestricted,
		"branding.app-name":                                              editorCovered,
		"decorations.enabled":                                            editorCovered,
		"decorations.schedule[].footer-left-icon":                        editorCovered,
		"footer-micro-widgets.max-per-side":                              editorCovered,
		"widgets.clock.cache-cron":                                       editorCovered,
		"widgets.bookmarks.groups[].links[].url":                         editorCovered,
		"widgets.bookmarks.groups[].links[].icon":                        editorCovered,
		"micro-widgets.bookmark.url":                                     editorCovered,
		"micro-widgets.link.url":                                         editorCovered,
		"widgets.rss.feeds[].url":                                        editorPolicy,
		"widgets.search.shortcuts[].url":                                 editorCovered,
		"widgets.markets.chart-link-template":                            editorCovered,
		"micro-widgets.markets.symbol-link-template":                     editorCovered,
		"widgets.docker-containers.containers.<key>.name":                editorCovered,
		"micro-widgets.docker.containers.<key>.url":                      editorCovered,
		"widgets.iframe.source":                                          editorCovered,
		"widgets.monitor.sites[].url":                                    editorRestricted,
		"micro-widgets.monitor.sites[].url":                              editorRestricted,
		"widgets.extension.fallback-content-type":                        editorRestricted,
		"micro-widgets.custom-api.template":                              editorProtected,
		"micro-widgets.custom-api.expanded-template":                     editorProtected,
		"micro-widgets.custom-api.tables":                                editorInvalid,
		"micro-widgets.custom-api.charts.<key>.height":                   editorInvalid,
		"micro-widgets.custom-api.subrequests.<key>.basic-auth.password": editorProtected,
		"micro-widgets.custom-api.skip-json-validation":                  editorInvalid,
	} {
		if seen[path] != want {
			t.Errorf("%s classification = %q, want %q", path, seen[path], want)
		}
	}

	// This file is an acceptance floor, not an alternate configuration schema.
	// New fields are still discovered from the Go owners; a deliberate loss
	// or removal of an already-supported path requires an explicit review.
	floor, err := os.ReadFile("../../testdata/config-editor-supported-paths.txt")
	if err != nil {
		t.Fatal(err)
	}
	previous := ""
	for _, line := range strings.Split(string(floor), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line <= previous {
			t.Fatalf("supported-path floor is not sorted and unique: %s", line)
		}
		previous = line
		if seen[line] != editorCovered {
			t.Errorf("previously supported path %s regressed to %q", line, seen[line])
		}
	}
	if previous == "" {
		t.Fatal("empty supported-path floor")
	}

	if output := os.Getenv("GLANCE_EDITOR_COVERAGE_PATH"); output != "" && !t.Failed() {
		documents := make(map[string]string, len(widgetRegistry))
		for name := range widgetRegistry {
			documents[name] = "docs/widgets/" + widgetDocumentationName(name) + ".md"
		}
		report := struct {
			Widgets, MicroWidgets, ScalarProbes int
			Properties                          []editorCoverageRow
			WidgetDocuments                     map[string]string
			InspectorSchema                     []configInspectorType
		}{len(widgetRegistry), len(microWidgetRegistry), len(probed), rows, documents, configInspectorSchema()}
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(output, append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Enumerate every exception so a new field cannot silently inherit a broad
// exclusion. The inventory still discovers the fields and policies from Go.
func checkEditorCoverageExceptions(t *testing.T, rows []editorCoverageRow) {
	t.Helper()
	data, err := os.ReadFile("../../testdata/config-editor-review-exceptions.tsv")
	if err != nil {
		t.Fatal(err)
	}
	type exception struct{ status, reason string }
	reviewed := make(map[string]exception)
	var previous string
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 3 || parts[0] <= previous || (parts[1] != editorPending && parts[1] != editorPolicy) || strings.TrimSpace(parts[2]) == "" {
			t.Fatalf("invalid, out-of-order or repeated coverage exception: %q", line)
		}
		reviewed[parts[0]] = exception{parts[1], parts[2]}
		previous = parts[0]
	}
	for i := range rows {
		row := &rows[i]
		if row.Status != editorPending && row.Status != editorPolicy {
			continue
		}
		entry, found := reviewed[row.Path]
		if !found || entry.status != row.Status {
			t.Errorf("%s has an unreviewed editor disposition %q", row.Path, row.Status)
			continue
		}
		row.Reason = entry.reason
		delete(reviewed, row.Path)
	}
	for _, path := range slices.Sorted(maps.Keys(reviewed)) {
		t.Errorf("%s has a stale editor coverage exception", path)
	}
}

func classifyEditorCoverage(owner reflect.Type, key string, field configPropertyField, path, status, reason string) (editorCoverageRow, string, string) {
	typ := configEditorValueType(field.typeOf)
	row := editorCoverageRow{
		Path: path, Type: field.typeOf.String(), Status: status, Reason: reason,
		GoOwner: owner.String(), GoField: owner.FieldByIndex(field.index).Name, ChoiceDefault: field.choiceDefault,
	}
	if field.replacement != "" {
		row.Status, row.Reason = editorDeprecated, "deprecated alias; use "+field.replacement
	} else if slices.Contains([]string{"widgets.markdown.file-profile", "widgets.calendar.sources[].file-profile", "widgets.ics-events.sources[].file-profile"}, path) {
		row.Status, row.Reason = editorRestricted, "selects an operator-approved file through a verified provider profile; the runtime reopens it within the configured root"
	} else if field.protected || status != "" {
		// An explicit exclusion or a parent restriction must not erase the
		// fact that a descendant is credential or executable configuration.
		// This distinction is inventory-only; the write policy stays closed.
		if status == editorProtected || coverageSecurityProperty(path, key, typ) {
			row.Status, row.Reason = editorProtected, "credential, executable content or security configuration"
		} else if owner == reflect.TypeFor[microCustomAPI]() && field.protected && slices.Contains([]string{"tables", "charts", "subrequests", "options", "skip-json-validation"}, key) {
			row.Status, row.Reason = editorInvalid, "canonical compact Custom API validation rejects this configuration"
		} else if field.protected && status == "" {
			row.Status, row.Reason = editorPolicy, "explicit editor exclusion in the YAML owner"
		}
	}
	if row.Status != "" {
		return row, row.Status, row.Reason
	}
	switch {
	case path == "theme.presets":
		row.Status, row.Reason = editorContainer, "typed named preset creation/removal and child settings require verified block mappings; built-in names remain reserved"
	case path == "theme":
		row.Status, row.Reason = editorContainer, "global theme contains reflected settings and presets"
	case path == "dashboards":
		row.Status, row.Reason = editorContainer, "dashboard keys and membership use verified bounded structural operations"
	case path == "pages", owner == reflect.TypeFor[page]() && key == "columns":
		row.Status, row.Reason = editorContainer, "structural operations require a verified block and compatible layout or membership"
	case owner == reflect.TypeFor[page]() && key == "name":
		row.Status, row.Reason = editorRestricted, "dedicated rename must preserve the route slug"
	case owner == reflect.TypeFor[page]() && key == "slug":
		row.Status, row.Reason = editorRestricted, "dedicated route migration updates verified dashboard references atomically; existing access and guest references require the dedicated administrator grant"
	case owner == reflect.TypeFor[themeProperties]() && key == configEditorStylesheetProperty || path == "theme.custom-css-file":
		row.Status, row.Reason = editorRestricted, "requires a profile administrator, a verified source and an operator-approved local stylesheet"
	case typ == reflect.TypeFor[widgets](), typ == reflect.TypeFor[microWidgets]():
		row.Status, row.Reason = editorContainer, "registry-backed structural edits require a proven source and destination"
	case path == "widgets.html.source", path == "widgets.custom-api.template", path == "widgets.custom-api.expanded-template":
		row.Status, row.Reason = editorRestricted, "replacement requires operator opt-in and an eligible literal source; existing content stays private"
	case field.semantic == "monitor-site-link":
		row.Status, row.Reason = editorRestricted, "browser link only when the existing health-check URL is separately configured and source-proven"
	case field.semantic == "extension-presentation-fallback":
		row.Status, row.Reason = editorRestricted, "presentation-v1 and Reset only when the existing widget disables raw HTML and the source is verified"
	case coverageSecurityProperty(path, key, typ):
		row.Status, row.Reason = editorProtected, "credential, executable content or security configuration"
		return row, row.Status, row.Reason
	case owner == reflect.TypeFor[widgetDefaultValues]() && !coverageAllowsWidgetDefault(path, key):
		row.Status, row.Reason = editorInvalid, "canonical widget capability rules exclude this default scope"
		return row, row.Status, row.Reason
	case !configEditorFieldAllowed(key, field):
		row.Status, row.Reason = editorPolicy, "broad editor policy excludes this key; review exact field semantics before exposing it"
		return row, row.Status, row.Reason
	case owner == reflect.TypeFor[config]() && !configEditorGlobalProperty(key) && key != "footer-micro-widgets":
		row.Status, row.Reason = editorPending, "no writable editor scope for this global area"
		return row, row.Status, row.Reason
	case path == "widget-defaults.types":
		row.Status, row.Reason = editorContainer, "registered default keys can be created by setting a supported leaf in a verified mapping"
	case field.semantic == "named-settings-leaves":
		row.Status, row.Reason = editorContainer, "offers only the explicitly allowed leaves of existing named entries"
	case field.semantic == "named-settings":
		row.Status, row.Reason = editorContainer, "typed named settings require a verified mapping and safe entry name"
	case coverageHasScalarControl(typ):
		row.Status, row.Reason = editorCovered, "generic scalar; effective value and physical source must be verified before Apply"
		row.Control, row.Choices = configEditorScalarField(owner, key, field), configEditorOptions(owner, key)
	case coverageEditorScalarList(typ, field) && (strings.HasPrefix(path, "widgets.") || strings.HasPrefix(path, "micro-widgets.") || strings.HasPrefix(path, "decorations.")):
		row.Status, row.Reason = editorContainer, "typed scalar-list creation and source-proven item operations"
	case typ.Kind() == reflect.Slice && (strings.HasPrefix(path, "widgets.") || strings.HasPrefix(path, "micro-widgets.") || strings.HasPrefix(path, "decorations.")) &&
		(typ.Elem().Kind() == reflect.Struct || typ.Elem() == reflect.TypeFor[string]()):
		row.Status, row.Reason = editorContainer, "typed collection creation and source-proven item operations"
	case typ.Kind() == reflect.Struct && len(configEditorFields()(typ)) > 0:
		row.Status, row.Reason = editorContainer, "container can expose child settings when its mapping is established"
	case (typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array) && configEditorValueType(typ.Elem()).Kind() == reflect.Struct:
		row.Status, row.Reason = editorContainer, "existing typed entries can expose child settings; no general list creation"
	default:
		row.Status, row.Reason = editorPending, "no generic writable control for this YAML shape"
		return row, row.Status, row.Reason
	}
	return row, "", ""
}

// This is a reporting distinction only. The editor still enforces its
// existing broader policy; a name match alone does not grant access.
func coverageEditorScalarList(typ reflect.Type, field configPropertyField) bool {
	if typ.Kind() != reflect.Slice || field.semantic != "" || len(field.choices) != 0 {
		return false
	}
	_, ok := configEditScalarItemField(typ.Elem())
	return ok
}

func coverageSecurityProperty(path, key string, typ reflect.Type) bool {
	if path == "auth" || typ == reflect.TypeFor[template.HTML]() ||
		strings.HasPrefix(path, "server.config-inspector.editor.asset-profiles") ||
		strings.HasPrefix(path, "server.config-inspector.editor.file-profiles") ||
		strings.HasPrefix(path, "server.config-inspector.editor.mountpoint-profiles") ||
		strings.HasPrefix(path, "server.config-inspector.editor.provider-profiles") ||
		path == "server.config-inspector.editor.file-profile-root" ||
		path == "server.config-inspector.editor.access-rule-migration" ||
		path == "server.config-inspector.editor.origins" {
		return true
	}
	for _, part := range strings.Split(key, "-") {
		switch part {
		case "auth", "credential", "credentials", "password", "passwords", "secret", "secrets", "cookie", "cookies", "token", "tokens",
			"command", "script", "insecure", "permissions", "tls", "certificate", "cert":
			return true
		}
	}
	switch key {
	case "api-key", "client-key", "trusted-proxies", "csrf", "headers", "template", "expanded-template", "follow-redirects",
		"editor-provider-policy", "allow-legacy-provider-removal":
		return true
	}
	return false
}

func coverageAllowsWidgetDefault(path, key string) bool {
	parts := strings.Split(path, ".")
	if len(parts) < 3 {
		return false
	}
	var scope []configEditStep
	for _, part := range parts[1 : len(parts)-1] {
		scope = append(scope, configEditStep{key: part})
	}
	return configEditorDefaultFieldAllowed(scope, key)
}

func coverageHasScalarControl(typ reflect.Type) bool {
	if typ == reflect.TypeFor[durationField]() || typ == reflect.TypeFor[hslColorField]() || typ == reflect.TypeFor[customIconField]() {
		return true
	}
	if typ.PkgPath() != "" {
		return false
	}
	switch typ.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

func editorCoverageSample(kind string, choices []string) any {
	samples := map[string]any{"boolean": true, "integer": json.Number("2"), "decimal": json.Number("0.5"),
		"text": "Coverage sample", "display-title": "Coverage: sample", "duration": "30s", "color": "120 25 50",
		"url": "https://example.org/guide", "timezone": "America/Chicago", "icon": "auto-invert di:glance.png",
		"search-shortcut-url": "/guide", "market-link-template": "https://example.org/chart/{SYMBOL}",
		"search-bang-template":          "https://example.org/search?q={QUERY}",
		"search-engine-template":        "https://example.org/search?q={QUERY}",
		"hacker-news-comments-template": "https://example.org/item?id={POST-ID}",
		"reddit-comments-template":      "https://example.org/{POST-PATH}",
		"video-link-template":           "https://example.org/watch?v={VIDEO-ID}",
		"cron":                          "15 6 * * *", "decoration-icon": "mdi:home", "asset-image": "/assets/background.png"}
	sample := samples[kind]
	if len(choices) > 0 {
		sample = choices[len(choices)-1]
	}
	return sample
}

func probeEditorCoverageScalar(t *testing.T, configured reflect.Value, key string, field configPropertyField, row editorCoverageRow) {
	t.Helper()
	sample := editorCoverageSample(row.Control, row.Choices)
	codec := configEditorScalar{kind: row.Control, options: row.Choices}
	encoded, ok := codec.encode(sample, 0)
	if !ok {
		t.Fatalf("%s rejected its representative control value", row.Path)
	}
	// The YAML decoder owns each field's grammar. Owner-level decoders can
	// require other fields, so probe the field before installing it in the
	// actual owning type. Full fixture validation is exercised separately.
	value := reflect.New(field.typeOf)
	if err := yaml.Unmarshal([]byte(encoded), value.Interface()); err != nil {
		t.Fatalf("%s has no valid YAML representative: %v", row.Path, err)
	}
	target := configured.Elem()
	for i, index := range field.index {
		target = target.Field(index)
		if i == len(field.index)-1 {
			break
		}
		if target.Kind() == reflect.Pointer {
			if target.IsNil() {
				if !target.CanSet() {
					t.Fatalf("%s has no initialized YAML owner", row.Path)
				}
				target.Set(reflect.New(target.Type().Elem()))
			}
			target = target.Elem()
		}
	}
	if !target.CanSet() {
		t.Fatalf("%s has no exported YAML storage", row.Path)
	}
	target.Set(value.Elem())
	visited := false
	visitConfigEditorScalars(configured, nil, func(parts []configEditStep, property string) bool {
		visited = visited || len(parts) == 0 && property == key
		return !visited
	})
	read, ok := readConfigEditorScalar(configured, key)
	if !visited || !ok || read.kind != row.Control || !reflect.DeepEqual(read.value, sample) {
		t.Errorf("%s missed discovery or YAML round trip (visited=%t, readable=%t, control=%s)", row.Path, visited, ok, read.kind)
	}
}

func checkEditorCoverageCreation(t *testing.T, owner reflect.Value, name string) {
	t.Helper()
	checkEditorCoverageCreationTree(t, owner, name, configEditCreationFields(owner), 0, make(map[reflect.Type]bool))
}

func checkEditorCoverageCreationTree(t *testing.T, owner reflect.Value, name string, fields []configEditorCreationField, depth int, active map[reflect.Type]bool) {
	t.Helper()
	owner = configEditorStructValue(owner)
	if !owner.IsValid() || depth > configEditCreationDepth || active[owner.Type()] {
		if len(fields) != 0 {
			t.Errorf("%s exposes fields beyond the supported creation tree", name)
		}
		return
	}
	typ := owner.Type()
	active[typ] = true
	defer delete(active, typ)
	metadata := configEditorFields()(typ)
	got := make(map[string]configEditorCreationField)
	for _, field := range fields {
		if _, exists := got[field.Name]; exists {
			t.Errorf("%s repeats creation field %q", name, field.Name)
		}
		if _, declared := metadata[field.Name]; !declared {
			t.Errorf("%s exposes undeclared creation field %q", name, field.Name)
		}
		got[field.Name] = field
	}
	for key, definition := range metadata {
		actual := got[key]
		if key == "position" {
			if actual.Kind != "" {
				t.Errorf("%s exposes destination-owned position", name)
			}
			continue
		}
		if catalog, types := configEditNestedWidgetCatalog(typ, configEditorValueType(definition.typeOf)); catalog != "" && !definition.protected && definition.replacement == "" && depth < configEditCreationDepth {
			if actual.Kind != "widget-list" || actual.Catalog != catalog || actual.Required != definition.required || !slices.Equal(actual.Options, types) || len(actual.Children) != 0 {
				t.Errorf("%s.%s creation catalog differs from its registered destination", name, key)
			}
			continue
		}
		if scalar, readable := readConfigEditorScalar(owner, key); readable {
			if actual.Kind != scalar.kind || actual.Required != definition.required || !slices.Equal(actual.Options, scalar.options) || len(actual.Children) != 0 {
				t.Errorf("%s.%s creation control differs from scalar metadata", name, key)
			}
			continue
		}
		if coverageEditorScalarList(configEditorValueType(definition.typeOf), definition) &&
			configEditorFieldAllowed(key, definition) && depth < configEditCreationDepth {
			item, _ := configEditScalarItemField(configEditorValueType(definition.typeOf).Elem())
			if actual.Kind != "scalar-list" || actual.Required != definition.required || len(actual.Children) != 1 ||
				actual.Children[0].Name != item.Name || actual.Children[0].Kind != item.Kind || !actual.Children[0].Required {
				t.Errorf("%s.%s is an ordinary scalar list with no matching creation form", name, key)
			}
			continue
		}
		if actual.Kind == "named-list" {
			item, named := configEditorNamedSettingsType(definition.typeOf)
			if !named || definition.semantic != "named-settings" || !configEditorFieldAllowed(key, definition) ||
				depth+1 >= configEditCreationDepth || actual.Required != definition.required || len(actual.Children) != 2 ||
				actual.Children[0].Name != "name" || !actual.Children[0].Required ||
				actual.Children[1].Name != "settings" || !actual.Children[1].Required || !actual.Children[1].NonEmpty {
				t.Errorf("%s.%s exposes invalid named-entry creation metadata", name, key)
				continue
			}
			checkEditorCoverageCreationTree(t, reflect.New(item), name+"."+key, actual.Children[1].Children, depth+2, active)
			continue
		}
		if actual.Kind == "mapping" || actual.Kind == "collection" {
			childType := configEditorValueType(definition.typeOf)
			childOwner := configEditorReadField(owner, definition.index)
			if actual.Kind == "collection" && childType.Kind() == reflect.Slice {
				childOwner = reflect.New(childType.Elem())
			} else if actual.Kind != "mapping" || childType.Kind() != reflect.Struct {
				t.Errorf("%s.%s creation container has the wrong Go shape", name, key)
				continue
			}
			if !configEditorFieldAllowed(key, definition) || actual.Required != definition.required || len(actual.Children) == 0 || depth >= configEditCreationDepth {
				t.Errorf("%s.%s exposes an invalid creation container", name, key)
			}
			checkEditorCoverageCreationTree(t, childOwner, name+"."+key, actual.Children, depth+1, active)
			continue
		}
		if definition.required {
			if actual.Kind != "unavailable" || !actual.Required {
				t.Errorf("%s.%s hides a required input", name, key)
			}
		} else if actual.Kind != "" {
			t.Errorf("%s.%s exposes an unsupported creation control %q", name, key, actual.Kind)
		}
	}
}

func checkEditorCoverageCatalogs(t *testing.T) {
	t.Helper()
	cfg := config{Pages: []page{{HeadWidgets: widgets{&statusBarWidget{}}}}}
	ordinary := slices.Sorted(maps.Keys(widgetRegistry))
	micro := slices.Sorted(maps.Keys(microWidgetRegistry))
	for _, tc := range []struct {
		name     string
		selector configEditSelector
		want     []string
	}{
		{"page head", configEditSelector{region: "head-widgets"}, ordinary},
		{"column", configEditSelector{region: "widgets"}, slices.DeleteFunc(slices.Clone(ordinary), func(name string) bool { return name == "status-bar" })},
		{"footer", configEditSelector{scope: configEditorFooterScope, region: "left"}, micro},
		{"status bar", configEditSelector{region: "head-widgets", widgets: []int{0}}, micro},
	} {
		tc.selector.structure = configEditAppendWidget
		if got := configEditWidgetTypes(&cfg, tc.selector); !slices.Equal(got, tc.want) {
			t.Errorf("%s creation catalog differs from its authoritative registry", tc.name)
		}
	}
}

// The resolver is the write capability boundary. Check its decision against
// canonical default validation for every ordinarily editable default field.
func TestConfigEditorDefaultCoverageMatchesValidation(t *testing.T) {
	typ := reflect.TypeFor[widgetDefaultValues]()
	for key, field := range configEditorFields()(typ) {
		codec := configEditorScalar{kind: configEditorScalarField(typ, key, field)}
		if codec.kind == "" {
			continue
		}
		example := editorCoverageSample(codec.kind, nil)
		encoded, ok := codec.encode(example, 0)
		if !ok {
			t.Fatalf("%s has no representative default", key)
		}
		var values widgetDefaultValues
		if err := yaml.Unmarshal([]byte(key+": "+encoded+"\n"), &values); err != nil {
			t.Fatalf("%s would not decode: %v", key, err)
		}
		check := func(parts []configEditStep, defaults widgetDefaultsConfig) {
			t.Helper()
			selector := configEditSelector{scope: configEditorGlobalScope, parts: parts, property: key}
			_, _, _, advertised := selector.resolve(&config{WidgetDefaults: defaults})
			if err := validateWidgetDefaults(defaults); advertised != (err == nil) {
				t.Errorf("%s availability disagrees with default validation: %v", selector.propertyName(), err)
			}
		}
		check([]configEditStep{{key: "widget-defaults"}, {key: "global"}}, widgetDefaultsConfig{Global: values})
		for name := range widgetRegistry {
			check([]configEditStep{{key: "widget-defaults"}, {key: "types"}, {key: name}},
				widgetDefaultsConfig{Types: map[string]widgetDefaultValues{name: values}})
		}
	}
}
