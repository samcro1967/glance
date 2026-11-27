package glance

import (
	"reflect"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// A newly declared field of a supported type needs no editor registration.
// URL semantics are intentionally explicit rather than inferred from a name.
func TestConfigEditorSemanticFieldDiscovery(t *testing.T) {
	type futureWidget struct {
		Link        string          `yaml:"new-link" editor-semantic:"navigation-url"`
		Icon        customIconField `yaml:"new-icon"`
		Destination string          `yaml:"request-url"`
		Private     string          `yaml:"private-url" editor:"protected" editor-semantic:"navigation-url"`
		Token       string          `yaml:"token" editor-semantic:"navigation-url"`
		Unknown     string          `yaml:"new-setting" editor-semantic:"unknown"`
	}
	var value futureWidget
	if err := yaml.Unmarshal([]byte("new-link: https://example.org/guide\nnew-icon: auto-invert di:plex.png\n"), &value); err != nil {
		t.Fatal(err)
	}
	owner := reflect.ValueOf(&value)
	var found []string
	visitConfigEditorScalars(owner, nil, func(parts []configEditStep, name string) bool {
		found = append(found, name)
		return true
	})
	if !slices.Equal(found, []string{"new-icon", "new-link"}) {
		t.Fatalf("unexpected discovered fields: %v", found)
	}
	for _, tc := range []struct{ name, kind, value string }{
		{"new-icon", "icon", "auto-invert di:plex.png"},
		{"new-link", "url", "https://example.org/guide"},
	} {
		scalar, ok := readConfigEditorScalar(owner, tc.name)
		if !ok || scalar.kind != tc.kind || scalar.value != tc.value {
			t.Fatalf("%s did not retain the configured spelling", tc.name)
		}
		if encoded, ok := scalar.encode(tc.value, 0); !ok || encoded != `"`+tc.value+`"` {
			t.Fatalf("%s did not use the shared YAML scalar encoder", tc.name)
		}
	}
	value.Link = "https://example.org/?token=fixture"
	value.Icon = newCustomIconField("http://example.org/icon.png")
	for _, name := range []string{"new-link", "new-icon", "request-url", "private-url", "token", "new-setting"} {
		if _, ok := readConfigEditorScalar(owner, name); ok {
			t.Errorf("protected field %s was readable", name)
		}
	}
}

// Creation-only requirements explain why a protected input cannot be supplied;
// they do not make existing ordinary settings or server request fields writable.
func TestConfigEditorCompactAndProviderCreationRequirements(t *testing.T) {
	for _, tc := range []struct {
		kind     string
		micro    bool
		property string
	}{
		{"custom-api", false, "template"}, {"custom-api", true, "url"},
		{"dns-stats", false, "service"}, {"dns-stats", true, "service"},
		{"now-playing", false, "server"}, {"now-playing", true, "server"},
		{"latest-media", false, "server"}, {"media-history", false, "server"},
	} {
		owner := configEditWidgetOwner(tc.kind, tc.micro)
		if !slices.ContainsFunc(configEditCreationFields(owner), func(field configEditorCreationField) bool {
			return field.Name == tc.property && field.Kind == "unavailable" && field.Required
		}) {
			t.Errorf("%s (micro=%t) lacks protected required input %s", tc.kind, tc.micro, tc.property)
		}
		if _, ok := configEditCreationLines(owner, nil); ok {
			t.Errorf("%s accepted creation without protected required inputs", tc.kind)
		}
	}
	for _, tc := range []struct {
		kind            string
		micro           bool
		property, child string
	}{
		{"markets", true, "markets", "symbol"},
		{"monitor", true, "sites", "url"},
		{"ics-events", false, "sources", "url"},
	} {
		owner := configEditWidgetOwner(tc.kind, tc.micro)
		fields := configEditCreationFields(owner)
		index := slices.IndexFunc(fields, func(field configEditorCreationField) bool { return field.Name == tc.property })
		if index < 0 || !fields[index].Required || fields[index].Kind != "collection" || !slices.ContainsFunc(fields[index].Children, func(field configEditorCreationField) bool {
			return field.Name == tc.child && field.Required
		}) {
			t.Fatalf("%s missing required collection or child: %s.%s", tc.kind, tc.property, tc.child)
		}
		if _, ok := configEditCreationLines(owner, nil); ok {
			t.Errorf("%s accepted omitted required collection", tc.kind)
		}
		if _, ok := configEditCreationLines(owner, []any{tc.property, []any{}}); ok {
			t.Errorf("%s accepted empty required collection", tc.kind)
		}
	}
	markets := configEditWidgetOwner("markets", true)
	if _, ok := configEditCreationLines(markets, []any{"markets", []any{[]any{"symbol", "SPY"}}}); !ok {
		t.Fatal("valid market collection rejected")
	}
}

func TestConfigEditorFrameSourceCreation(t *testing.T) {
	owner := configEditWidgetOwner("iframe", false)
	fields := configEditCreationFields(owner)
	if !slices.ContainsFunc(fields, func(field configEditorCreationField) bool {
		return field.Name == "source" && field.Kind == "url" && field.Required
	}) {
		t.Fatal("iframe browser destination lacks a required URL control")
	}
	for _, value := range []string{"https://example.org/dashboard", "http://example.org/dashboard"} {
		if _, ok := configEditCreationLines(owner, []any{"source", value}); !ok {
			t.Errorf("ordinary frame URL rejected: %q", value)
		}
	}
	for _, value := range []string{"", "javascript:alert(1)", "data:text/html,fixture", "//example.org", "https://example.org/?token=fixture", "https://user:password@example.org/"} {
		if _, ok := configEditCreationLines(owner, []any{"source", value}); ok {
			t.Errorf("unsafe or unproven frame source accepted: %q", value)
		}
	}
}

func TestConfigEditorSemanticCreationRequirements(t *testing.T) {
	for _, kind := range []string{"bookmark", "link"} {
		owner := configEditWidgetOwner(kind, true)
		fields := configEditCreationFields(owner)
		for _, key := range []string{"title", "url"} {
			if !slices.ContainsFunc(fields, func(field configEditorCreationField) bool { return field.Name == key && field.Required }) {
				t.Fatalf("%s missing required %s creation field", kind, key)
			}
		}
		for _, pairs := range [][]any{nil, {"url", "https://example.org"}, {"title", "Example", "url", ""}, {"title", "Example", "url", "javascript:alert(1)"}} {
			if _, ok := configEditCreationLines(owner, pairs); ok {
				t.Errorf("%s accepted incomplete or unsafe creation", kind)
			}
		}
		lines, ok := configEditCreationLines(owner, []any{"title", "Example", "url", "https://example.org", "same-tab", false, "icon", ""})
		if !ok || !slices.Contains(lines, "same-tab: false") || !slices.Contains(lines, `icon: ""`) {
			t.Fatalf("%s lost explicit overrides or valid creation values", kind)
		}
	}
}

func TestConfigEditorPresentationAndCacheCodecs(t *testing.T) {
	for _, tc := range []struct {
		kind               string
		accepted, rejected []string
	}{
		{"cron", []string{"@daily", "*/15 6-8 * * MON-FRI", "15 6 * * *"}, []string{"", "@every 1s", "TZ=UTC 15 6 * * *", "0 15 6 * * *", "${SECRET}", "15 6 * * *\ncommand"}},
		{"asset-image", []string{"/assets/background.png", "/assets/sub/background.webp"}, []string{"", "/etc/passwd", "/assets/../secret.png", "/assets//image.png", "/assets/${SECRET}.png", "https://example.org/image.png"}},
		{"decoration-icon", []string{"", "mdi:home", "twemoji:1f384", "/assets/holiday.svg"}, []string{"https://example.org/icon.svg", "auto-invert mdi:home", "/assets/../secret.svg", "${SECRET}", "twemoji:110000"}},
	} {
		codec := configEditorScalar{kind: tc.kind}
		for _, value := range tc.accepted {
			if _, ok := codec.encode(value, 0); !ok {
				t.Errorf("%s rejected valid value %q", tc.kind, value)
			}
		}
		for _, value := range tc.rejected {
			if _, ok := codec.encode(value, 0); ok {
				t.Errorf("%s accepted invalid value %q", tc.kind, value)
			}
		}
	}
}
