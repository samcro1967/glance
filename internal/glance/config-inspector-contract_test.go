package glance

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
)

func TestConfigInspectorWidgetDescriptions(t *testing.T) {
	for _, name := range []string{"clock", "hacker-news"} {
		got := inspectorWidgetDescription(name)
		if len(got) == 0 || len([]rune(got)) > 220 {
			t.Fatalf("invalid description for %s: %q", name, got)
		}
	}
	if got := inspectorWidgetDescription("hacker-news"); got != "Display stories from Hacker News with configurable sorting and comment links." {
		t.Fatalf("expected plain documented description, got %q", got)
	}
	if got := inspectorWidgetDescription("missing-fixture"); got != "" {
		t.Fatalf("unknown widget returned a description: %q", got)
	}
}

func TestConfigInspectorWidgetDescriptionAliases(t *testing.T) {
	for _, test := range []struct{ name, documentedAs string }{
		{"to-do", "todo"}, {"stocks", "markets"},
	} {
		for _, schema := range configInspectorSchema() {
			if schema.Kind == "widget" && schema.Type == test.name {
				want := inspectorWidgetDescription(test.documentedAs)
				if want == "" || schema.Description != want {
					t.Errorf("%s description = %q, want %q from %s documentation", test.name, schema.Description, want, test.documentedAs)
				}
			}
		}
	}
}

// This checks fixture semantics against literal expectations rather than
// deriving them from the editor's schema or the widget defaults resolver.
func TestConfigInspectorFixtureSemantics(t *testing.T) {
	app := inspectorTestApp(t, inspectorTestConfigCopy(t))
	state := app.configInspector.Load()
	if state == nil || state.Unavailable {
		t.Fatal("fixture snapshot unavailable")
	}
	var view configInspectorProjection
	if err := json.Unmarshal(state.Snapshot, &view); err != nil {
		t.Fatal(err)
	}
	find := func(nodes []*configInspectorNode, label string) *configInspectorNode {
		t.Helper()
		i := slices.IndexFunc(nodes, func(node *configInspectorNode) bool { return node.Label == label })
		if i < 0 {
			t.Fatalf("missing node %q", label)
		}
		return nodes[i]
	}
	for _, tc := range []struct {
		name, state, value, file string
	}{
		{"Local clock", "configured", "false", "config-inspector/widgets.yml"},
		{"Office clock", "inherited", "true", "config-inspector.yml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var search func(*configInspectorNode) *configInspectorNode
			search = func(node *configInspectorNode) *configInspectorNode {
				if node.Label == tc.name {
					return node
				}
				for _, child := range node.Children {
					if found := search(child); found != nil {
						return found
					}
				}
				return nil
			}
			node := search(find(view.Pages, "Home"))
			if node == nil || node.Type != "clock" {
				t.Fatalf("missing clock %s", tc.name)
			}
			i := slices.IndexFunc(node.Fields, func(field configInspectorField) bool { return field.Name == "hide-header" })
			if i < 0 {
				t.Fatal("clock header not projected")
			}
			field := node.Fields[i]
			if field.State != tc.state || field.Value == nil || *field.Value != tc.value ||
				field.Effective == nil || *field.Effective != tc.value || field.Source == nil {
				t.Fatalf("unexpected clock header projection: %+v", field)
			}
			i = slices.IndexFunc(view.Sources, func(source configInspectorSource) bool { return source.ID == field.Source.Occurrence })
			if i < 0 || view.Sources[i].Name != tc.file {
				t.Fatalf("clock value was not attributed to %q", tc.file)
			}
		})
	}
	server := find(view.Global, "Server")
	if server.Scope != "server-summary" || len(server.Fields) != 0 {
		t.Fatalf("fixture server summary exposes fields other than the configured proxy setting: %+v", server.Fields)
	}
	tools := find(view.Pages, "Tools")
	if find(tools.Children, "Page theme override").Source == nil {
		t.Fatal("configured page theme has no proven source")
	}
	home := find(view.Pages, "Home")
	if override := find(home.Children, "Page theme override"); override.Source != nil || override.Reason != "No direct source definition" {
		t.Fatal("fixture's omitted page theme was projected as configured")
	}
}

// Inherited labels must match the existing resolver and remain source-proven.
func TestConfigInspectorInheritedPresentationTitle(t *testing.T) {
	for _, tc := range []struct{ name, title, expected string }{
		{"literal", "Inherited clock", "Inherited clock"},
		{"substitution", "${GLANCE_INSPECTOR_TITLE_SECRET}", ""},
		{"path-like", "TV/Movies", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GLANCE_INSPECTOR_TITLE_SECRET", "PROTECTEDTITLEMARKER")
			path := inspectorTestConfigCopy(t)
			replaceInspectorFixture(t, path, "      hide-header: true\n", "      hide-header: true\n      title: "+tc.title+"\n")
			replaceInspectorFixture(t, filepath.Join(filepath.Dir(path), "config-inspector", "widgets.yml"), "      title: Local clock\n", "")
			state := inspectorTestApp(t, path).configInspector.Load()
			if state == nil || state.Unavailable {
				t.Fatal("fixture snapshot unavailable")
			}
			if bytes.Contains(state.Snapshot, []byte("PROTECTEDTITLEMARKER")) {
				t.Fatal("substituted title leaked")
			}
			var view configInspectorProjection
			if err := json.Unmarshal(state.Snapshot, &view); err != nil {
				t.Fatal(err)
			}
			var found *configInspectorField
			var walk func(*configInspectorNode)
			walk = func(node *configInspectorNode) {
				if node.Type == "clock" && node.Label == "clock" {
					for i := range node.Fields {
						if node.Fields[i].Name == "title" && node.Fields[i].Origin == "Widget type default" {
							found = &node.Fields[i]
						}
					}
				}
				for _, child := range node.Children {
					walk(child)
				}
			}
			for _, page := range view.Pages {
				walk(page)
			}
			if found == nil {
				t.Fatal("missing inherited title metadata")
			}
			if tc.expected != "" {
				if found.State != "inherited" || found.Value == nil || *found.Value != tc.expected || found.Source == nil {
					t.Fatalf("unexpected inherited title: %+v", found)
				}
			} else if found.Value != nil {
				t.Fatal("protected title was projected")
			}
		})
	}
}
