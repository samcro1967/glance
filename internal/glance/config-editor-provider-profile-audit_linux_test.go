package glance

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	editorProviderFixtureURL = "http://127.0.0.1:18089"
	editorProviderARRKey     = "GLANCE_EDITOR_PROVIDER_FIXTURE_ARR"
	editorProviderMediaKey   = "GLANCE_EDITOR_PROVIDER_FIXTURE_MEDIA"
	editorProviderSeerrKey   = "GLANCE_EDITOR_PROVIDER_FIXTURE_SEERR"
)

type editorProviderFixtureProfile struct {
	Type     string         `yaml:"type"`
	Micro    bool           `yaml:"micro,omitempty"`
	Settings map[string]any `yaml:"settings"`
}

type editorProviderFixtureCase struct {
	Catalog string `json:"catalog"`
	Type    string `json:"type"`
	Profile string `json:"profile"`
}

func editorProviderFixtureProfiles() map[string]editorProviderFixtureProfile {
	server := editorProviderFixtureURL
	reference := func(name string) string { return "${" + name + "}" }
	settings := map[string]map[string]any{
		"arr":           {"service": "radarr", "server": server, "api-key": reference(editorProviderARRKey)},
		"custom-api":    {"url": server + "/micro-custom-api", "method": "GET"},
		"dns-stats":     {"service": "adguard", "url": server},
		"extension":     {"url": server + "/visual-test-extension"},
		"ics-events":    {"sources": []map[string]any{{"url": server + "/calendar.ics"}}},
		"latest-media":  {"service": "plex", "server": server, "api-key": reference(editorProviderMediaKey)},
		"media-history": {"service": "plex", "server": server, "api-key": reference(editorProviderMediaKey)},
		"monitor":       {"sites": []map[string]any{{"title": "Local fixture", "url": server + "/visual-test-extension"}}},
		"now-playing":   {"service": "plex", "server": server, "api-key": reference(editorProviderMediaKey)},
		"prometheus":    {"server": server, "query": "up"},
		"seerr":         {"server": server, "api-key": reference(editorProviderSeerrKey)},
		"torrenting":    {"server": server},
	}
	profiles := make(map[string]editorProviderFixtureProfile)
	for _, kind := range []string{"arr", "dns-stats", "extension", "ics-events", "latest-media", "media-history", "now-playing", "prometheus", "seerr", "torrenting"} {
		profiles["fixture-widget-"+kind] = editorProviderFixtureProfile{Type: kind, Settings: settings[kind]}
	}
	for _, kind := range []string{"custom-api", "dns-stats", "monitor", "now-playing"} {
		profiles["fixture-micro-"+kind] = editorProviderFixtureProfile{Type: kind, Micro: true, Settings: settings[kind]}
	}
	return profiles
}

func TestConfigEditorProviderProfileRegistryAudit(t *testing.T) {
	credentials := map[string]string{
		editorProviderARRKey: "visual-fixture-arr-token", editorProviderMediaKey: "visual-fixture-media-token",
		editorProviderSeerrKey: "visual-fixture-seerr-token",
	}
	for key, value := range credentials {
		t.Setenv(key, value)
	}
	profiles := editorProviderFixtureProfiles()
	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(2)
	if err := encoder.Encode(map[string]any{"provider-profiles": profiles}); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	profileYAML := encoded.Bytes()
	indentedProfiles := "      " + strings.ReplaceAll(strings.TrimSuffix(string(profileYAML), "\n"), "\n", "\n      ") + "\n"
	secret := base64.StdEncoding.EncodeToString(make([]byte, AUTH_SECRET_KEY_LENGTH))
	const header = `server:
  config-inspector:
    enabled: true
    editor:
      enabled: true
      origin: https://editor.example
      recovery-directory: %q
      coordination: cooperative
%sauth:
  secret-key: %s
  users:
    writer: {password: synthetic-password}
  config-inspector: {local-users: [writer]}
  config-inspector-writers: {local-users: [writer]}
  config-editor-profile-writers: {local-users: [writer]}
`
	const page = "pages:\n  - name: Home\n    columns:\n      - size: full\n"
	const head = "pages:\n  - name: Home\n    head-widgets:\n      - type: clock\n    columns:\n      - size: full\n"
	const footer = "footer-micro-widgets:\n  left:\n    - type: clock\n      position: 1\n" + page
	const bar = "pages:\n  - name: Home\n    head-widgets:\n      - type: status-bar\n        widgets:\n          - type: clock\n    columns:\n      - size: full\n"
	var cases []editorProviderFixtureCase
	covered := make(map[string]bool)
	for _, catalog := range []struct {
		name, baseline string
		micro          bool
		kinds          []string
		add, remove    configEditSelector
	}{
		{"widget", head, false, slices.Sorted(maps.Keys(widgetRegistry)),
			configEditSelector{region: "head-widgets"}, configEditSelector{region: "head-widgets", widgets: []int{1}}},
		{"footer", footer, true, slices.Sorted(maps.Keys(microWidgetRegistry)),
			configEditSelector{scope: configEditorFooterScope, region: "left"}, configEditSelector{scope: configEditorFooterScope, region: "left", widgets: []int{1}}},
		{"status-bar", bar, true, slices.Sorted(maps.Keys(microWidgetRegistry)),
			configEditSelector{region: "head-widgets", widgets: []int{0}}, configEditSelector{region: "head-widgets", widgets: []int{0, 1}}},
	} {
		for _, kind := range catalog.kinds {
			if kind == "custom-api" && !catalog.micro {
				continue // The standard restricted-template opt-in covers this ordinary widget.
			}
			if _, reason := editorAuditWidgetPairs(kind, catalog.micro, 0); reason == "" {
				continue
			}
			prefix := "fixture-widget-"
			if catalog.micro {
				prefix = "fixture-micro-"
			}
			id := prefix + kind
			t.Run(catalog.name+"/"+kind, func(t *testing.T) {
				if _, ok := profiles[id]; !ok {
					t.Fatal("missing a configured profile for this ordinarily blocked case")
				}
				covered[id] = true
				directory := t.TempDir()
				requireEditRoot(t, directory)
				baseline := fmt.Sprintf(header, filepath.Join(directory, "recovery"), indentedProfiles, secret) + catalog.baseline
				root := writeEditSourceFixture(t, directory, "glance.yml", baseline)
				document, err := readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
				add := catalog.add
				add.structure = configEditProviderProfileAppend
				add.privilege = configEditorProfilePrivilege
				add.profileOptions = []string{id}
				candidate, err := buildConfigEditCandidate(document, []configEditOperation{{add, id}})
				if err != nil {
					t.Fatal(err)
				}
				for key, value := range credentials {
					if bytes.Contains(candidate.post, []byte(value)) {
						t.Fatalf("source contains resolved fixture credential %s", key)
					}
				}
				if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
					t.Fatal(err)
				}
				document, err = readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
				remove := catalog.remove
				remove.structure = configEditProviderProfileRemove
				remove.privilege = configEditorProfilePrivilege
				remove.profileOptions = []string{id}
				restored, err := buildConfigEditCandidate(document, []configEditOperation{{remove, true}})
				if err != nil {
					t.Fatal(err)
				}
				if string(restored.post) != baseline {
					t.Fatal("source differed after removing the configured widget")
				}
				cases = append(cases, editorProviderFixtureCase{Catalog: catalog.name, Type: kind, Profile: id})
			})
		}
	}
	if len(covered) != len(profiles) {
		t.Fatal("a fixture profile is untested")
	}
	if directory := os.Getenv("GLANCE_EDITOR_PROVIDER_FIXTURE_DIR"); directory != "" {
		data, err := json.MarshalIndent(cases, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string][]byte{"provider-profiles.yml": profileYAML, "provider-cases.json": append(data, '\n')} {
			if err := os.WriteFile(filepath.Join(directory, name), content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
