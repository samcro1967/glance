package glance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRetiredIntegrationsEditorAvailabilityAndApply(t *testing.T) {
	editor, root, original := configEditorHTTPFixtureWithSourceTransform(t, retiredIntegrationRoot, false, func(source string) string {
		return strings.Replace(source, "      restricted-templates: false\n", "      restricted-templates: false\n"+retiredIntegrationProfiles, 1)
	}, map[string]string{"widgets.yml": retiredIntegrationWidgets})
	handler := editor.server.handler
	writer := editorTestCookie(t, editor, "writer", time.Now())
	reader := editorTestCookie(t, editor, "reader", time.Now())
	for _, tc := range []struct {
		token string
		code  int
	}{{writer, http.StatusOK}, {reader, http.StatusForbidden}} {
		response := configEditorTestRequest(handler, http.MethodGet, configEditorPath+"/availability", tc.token, "", "")
		if response.Code != tc.code {
			t.Fatalf("editor availability = %d, want %d", response.Code, tc.code)
		}
		if tc.code == http.StatusOK {
			var available configEditorAvailability
			if json.Unmarshal(response.Body.Bytes(), &available) != nil || available.Writable == 0 {
				t.Fatal("no writable settings with legacy YAML")
			}
		}
	}
	global := requestTestScopedCapability(t, handler, writer, "global", "")
	if len(global.Fields) == 0 || global.SourceProven == 0 {
		t.Fatal("global editor is not writable")
	}
	page := requestTestScopedCapability(t, handler, writer, "page:0:0", global.Revision)
	field := requireTestEditorPageField(t, page, 0, "center-vertically")
	for _, option := range page.Fields {
		if len(option.Widgets) == 2 && option.Widgets[0] == 0 && option.Widgets[1] == 0 {
			t.Fatal("retired widget received an editable capability")
		}
	}
	for index, value := range []bool{true, false} {
		body := fmt.Sprintf(`{"requestId":"retired-compatibility-%d","baseRevision":%q,"operations":[{"handle":%q,"value":%t}]}`,
			index, page.Revision, field.Handle, value)
		response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, page.CSRF, body)
		var result configEditorStatus
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Outcome != "activated" {
			t.Fatalf("Apply with retired configuration failed: %d %s", response.Code, response.Body.String())
		}
		if editor.generation.runtime.app.Config.Pages[0].CenterVertically != value {
			t.Fatal("active page did not reflect Apply")
		}
		expected := original
		if value {
			expected = strings.Replace(expected, "center-vertically: false", "center-vertically: true", 1)
		}
		if actual, err := os.ReadFile(root); err != nil || string(actual) != expected {
			t.Fatalf("Apply changed unrelated root YAML: %v", err)
		}
		if data, err := os.ReadFile(filepath.Join(filepath.Dir(root), "widgets.yml")); err != nil || string(data) != retiredIntegrationWidgets {
			t.Fatalf("Apply changed unrelated included legacy YAML: %v", err)
		}
		page = requestTestScopedCapability(t, handler, writer, "page:0:0", "")
		field = requireTestEditorPageField(t, page, 0, "center-vertically")
	}
}
