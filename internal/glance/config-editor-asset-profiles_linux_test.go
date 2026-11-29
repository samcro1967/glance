package glance

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConfigEditorAssetProfileValidation(t *testing.T) {
	if err := validateConfigEditorAssetProfiles(map[string]configEditorAssetProfile{
		"compact": {Stylesheet: "/assets/themes/compact.css"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []map[string]configEditorAssetProfile{
		{"not a label": {Stylesheet: "/assets/style.css"}},
		{"style": {Stylesheet: "https://example.org/style.css"}},
		{"style": {Stylesheet: "/assets/../style.css"}},
		{"style": {Stylesheet: "/assets/%2e%2e/style.css"}},
		{"style": {Stylesheet: "/assets/style.css?token=secret"}},
		{"one": {Stylesheet: "/assets/style.css"}, "two": {Stylesheet: "/assets/style.css"}},
	} {
		if err := validateConfigEditorAssetProfiles(invalid); err == nil {
			t.Fatal("accepted an invalid stylesheet profile")
		}
	}
}

func TestConfigEditStylesheetProfiles(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	assets := filepath.Join(dir, "assets")
	if err := os.Mkdir(assets, 0o700); err != nil {
		t.Fatal(err)
	}
	writeEditSourceFixture(t, assets, "compact.css", ":root { color: white; }\n")
	writeEditSourceFixture(t, assets, "protected.css", ":root { color: yellow; }\n")
	t.Setenv("GLANCE_EDITOR_TEST_STYLESHEET", "/assets/protected.css")
	outside := writeEditSourceFixture(t, dir, "outside.css", ":root { color: black; }\n")
	if err := os.Symlink(outside, filepath.Join(assets, "external.css")); err != nil {
		t.Fatal(err)
	}
	const settings = `  config-inspector:
    editor:
      asset-profiles:
        compact: {stylesheet: /assets/compact.css}
        later: {stylesheet: /assets/later.css}
        external: {stylesheet: /assets/external.css}
        env: {stylesheet: "${GLANCE_EDITOR_TEST_STYLESHEET}"}
theme:
  custom-css-file: "/assets/legacy.css" # preserve comment
  presets:
    compact-preset:
      light: false
pages:
  - name: Home
    theme:
      light: false
    columns:
      - size: full
`
	before := "server:\n  assets-path: " + strconv.Quote(assets) + "\n" + settings
	root := writeEditSourceFixture(t, dir, "glance.yml", before)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := inputs.compile("", nil)
	if err != nil {
		t.Fatal(err)
	}
	profiles := compiled.config.Server.ConfigInspector.Editor.AssetProfiles
	if profiles["env"].Stylesheet != "/assets/protected.css" {
		t.Fatal("fixture profiles were not expanded")
	}
	tree, err := configEditSyntaxTree(compiled.expanded.Contents)
	if err != nil {
		t.Fatal(err)
	}
	if selectors := configEditorStylesheetSelectors(compiled.config, configEditorScope{}); len(selectors) != 0 {
		t.Fatal("advertised profiles to an ordinary writer")
	}
	selectors := configEditorStylesheetSelectors(compiled.config, configEditorScope{profiles: true})
	if len(selectors) != 3 {
		t.Fatalf("got %d stylesheet selectors, want global, preset and page", len(selectors))
	}
	options := configEditorAvailableStylesheetProfiles(document, compiled.config, tree)
	for i := range selectors {
		selectors[i].profileOptions = options
	}
	global := selectors[0]
	for _, denied := range []any{"external", "env", "missing", "/assets/compact.css"} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{global, denied}}); err == nil {
			t.Fatalf("accepted unavailable or unapproved profile %q", denied)
		}
	}
	unprivileged := global
	unprivileged.privilege = 0
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{unprivileged, "compact"}}); err == nil {
		t.Fatal("accepted a stylesheet change without the profile privilege")
	}
	field := configEditorField{Value: "/assets/legacy.css"}
	configEditorStylesheetProfileField(compiled.config, &field, options)
	if field.Value != "" || !slices.Equal(field.Options, []string{"compact"}) {
		t.Fatal("profile choice disclosed an unapproved source string or lost an approved label")
	}
	writeEditSourceFixture(t, assets, "later.css", ":root { color: blue; }\n")
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{global, "later"}}); err == nil {
		t.Fatal("a newly available file was accepted under an earlier handle")
	}
	operations := make([]configEditOperation, 0, len(selectors))
	for _, selector := range selectors {
		operations = append(operations, configEditOperation{selector, "compact"})
	}
	post, err := buildConfigEditCandidate(document, operations)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(
		"/assets/legacy.css", "/assets/compact.css",
		"      light: false\npages:", "      light: false\n      custom-css-file: \"/assets/compact.css\"\npages:",
		"      light: false\n    columns:", "      light: false\n      custom-css-file: \"/assets/compact.css\"\n    columns:",
	).Replace(before)
	if string(post.post) != want {
		t.Fatalf("stylesheet selection changed unrelated source bytes:\n%s", post.post)
	}
}

func TestConfigEditorStylesheetProfileCapability(t *testing.T) {
	assets := t.TempDir()
	writeEditSourceFixture(t, assets, "compact.css", ":root { color: white; }\n")
	writeEditSourceFixture(t, assets, "protected.css", ":root { color: yellow; }\n")
	t.Setenv("GLANCE_EDITOR_TEST_STYLESHEET", "/assets/protected.css")
	content := "theme:\n  custom-css-file: /assets/legacy.css # keep\npages:\n  - name: Home\n    columns:\n      - size: full\n"
	editor, root, before := configEditorHTTPFixtureWithSourceTransform(t, content, false, func(source string) string {
		source = strings.Replace(source, "server:\n", "server:\n  assets-path: "+strconv.Quote(assets)+"\n", 1)
		source = strings.Replace(source, "      restricted-templates: false\n",
			"      restricted-templates: false\n      asset-profiles:\n        compact: {stylesheet: /assets/compact.css}\n        env: {stylesheet: \"${GLANCE_EDITOR_TEST_STYLESHEET}\"}\n", 1)
		return strings.Replace(source, "  config-inspector-writers:", "  config-editor-profile-writers: {local-users: [writer]}\n  config-inspector-writers:", 1)
	})
	handler := editor.server.handler
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	ordinary := editorTestCookie(t, editor, "second", now)
	stylesheet := func(field configEditorField) bool { return field.Property == "theme.custom-css-file" }
	if slices.ContainsFunc(requestTestEditorCapability(t, handler, ordinary).Fields, stylesheet) {
		t.Fatal("ordinary writer received a stylesheet profile")
	}
	capability := requestTestEditorCapability(t, handler, writer)
	index := slices.IndexFunc(capability.Fields, func(field configEditorField) bool {
		return field.Scope == configEditorGlobalScope && stylesheet(field)
	})
	if index < 0 || !slices.Equal(capability.Fields[index].Options, []string{"compact"}) || capability.Fields[index].Value != "" {
		t.Fatal("incorrect or untitled global stylesheet choice")
	}
	reply := configEditorTestRequest(handler, http.MethodGet, configEditorPath, writer, "", "")
	if body := reply.Body.String(); strings.Contains(body, "/assets/legacy.css") || strings.Contains(body, "/assets/compact.css") || strings.Contains(body, "/assets/protected.css") {
		t.Fatal("stylesheet paths reached the configuration editor response")
	}
	apply := func(id, label string) int {
		t.Helper()
		body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":%q}]}`,
			id, capability.Revision, capability.Fields[index].Handle, label)
		return configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body).Code
	}
	if code := apply("arbitrary-stylesheet-choice", "/assets/legacy.css"); code != http.StatusUnprocessableEntity {
		t.Fatalf("arbitrary path choice returned %d", code)
	}
	if code := apply("expanded-stylesheet-choice", "env"); code != http.StatusUnprocessableEntity {
		t.Fatalf("environment-backed profile choice returned %d", code)
	}
	if code := apply("approved-stylesheet-choice", "compact"); code != http.StatusOK {
		t.Fatalf("approved stylesheet choice returned %d", code)
	}
	post, err := os.ReadFile(root)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(before, "custom-css-file: /assets/legacy.css", "custom-css-file: \"/assets/compact.css\"", 1)
	if string(post) != want {
		t.Fatal("stylesheet activation changed unrelated source bytes")
	}
}
