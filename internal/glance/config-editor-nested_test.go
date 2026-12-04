package glance

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// These types are not registered widget types. Their ordinary fields must
// get the same discovery and creation behavior as fields added by a developer.
type AutomaticEditorEmbedded struct {
	Visible bool `yaml:"visible"`
}

type automaticEditorNested struct {
	Count   int    `yaml:"count"`
	Caption string `yaml:"caption"`
	Mode    string `yaml:"mode" config-choices:"short,long" config-choice-default:"short"`
	Secret  string `yaml:"secret"`
}

type automaticEditorOwner struct {
	*AutomaticEditorEmbedded `yaml:",inline"`
	Settings                 *automaticEditorNested  `yaml:"settings"`
	Items                    []automaticEditorNested `yaml:"items" editor-required:"true"`
}

func TestConfigEditorAutomaticNestedCreation(t *testing.T) {
	owner := reflect.ValueOf(&automaticEditorOwner{})
	fields := configEditCreationFields(owner)
	find := func(fields []configEditorCreationField, name string) configEditorCreationField {
		t.Helper()
		for _, field := range fields {
			if field.Name == name {
				return field
			}
		}
		t.Fatalf("missing field %s", name)
		return configEditorCreationField{}
	}
	if find(fields, "visible").Kind != "boolean" {
		t.Fatal("nil embedded pointer omitted")
	}
	settings, items := find(fields, "settings"), find(fields, "items")
	if settings.Kind != "mapping" || items.Kind != "collection" || !items.Required {
		t.Fatal("typed nested fields not discovered")
	}
	if slices.ContainsFunc(settings.Children, func(f configEditorCreationField) bool { return f.Name == "secret" }) {
		t.Fatal("protected value exposed")
	}
	mode := find(settings.Children, "mode")
	if !slices.Equal(mode.Options, []string{"short", "long"}) || mode.Default != "short" || !configChoiceAllowed(automaticEditorNested{}, "mode", "long") || configChoiceAllowed(automaticEditorNested{}, "mode", "other") {
		t.Fatal("choice metadata diverged")
	}
	pairs := []any{"visible", false, "settings", []any{"count", json.Number("0"), "caption", ""}, "items", []any{[]any{"mode", "long"}}}
	lines, ok := configEditCreationLines(owner, pairs)
	if !ok {
		t.Fatal("nested creation rejected")
	}
	var decoded automaticEditorOwner
	if err := yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.AutomaticEditorEmbedded == nil || decoded.Visible || decoded.Settings == nil || decoded.Settings.Count != 0 || decoded.Settings.Caption != "" || len(decoded.Items) != 1 || decoded.Items[0].Mode != "long" {
		t.Fatal("nested explicit values lost")
	}
	if !owner.Elem().FieldByName("Settings").IsNil() {
		t.Fatal("reflection mutated owner")
	}
	for _, pairs := range [][]any{
		{}, {"items", []any{}}, {"items", []any{[]any{"secret", "private"}}}, {"items", []any{[]any{"mode", "other"}}}, {"items", []any{[]any{"count", json.Number("1"), "count", json.Number("2")}}},
		{"items", make([]any, configEditCreationItems+1)},
	} {
		if _, ok := configEditCreationLines(owner, pairs); ok {
			t.Fatalf("invalid creation accepted: %v", pairs)
		}
	}
}

func TestConfigEditorTimezoneCreationAndCodec(t *testing.T) {
	owner := configEditWidgetOwner("clock", false)
	for _, zone := range []string{"UTC", "America/Chicago", "Etc/GMT+5"} {
		lines, ok := configEditCreationLines(owner, []any{"timezones", []any{[]any{"timezone", zone}}})
		if !ok || !strings.Contains(strings.Join(lines, "\n"), zone) {
			t.Fatalf("valid timezone rejected: %s", zone)
		}
	}
	for _, zone := range []string{"", "/etc/passwd", "../etc/passwd", "${SECRET}", "Invalid/Nowhere"} {
		if _, ok := configEditCreationLines(owner, []any{"timezones", []any{[]any{"timezone", zone}}}); ok {
			t.Fatalf("invalid required timezone accepted: %q", zone)
		}
	}
	if _, ok := configEditCreationLines(owner, []any{"timezones", []any{[]any{"label", "Missing"}}}); ok {
		t.Fatal("required nested timezone omitted")
	}
}

func TestConfigEditorUnrepresentableRequiredCreation(t *testing.T) {
	owner := reflect.ValueOf(&struct {
		Secret string `yaml:"secret" editor-required:"true"`
	}{})
	fields := configEditCreationFields(owner)
	if len(fields) != 1 || fields[0].Kind != "unavailable" || !fields[0].Required {
		t.Fatal("required protected input was not classified as unavailable")
	}
	if _, ok := configEditCreationLines(owner, nil); ok {
		t.Fatal("unrepresentable required input was silently omitted")
	}
	if _, ok := configEditCreationLines(owner, []any{"secret", "private"}); ok {
		t.Fatal("unrepresentable protected input accepted")
	}
}

func TestConfigEditorChoiceEscapesYAMLScalar(t *testing.T) {
	scalar := configEditorScalar{kind: "text", options: []string{"true", "null", "normal"}}
	for _, choice := range scalar.options {
		encoded, ok := scalar.encode(choice, 0)
		var node yaml.Node
		if !ok || yaml.Unmarshal([]byte(encoded), &node) != nil || len(node.Content) != 1 ||
			node.Content[0].ShortTag() != "!!str" || node.Content[0].Value != choice {
			t.Fatalf("choice did not preserve string semantics: %q", choice)
		}
	}
}

func TestConfigEditorAutomaticScalarListCreation(t *testing.T) {
	type namedString string
	type owner struct {
		Labels []string      `yaml:"labels" editor-required:"true"`
		Counts []int         `yaml:"counts"`
		Flags  []bool        `yaml:"flags"`
		Tokens []string      `yaml:"tokens"`
		Named  []namedString `yaml:"named"`
	}
	value := reflect.ValueOf(&owner{})
	fields := configEditCreationFields(value)
	if len(fields) != 3 || slices.ContainsFunc(fields, func(field configEditorCreationField) bool {
		return field.Kind != "scalar-list" || len(field.Children) != 1
	}) {
		t.Fatalf("unexpected scalar-list metadata: %+v", fields)
	}
	pairs := []any{"labels", []any{"true", "null"}, "counts", []any{json.Number("0"), json.Number("2")}, "flags", []any{false, true}}
	lines, ok := configEditCreationLines(value, pairs)
	var decoded owner
	if !ok || yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &decoded) != nil ||
		!slices.Equal(decoded.Labels, []string{"true", "null"}) || !slices.Equal(decoded.Counts, []int{0, 2}) || !slices.Equal(decoded.Flags, []bool{false, true}) {
		t.Fatal("scalar-list values lost their YAML types")
	}
	lines, ok = configEditCreationLines(value, []any{"labels", []any{"one"}, "counts", []any{}})
	if !ok || !slices.Contains(lines, "counts: []") || slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "flags:") }) {
		t.Fatal("explicit empty list and omission were not distinguished")
	}
	for _, pairs := range [][]any{
		{}, {"labels", []any{}}, {"labels", []any{"${SECRET}"}}, {"labels", []any{true}}, {"labels", []any{""}},
		{"labels", []any{"one"}, "counts", []any{"2"}}, {"labels", []any{"one"}, "tokens", []any{"private"}},
		{"labels", []any{"one"}, "named", []any{"custom"}}, {"labels", make([]any, configEditCreationItems+1)},
	} {
		if _, ok := configEditCreationLines(value, pairs); ok {
			t.Fatal("invalid or protected scalar list accepted")
		}
	}
}

func TestConfigEditorNestedRegistryCreation(t *testing.T) {
	catalog := make(map[string][]configEditorCreationField)
	configEditAddCreationCatalog(catalog, "widget", "status-bar", false)
	if len(catalog) != 1+len(microWidgetRegistry) {
		t.Fatalf("unexpected catalog size: %d", len(catalog))
	}
	for _, kind := range []string{"clock", "link"} {
		if _, ok := catalog["micro:"+kind]; !ok {
			t.Fatalf("missing child catalog %s", kind)
		}
	}
	for _, fixture := range []struct {
		kind  string
		pairs []any
		want  bool
	}{
		{"status-bar", nil, false},
		{"status-bar", []any{"widgets", []any{}}, false},
		{"status-bar", []any{"widgets", []any{[]any{"clock"}}}, true},
		{"status-bar", []any{"widgets", []any{[]any{"link", "title", "Guide", "url", "https://example.org/guide"}}}, true},
		{"status-bar", []any{"widgets", []any{[]any{"link", "title", "Missing URL"}}}, false},
		{"status-bar", []any{"widgets", []any{[]any{"group"}}}, false},
		{"group", []any{"widgets", []any{[]any{"split-column"}}}, false},
		{"stack", []any{"widgets", []any{[]any{"group"}}}, false},
		{"group", []any{"widgets", []any{[]any{"clock"}}}, true},
	} {
		lines, ok := configEditCreationLines(configEditWidgetOwner(fixture.kind, false), fixture.pairs)
		if ok != fixture.want {
			t.Fatalf("%s creation acceptance = %t, want %t: %v", fixture.kind, ok, fixture.want, fixture.pairs)
		}
		if ok {
			var doc yaml.Node
			text := "type: " + fixture.kind + "\n" + strings.Join(lines, "\n") + "\n"
			if yaml.Unmarshal([]byte(text), &doc) != nil || !configEditCreationLiteralWidget(doc.Content[0], fixture.kind, false, 0, false, false) {
				t.Fatalf("created literal not removable: %s", text)
			}
		}
	}
	for _, kind := range []string{"arr", "extension", "prometheus", "seerr", "torrenting", "custom-api"} {
		fields := configEditCreationFields(configEditWidgetOwner(kind, false))
		if !slices.ContainsFunc(fields, func(f configEditorCreationField) bool { return f.Required && f.Kind == "unavailable" }) {
			t.Fatalf("protected required input not explained: %s", kind)
		}
	}
	for _, text := range []string{"type: status-bar\nwidgets:\n  - type: clock\n    title: ${SECRET}\n", "type: status-bar\nwidgets:\n  - type: clock # keep\n", "type: status-bar\nwidgets:\n  - type: clock\n    unknown: true\n"} {
		var doc yaml.Node
		if yaml.Unmarshal([]byte(text), &doc) != nil || configEditCreationLiteralWidget(doc.Content[0], "status-bar", false, 0, false, false) {
			t.Fatal("unsafe nested removal accepted")
		}
	}
}

func TestConfigEditorAutomaticNamedSettingsDiscovery(t *testing.T) {
	type child struct {
		Enabled bool   `yaml:"enabled"`
		Secret  string `yaml:"secret"`
	}
	type owner struct {
		Entries map[string]child `yaml:"entries" editor-semantic:"named-settings"`
		Opaque  map[string]child `yaml:"opaque"`
	}
	value := reflect.ValueOf(&owner{Entries: map[string]child{"valid-name": {}, "Invalid.Name": {}}, Opaque: map[string]child{"valid-name": {}}})
	var paths []string
	visitConfigEditorScalars(value, nil, func(parts []configEditStep, property string) bool {
		paths = append(paths, (configEditSelector{parts: parts, property: property}).propertyName())
		return true
	})
	if !slices.Equal(paths, []string{"entries.valid-name.enabled"}) {
		t.Fatalf("unexpected named paths: %v", paths)
	}
	found := configEditorReflectOwner(value, []configEditStep{{key: "entries"}, {key: "valid-name"}})
	if !found.IsValid() {
		t.Fatal("named owner not resolved")
	}
	if configEditorReflectOwner(value, []configEditStep{{key: "opaque"}, {key: "valid-name"}}).IsValid() {
		t.Fatal("unannotated map opened")
	}
}

func TestConfigEditorFooterLiteralPlacementProof(t *testing.T) {
	const literal = "type: markets\nmarkets:\n  - symbol: SPY\nposition: "
	for _, tc := range []struct {
		position string
		want     bool
	}{{"2", true}, {"0", false}, {"11", false}, {"${POSITION}", false}, {"'2'", false}, {"2 # keep", false}} {
		var node yaml.Node
		if yaml.Unmarshal([]byte(literal+tc.position+"\n"), &node) != nil {
			t.Fatal("invalid test fixture")
		}
		if got := configEditCreationLiteralWidget(node.Content[0], "markets", true, 0, true, false); got != tc.want {
			t.Errorf("position %q proof = %t, want %t", tc.position, got, tc.want)
		}
		if configEditCreationLiteralWidget(node.Content[0], "markets", true, 0, false, false) {
			t.Fatal("destination-owned position accepted by non-footer literal proof")
		}
	}
	if _, ok := configEditCreationLines(configEditWidgetOwner("markets", true), []any{"position", json.Number("2"), "markets", []any{[]any{"symbol", "SPY"}}}); ok {
		t.Fatal("creation form accepted destination-owned position")
	}
}
