package glance

import (
	"encoding/json"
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
