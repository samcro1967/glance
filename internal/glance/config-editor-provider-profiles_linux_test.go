//go:build linux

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

func TestConfigEditorProviderProfileCapability(t *testing.T) {
	const secret = "synthetic-profile-private-value"
	t.Setenv("GLANCE_EDITOR_PROFILE_TEST_SECRET", secret)
	editor, root, source := configEditorHTTPFixtureWithSourceTransform(t,
		"pages:\n  - name: Home\n    columns:\n      - size: full\n", true, func(source string) string {
			source = strings.Replace(source, "      restricted-templates: true\n", "      restricted-templates: true\n"+
				"      provider-profiles:\n"+
				"        compiled-example:\n"+
				"          type: custom-api\n"+
				"          settings:\n"+
				"            url: http://127.0.0.1:9/fixture\n"+
				"            headers:\n"+
				"              Authorization: \"${GLANCE_EDITOR_PROFILE_TEST_SECRET}\"\n"+
				"            template: Example\n"+
				"        signed-url-literal:\n"+
				"          type: custom-api\n"+
				"          settings: {url: 'https://example.test/?X-Amz-Signature=fixture-signature', template: Example}\n"+
				"        signed-parameter-literal:\n"+
				"          type: custom-api\n"+
				"          settings:\n"+
				"            url: https://example.test\n"+
				"            parameters: {X-Goog-Signature: fixture-signature}\n"+
				"            template: Example\n", 1)
			return strings.Replace(source, "  config-inspector-writers:", "  config-editor-profile-writers: {local-users: [writer]}\n  config-inspector-writers:", 1)
		})
	handler := editor.server.handler
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	second := editorTestCookie(t, editor, "second", now)
	if slices.ContainsFunc(requestTestEditorCapability(t, handler, second).Fields, func(field configEditorField) bool {
		return field.Property == configEditProviderProfileAppend
	}) {
		t.Fatal("ordinary writer received a provider profile capability")
	}
	isProfileColumn := func(field configEditorField) bool {
		return field.Property == configEditProviderProfileAppend && field.Region == "widgets" && field.Column == 0
	}
	capability := requestTestEditorCapability(t, handler, writer)
	i := slices.IndexFunc(capability.Fields, isProfileColumn)
	if i < 0 || !slices.Equal(capability.Fields[i].Options, []string{"compiled-example"}) {
		t.Fatal("granted administrator did not receive the expected profile choice")
	}
	response := configEditorTestRequest(handler, http.MethodGet, configEditorPath, writer, "", "")
	if body := response.Body.String(); strings.Contains(body, secret) || strings.Contains(body, "fixture-signature") || strings.Contains(body, "127.0.0.1:9") ||
		strings.Contains(body, "GLANCE_EDITOR_PROFILE_TEST_SECRET") {
		t.Fatal("provider profile contents reached the browser")
	}
	path := configEditorPath + "/transactions"
	apply := func(id, profile string) int {
		t.Helper()
		body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":%q}]}`,
			id, capability.Revision, capability.Fields[i].Handle, profile)
		return configEditorTestRequest(handler, http.MethodPost, path, writer, capability.CSRF, body).Code
	}
	for _, option := range []string{"unissued", "signed-url-literal", "signed-parameter-literal"} {
		if code := apply("deny-profile-"+option, option); code != http.StatusUnprocessableEntity {
			t.Fatalf("option %s returned %d", option, code)
		}
	}
	active := editor.generation.runtime.app
	grants := active.Config.Auth.ConfigEditorProfileWriters
	active.Config.Auth.ConfigEditorProfileWriters = configInspectorGrants{}
	if code := apply("revoked-profile-only", "compiled-example"); code != http.StatusForbidden {
		t.Fatalf("revoked provider profile handle returned %d", code)
	}
	if post, err := os.ReadFile(root); err != nil || string(post) != source {
		t.Fatal("revoked provider profile changed source")
	}
	unprivileged := requestTestEditorCapability(t, handler, writer)
	if slices.ContainsFunc(unprivileged.Fields, isProfileColumn) || !slices.ContainsFunc(unprivileged.Fields, func(field configEditorField) bool {
		return field.Property == configEditAppendWidget
	}) {
		t.Fatal("revoking the profile grant did not preserve only ordinary editing")
	}
	active.Config.Auth.ConfigEditorProfileWriters = grants
	capability = requestTestEditorCapability(t, handler, writer)
	i = slices.IndexFunc(capability.Fields, isProfileColumn)
	if i < 0 {
		t.Fatal("restored profile grant did not return the profile control")
	}
	if code := apply("insert-approved-profile", "compiled-example"); code != http.StatusOK {
		t.Fatalf("approved profile returned %d", code)
	}
	post, err := os.ReadFile(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(post), secret) ||
		strings.Count(string(post), "${GLANCE_EDITOR_PROFILE_TEST_SECRET}") != 2 ||
		!strings.HasPrefix(string(post), source) {
		t.Fatal("source changed outside the approved insertion or stored expanded data")
	}
}
