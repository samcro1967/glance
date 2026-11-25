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
	var walk func(reflect.Type, string, string, string)
	walk = func(owner reflect.Type, path, inheritedStatus, inheritedReason string) {
		owner = configEditorValueType(owner)
		if active[owner] || owner == reflect.TypeFor[widgets]() || owner == reflect.TypeFor[microWidgets]() {
			return // Registry roots enumerate each concrete widget shape once.
		}
		switch owner.Kind() {
		case reflect.Map:
			if path == "widget-defaults.types" {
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
			name := configPropertyPath(path, key)
			row, childStatus, childReason := classifyEditorCoverage(owner, key, field, name, inheritedStatus, inheritedReason)
			fieldType := configEditorValueType(field.typeOf)
			if fieldType.Kind() == reflect.Struct && active[fieldType] && row.Status == editorContainer {
				row.Status, row.Reason = editorPending, "recursive shape stops at its repeated type"
			}
			if row.Status == editorCovered && row.Control == "" {
				t.Errorf("%s is an ordinary supported type with no editor control", row.Path)
			}
			if row.Control != "" {
				id := scalarOwner{owner, key}
				if !probed[id] {
					factory := construct[owner]
					if factory == nil {
						factory = func() reflect.Value { return reflect.New(owner) }
					}
					probeEditorCoverageScalar(t, factory(), key, field, row)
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
		"widget-defaults.global.limit": editorInvalid,
		"auth.secret-key":              editorProtected,
		"widgets.markets.stocks":       editorDeprecated,
		"theme.presets":                editorPending,
		"pages[].columns":              editorContainer,
		"pages[].name":                 editorRestricted,
		"branding.logo-url":            editorPolicy,
		"branding.app-name":            editorCovered,
	} {
		if seen[path] != want {
			t.Errorf("%s classification = %q, want %q", path, seen[path], want)
		}
	}

	if output := os.Getenv("GLANCE_EDITOR_COVERAGE_PATH"); output != "" && !t.Failed() {
		report := struct {
			Widgets, MicroWidgets, ScalarProbes int
			Properties                          []editorCoverageRow
		}{len(widgetRegistry), len(microWidgetRegistry), len(probed), rows}
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(output, append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func classifyEditorCoverage(owner reflect.Type, key string, field configPropertyField, path, status, reason string) (editorCoverageRow, string, string) {
	typ := configEditorValueType(field.typeOf)
	row := editorCoverageRow{Path: path, Type: field.typeOf.String(), Status: status, Reason: reason}
	if field.replacement != "" {
		row.Status, row.Reason = editorDeprecated, "deprecated alias; use "+field.replacement
	} else if field.protected {
		row.Status, row.Reason = editorPolicy, "explicit editor exclusion in the YAML owner"
	}
	if row.Status != "" {
		return row, row.Status, row.Reason
	}
	switch {
	case path == "theme.presets":
		row.Status, row.Reason = editorPending, "dynamic theme preset names and entries have no writable selector"
		return row, row.Status, row.Reason
	case path == "theme":
		row.Status, row.Reason = editorContainer, "global theme contains reflected settings and presets"
	case path == "dashboards":
		row.Status, row.Reason = editorContainer, "dashboard keys and membership use verified single-file structural operations"
	case path == "pages", owner == reflect.TypeFor[page]() && key == "columns":
		row.Status, row.Reason = editorContainer, "structural operations require a verified block and compatible layout or membership"
	case owner == reflect.TypeFor[page]() && key == "name":
		row.Status, row.Reason = editorRestricted, "dedicated rename must preserve the route slug"
	case typ == reflect.TypeFor[widgets](), typ == reflect.TypeFor[microWidgets]():
		row.Status, row.Reason = editorContainer, "registry-backed structural edits require a proven source and destination"
	case coverageSecurityProperty(path, key, typ):
		row.Status, row.Reason = editorProtected, "credential, executable content or security configuration"
		return row, row.Status, row.Reason
	case owner == reflect.TypeFor[widgetDefaultValues]() && !coverageAllowsWidgetDefault(path, key):
		row.Status, row.Reason = editorInvalid, "canonical widget capability rules exclude this default scope"
		return row, row.Status, row.Reason
	case configEditorProtectedKey(key):
		row.Status, row.Reason = editorPolicy, "broad editor policy excludes this key; review exact field semantics before exposing it"
		return row, row.Status, row.Reason
	case owner == reflect.TypeFor[config]() && !configEditorGlobalProperty(key) && key != "footer-micro-widgets":
		row.Status, row.Reason = editorPending, "no writable editor scope for this global area"
		return row, row.Status, row.Reason
	case owner == reflect.TypeFor[footerMicroWidgets]():
		row.Status, row.Reason = editorPending, "footer container exposes region and micro-widget operations only"
	case path == "widget-defaults.types":
		row.Status, row.Reason = editorRestricted, "only existing registered widget-type keys in a verified mapping are editable"
	case typ == reflect.TypeFor[customIconField]():
		row.Status, row.Reason = editorPending, "custom icon scalar grammar has no writable control"
	case coverageHasScalarControl(typ):
		row.Status, row.Reason = editorCovered, "generic scalar; effective value and physical source must be verified before Apply"
		row.Control, row.Choices = configEditorScalarField(owner, key, field), configEditorOptions(owner, key)
	case typ.Kind() == reflect.Slice && (strings.HasPrefix(path, "widgets.") || strings.HasPrefix(path, "micro-widgets.")) &&
		(typ.Elem().Kind() == reflect.Struct || typ.Elem() == reflect.TypeFor[string]()):
		row.Status, row.Reason = editorContainer, "verified existing collection entries support generic structural operations"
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
func coverageSecurityProperty(path, key string, typ reflect.Type) bool {
	if path == "auth" || typ == reflect.TypeFor[template.HTML]() {
		return true
	}
	for _, part := range strings.Split(key, "-") {
		switch part {
		case "auth", "credential", "credentials", "password", "secret", "cookie", "token",
			"command", "script", "insecure", "permissions", "tls", "certificate", "cert":
			return true
		}
	}
	switch key {
	case "api-key", "client-key", "trusted-proxies", "csrf", "headers", "template", "expanded-template":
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
	if key == "cache-cron" {
		key = "cache"
	}
	return configEditorDefaultFieldAllowed(scope, key)
}

func coverageHasScalarControl(typ reflect.Type) bool {
	if typ == reflect.TypeFor[durationField]() || typ == reflect.TypeFor[hslColorField]() {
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
		"text": "Coverage sample", "duration": "30s", "color": "120 25 50"}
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
	typ := owner.Elem().Type()
	metadata := configEditorFields()(typ)
	got := make(map[string]configEditorCreationField)
	for _, field := range configEditCreationFields(owner) {
		if _, exists := got[field.Name]; exists {
			t.Errorf("%s repeats creation field %q", name, field.Name)
		}
		if _, declared := metadata[field.Name]; !declared {
			t.Errorf("%s exposes undeclared creation field %q", name, field.Name)
		}
		got[field.Name] = field
	}
	for key, definition := range metadata {
		tags := typ.FieldByIndex(definition.index).Tag
		scalar, readable := readConfigEditorScalar(owner, key)
		var want string
		switch {
		case key == "position":
			// The destination owns placement.
		case tags.Get("editor-create-url") == "true" && !definition.protected && definition.replacement == "":
			want = "url"
		case readable:
			want = scalar.kind
		}
		actual := got[key]
		if actual.Kind != want || want != "" && actual.Required != (tags.Get("editor-required") == "true") {
			t.Errorf("%s.%s creation control = %q (required %t), expected %q from configuration metadata", name, key, actual.Kind, actual.Required, want)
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
