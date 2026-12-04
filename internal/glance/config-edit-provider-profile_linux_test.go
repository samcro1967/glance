package glance

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestConfigEditProviderProfileLifecycleKeepsReferences(t *testing.T) {
	t.Setenv("GLANCE_PROFILE_TEST_AUTH", "private-fixture-token")
	signature := filepath.Join(t.TempDir(), "signature")
	if err := os.WriteFile(signature, []byte("private-fixture-signature\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLANCE_PROFILE_TEST_SIGNATURE_FILE", signature)
	const pages = "pages:\n  - name: Home\n    head-widgets: []\n    columns:\n      - size: full\n"
	const profiles = `      provider-profiles:
        observed:
          type: custom-api
          settings:
            url: https://example.test/base
            headers:
              Authorization: ${GLANCE_PROFILE_TEST_AUTH}
            parameters:
              X-Amz-Signature: ${readFileFromEnv:GLANCE_PROFILE_TEST_SIGNATURE_FILE}
            subrequests:
              report: {url: 'https://example.test/report', method: POST}
            editor-template-json-fields: [status.name]
            template: '<p>{{ .EditorValue "status.name" }}</p>'
        next:
          type: custom-api
          settings:
            url: https://example.test/next
            timeout: 13s
            body: static payload
            headers:
              Authorization: ${GLANCE_PROFILE_TEST_AUTH}
            template: static
`
	_, path, baseline := configEditorHTTPFixtureWithSourceTransform(t, pages, true, func(source string) string {
		source = strings.Replace(source, "      restricted-templates: true\n", "      restricted-templates: true\n"+profiles, 1)
		return strings.Replace(source, "  config-inspector-writers:", "  config-editor-profile-writers: {local-users: [writer]}\n  config-inspector-writers:", 1)
	})
	write := func(image string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(image), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	apply := func(selector configEditSelector, value any) *configEditCandidate {
		t.Helper()
		document, err := readConfigEditDocument(path)
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
		if err != nil {
			t.Fatalf("%s returned %v", selector.structure, err)
		}
		if strings.Contains(string(candidate.post), "private-fixture-token") ||
			strings.Contains(string(candidate.post), "private-fixture-signature") || strings.Contains(string(candidate.post), signature) {
			t.Fatal("editor wrote an expanded profile credential")
		}
		write(string(candidate.post))
		return candidate
	}
	selector := configEditSelector{region: "head-widgets", structure: configEditProviderProfileAppend,
		privilege: configEditorProfilePrivilege, profileOptions: []string{"observed", "next"}}
	added := apply(selector, "observed")
	instance := added.compiled.config.Pages[0].HeadWidgets[0].(*customAPIWidget)
	if instance.httpRequest.Header.Get("Authorization") != "private-fixture-token" ||
		instance.httpRequest.URL.Query().Get("X-Amz-Signature") != "private-fixture-signature" ||
		len(instance.EditorTemplateJSONFields) != 1 || instance.EditorTemplateJSONFields[0] != "status.name" ||
		strings.Count(string(added.post), "${GLANCE_PROFILE_TEST_AUTH}") != 3 ||
		strings.Count(string(added.post), "${readFileFromEnv:GLANCE_PROFILE_TEST_SIGNATURE_FILE}") != 2 {
		t.Fatal("profile did not preserve the reference through activation")
	}
	if strings.Count(string(added.post), "follow-redirects: false") != 2 ||
		instance.FollowRedirects == nil || *instance.FollowRedirects ||
		instance.Subrequests["report"].FollowRedirects == nil || *instance.Subrequests["report"].FollowRedirects {
		t.Fatal("profile did not persist the primary and named request redirect policy")
	}
	selector.widgets = []int{0}
	selector.structure = configEditProviderProfileReplace
	replaced := apply(selector, "next")
	instance = replaced.compiled.config.Pages[0].HeadWidgets[0].(*customAPIWidget)
	if instance.URL != "https://example.test/next" || instance.httpRequest.Header.Get("Authorization") != "private-fixture-token" {
		t.Fatal("whole-definition replacement changed the authorized profile configuration")
	}
	document, err := readConfigEditDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	ordinary := configEditSelector{region: "head-widgets", widgets: []int{0}, property: "body-type"}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{ordinary, "string"}}); !errors.Is(err, errConfigEditSource) {
		t.Fatalf("ordinary edits could rewrite the approved body encoding: %v", err)
	}
	selector.structure = configEditProviderProfileRemove
	removed := apply(selector, true)
	if len(removed.compiled.config.Pages[0].HeadWidgets) != 0 ||
		string(removed.post) != strings.Replace(baseline, "head-widgets: []", "head-widgets: \n      []", 1) {
		t.Fatalf("profile removal changed unrelated source")
	}
}

func TestConfigEditProviderProfileRedirectPolicyRejectsOverrides(t *testing.T) {
	for _, fixture := range []struct{ kind, raw, effective string }{
		{"extension", "follow-redirects: true", "follow-redirects: true"},
		{"custom-api", "follow-redirects: ${PROFILE_FOLLOW}", "follow-redirects: false"},
		{"custom-api", `subrequests: {reports: {follow-redirects: true}}`, `subrequests: {reports: {follow-redirects: true}}`},
	} {
		var raw, effective yaml.Node
		if err := errors.Join(yaml.Unmarshal([]byte(fixture.raw), &raw), yaml.Unmarshal([]byte(fixture.effective), &effective)); err != nil {
			t.Fatal(err)
		}
		if configEditProviderProfileRedirectPolicy(fixture.kind, raw.Content[0], effective.Content[0]) {
			t.Errorf("accepted a redirect policy override in %s", fixture.kind)
		}
	}
}

func TestConfigEditProviderRemovalSurvivesCatalogChanges(t *testing.T) {
	const original = `      provider-profiles:
        safe:
          type: custom-api
          settings: {title: Copied fixture, template: Static}
`
	const legacy = `      - type: custom-api
        template: Existing configuration
        headers:
          Authorization: operator-owned
`
	pages := "pages:\n  - name: Home\n    head-widgets:\n" + legacy + "    columns:\n      - size: full\n"
	_, filename, before := configEditorHTTPFixtureWithSourceTransform(t, pages, true, func(source string) string {
		return strings.Replace(source, "      restricted-templates: true\n",
			"      restricted-templates: true\n"+original, 1)
	})
	read := func() *configEditDocument {
		t.Helper()
		document, err := readConfigEditDocument(filename)
		if err != nil {
			t.Fatal(err)
		}
		return document
	}
	write := func(source string) {
		t.Helper()
		if err := os.WriteFile(filename, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	add := configEditSelector{region: "head-widgets", structure: configEditProviderProfileAppend,
		privilege: configEditorProfilePrivilege, profileOptions: []string{"safe"}}
	created, err := buildConfigEditCandidate(read(), []configEditOperation{{add, "safe"}})
	if err != nil {
		t.Fatal(err)
	}
	remove := add
	remove.structure, remove.widgets, remove.profileOptions = configEditProviderProfileRemove, []int{1}, nil
	for _, modifiedCatalog := range []string{
		"", strings.Replace(original, "          type:", "          disabled: true\n          type:", 1),
		strings.Replace(original, "Copied fixture", "New recipe contents", 1),
	} {
		t.Run(modifiedCatalog, func(t *testing.T) {
			source := strings.Replace(string(created.post), original, modifiedCatalog, 1)
			write(source)
			document := read()
			inputs, err := freezeConfigEditInputs(document)
			if err != nil {
				t.Fatal(err)
			}
			compilation, err := inputs.compile("", nil)
			if err != nil || compilation.config.Pages[0].HeadWidgets[1].(*customAPIWidget).Title != "Copied fixture" {
				t.Fatalf("catalog update changed the copied runtime widget: %v", err)
			}
			available := configEditProviderProfileSelectors(compilation.config, []configEditSelector{{region: "head-widgets", widgets: []int{1}, structure: configEditRemove}})
			if !slices.ContainsFunc(available, func(selector configEditSelector) bool { return selector.structure == configEditProviderProfileRemove }) {
				t.Fatal("marked copy lost removal when the catalog changed")
			}
			removed, err := buildConfigEditCandidate(document, []configEditOperation{{remove, true}})
			if err != nil || string(removed.post) != strings.Replace(before, original, modifiedCatalog, 1) {
				t.Fatalf("removing the copied widget failed source preservation: %v", err)
			}
		})
	}
	remove.widgets = []int{0}
	legacyConfig := strings.Replace(before, original, "", 1)
	write(legacyConfig)
	if _, err := buildConfigEditCandidate(read(), []configEditOperation{{remove, true}}); err == nil {
		t.Fatal("legacy removal was available without operator opt-in")
	}
	legacyConfig = strings.Replace(legacyConfig, "      restricted-templates: true\n",
		"      restricted-templates: true\n      allow-legacy-provider-removal: true\n", 1)
	write(legacyConfig)
	ordinary := remove
	ordinary.privilege = 0
	if _, err := buildConfigEditCandidate(read(), []configEditOperation{{ordinary, true}}); err == nil {
		t.Fatal("ordinary writer received legacy provider removal")
	}
	removed, err := buildConfigEditCandidate(read(), []configEditOperation{{remove, true}})
	if err != nil || len(removed.compiled.config.Pages[0].HeadWidgets) != 0 ||
		string(removed.post) != strings.Replace(legacyConfig, legacy, "      []\n", 1) {
		t.Fatalf("opt-in legacy provider removal did not preserve source: %v", err)
	}
}

func TestConfigEditProviderPolicyBlocksIndirectChanges(t *testing.T) {
	const source = `pages:
  - name: Empty calendar
    head-widgets:
      - type: calendar
        editor-provider-policy: isolated-v1
    columns:
      - size: full
  - name: Watch
    head-widgets:
      - type: change-detection
        editor-provider-policy: isolated-v1
        watches:
          - fixed-watch
    columns:
      - size: full
`
	dir := t.TempDir()
	requireEditRoot(t, dir)
	filename := writeEditSourceFixture(t, dir, "glance.yml", source)
	document, err := readConfigEditDocument(filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []configEditOperation{
		{configEditSelector{scope: configEditDefinition, structure: configEditCopyPage}, "Copy"},
		{configEditSelector{scope: configEditDefinition, structure: configEditRemovePage}, true},
		{configEditSelector{page: 1, region: "head-widgets", widgets: []int{0}, structure: configEditRemoveItem,
			collection: true, parts: []configEditStep{{key: "watches"}, {index: 0}}}, true},
	} {
		_, err := buildConfigEditCandidate(document, []configEditOperation{operation})
		expected := errConfigEditSource
		if operation.selector.structure == configEditCopyPage {
			expected = errConfigEditOperations
		}
		if !errors.Is(err, expected) {
			t.Fatalf("protected or retired operation %s returned %v", operation.selector.structure, err)
		}
	}
}

func TestConfigEditProviderProfileRejectsUnprovenSettings(t *testing.T) {
	type sourcePair struct{ name, raw, effective string }
	fixtures := []sourcePair{
		{"credential literal", "headers: {Authorization: actual}\n", ""},
		{"credential query", "url: 'https://example.test/path?signature=actual'\n", ""},
		{"partial interpolation", "url: 'https://example.test/path?token=${TOKEN}'\n", "url: 'https://example.test/path?token=actual'\n"},
		{"unexpanded reference", "api-key: '${TOKEN}'\n", ""},
		{"unexpanded file reference", "api-key: '${readFileFromEnv:TOKEN_FILE}'\n", ""},
		{"direct file reference", "api-key: '${readFileFromEnv:/fixture/path}'\n", "api-key: substituted\n"},
		{"nested include", "body: {'$include': arbitrary.yml}\n", ""},
		{"nested alias", "body: &x {child: *x}\n", ""},
		{"substituted key", "'${TOKEN}': harmless\n", "from-operator: harmless\n"},
		{"substitution changed node shape", "body: ${TOKEN}\n", "body: {child: injected}\n"},
		{"substituted template", "template: ${LAYOUT}\n", "template: '<p>App</p>'\n"},
		{"substituted expanded template", "expanded-template: ${LAYOUT}\n", "expanded-template: '<p>App</p>'\n"},
		{"substituted template field", "editor-template-json-fields: ['${FIELD}']\n", "editor-template-json-fields: [app.status]\n"},
		{"substituted unsafe flag", "allow-potentially-dangerous-html: ${FLAG}\n", "allow-potentially-dangerous-html: false\n"},
		{"substituted public title", "title: ${secret:dashboard}\n", "title: sensitive-value\n"},
		{"substituted public link", "sites: [{url: '${secret:dashboard}'}]\n", "sites: [{url: https://example.test/value}]\n"},
		{"substituted public body field", "body: {label: '${secret:dashboard}'}\n", "body: {label: sensitive-value}\n"},
	}
	for _, key := range []string{"X-Amz-Signature", "x-amz-credential", "X-Goog-Signature", "X_GOOG_CREDENTIAL", "AWSAccessKeyId", "GoogleAccessId", "Key-Pair-Id"} {
		fixtures = append(fixtures,
			sourcePair{"signed URL " + key, "url: 'https://example.test/path?" + key + "=actual'\n", ""},
			sourcePair{"signed parameter " + key, "parameters: {" + key + ": actual}\n", ""},
		)
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			if fixture.effective == "" {
				fixture.effective = fixture.raw
			}
			var raw, effective yaml.Node
			if err := errors.Join(yaml.Unmarshal([]byte(fixture.raw), &raw), yaml.Unmarshal([]byte(fixture.effective), &effective)); err != nil {
				t.Fatal(err)
			}
			if configEditProviderProfileRawSafe(raw.Content[0], effective.Content[0]) {
				t.Fatal("unsafe source was accepted")
			}
		})
	}
}

func TestConfigEditProviderProfileTemplateDataScope(t *testing.T) {
	configuration := map[string]configEditorProviderProfile{"service": {
		Type: "custom-api",
		Settings: map[string]any{
			"template":                    `<p>{{ .EditorValue "display.status" }}</p>`,
			"editor-template-json-fields": []any{"display.status"},
		},
	}}
	if err := validateConfigEditorProviderProfiles(configuration, true); err != nil {
		t.Fatal(err)
	}
	if err := validateConfigEditorProviderProfiles(configuration, false); err == nil {
		t.Fatal("approved profile skipped the restricted-template opt-in")
	}
	configuration["service"].Settings["editor-template-json-fields"] = []any{"unrelated.status"}
	if err := validateConfigEditorProviderProfiles(configuration, true); err == nil {
		t.Fatal("profile template could read fields outside its disclosure list")
	}
}
