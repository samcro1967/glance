package glance

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConfigEditorDashboardColumnSizes(t *testing.T) {
	const original = `pages:
  - name: Home
    columns:
      - size: "medium" # preserve column comment
        widgets:
          - type: clock
            title: Keep first
      - size: medium
        widgets:
          - type: clock
            title: Keep second
      - size: 'medium'
        widgets: []
`
	editor, root, source := configEditorHTTPFixtureWithContent(t, original)
	writer := editorTestCookie(t, editor, "writer", time.Now())
	handler := editor.server.handler
	capability := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	var handle string
	for _, field := range capability.Fields {
		if field.Property != configEditColumnSizesAction {
			continue
		}
		handle = field.Handle
		if !slices.Contains(field.Options, "small,full,small") || slices.Contains(field.Options, "small,medium,small") {
			t.Fatalf("unexpected column combinations: %v", field.Options)
		}
	}
	if handle == "" {
		t.Fatal("verified column layout received no selector")
	}
	for _, test := range []struct {
		name, value, want string
		status            int
	}{
		{"reject invalid combination", "small,medium,small", source, http.StatusUnprocessableEntity},
		{"preserve column order and content", "small,full,small", strings.NewReplacer(
			`"medium"`, `"small"`, "size: medium", "size: full", "'medium'", "'small'",
		).Replace(source), http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":%q}]}`,
				strings.ReplaceAll(test.name, " ", "-"), capability.Revision, handle, test.value)
			response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body)
			if response.Code != test.status {
				t.Fatalf("response = %d: %s", response.Code, response.Body.String())
			}
			got, err := os.ReadFile(root)
			if err != nil || string(got) != test.want {
				t.Fatalf("unexpected configuration bytes: %v\n%s", err, got)
			}
		})
	}
}

func TestConfigEditorAstronomySection(t *testing.T) {
	const page = `pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: astronomy
            latitude: 38.81
            longitude: -90.7
            timezone: America/Chicago
            sections: `
	for _, test := range []struct{ name, before, after string }{
		{"flow", "[sun, 'moon'] # preserve\n", "[events, 'moon'] # preserve\n"},
		{"block", "\n              - sun # preserve\n              - 'moon'\n", "\n              - events # preserve\n              - 'moon'\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			editor, root, source := configEditorHTTPFixtureWithContent(t, page+test.before)
			writer := editorTestCookie(t, editor, "writer", time.Now())
			handler := editor.server.handler
			capability := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
			var handle string
			for _, field := range capability.Fields {
				if field.Property == "sections[1]" {
					handle = field.Handle
					if field.Value != "sun" || field.CanReset || !slices.Equal(field.Options, astronomySectionNames) {
						t.Fatalf("unexpected astronomy section capability: %+v", field)
					}
				}
			}
			if handle == "" {
				t.Fatal("missing literal astronomy section capability")
			}
			for _, value := range []string{"unknown", "events"} {
				status, want := http.StatusUnprocessableEntity, source
				if value == "events" {
					status, want = http.StatusOK, strings.Replace(source, test.before, test.after, 1)
				}
				body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":%q}]}`,
					"astronomy-section-"+value, capability.Revision, handle, value)
				response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body)
				if response.Code != status {
					t.Fatalf("response = %d: %s", response.Code, response.Body.String())
				}
				got, err := os.ReadFile(root)
				if err != nil || string(got) != want {
					t.Fatalf("unexpected configuration bytes: %v\n%s", err, got)
				}
			}
		})
	}
}
