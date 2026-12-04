package glance

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestConfigEditMountpointDisplayNames(t *testing.T) {
	const ordinaryRoot = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n"
	const microRoot = "pages:\n  - name: Home\n    head-widgets:\n      $include: widgets.yml\n    columns:\n      - size: full\n"
	const mountpoint = "/private/operator-volume"
	const ordinary = "- type: server-stats\r\n  servers:\r\n    - type: local\r\n      mountpoints:\r\n        " + mountpoint +
		":\r\n          name: 'Archive' # keep\r\n          hide: true\r\n"
	const micro = "- type: status-bar\r\n  widgets:\r\n    - type: server-stats\r\n      servers:\r\n        - type: remote\r\n          url: https://agent.example.test\r\n          mountpoints:\r\n            " + mountpoint +
		":\r\n              name: 'Archive'\r\n              hide: false\r\n"
	for _, fixture := range []struct{ kind, root, yaml string }{{"ordinary", ordinaryRoot, ordinary}, {"micro", microRoot, micro}} {
		t.Run(fixture.kind, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", fixture.root)
			writeEditSourceFixture(t, dir, "widgets.yml", fixture.yaml)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			inputs, err := freezeConfigEditInputs(document)
			if err != nil {
				t.Fatal(err)
			}
			baseline, err := inputs.compile("", nil)
			if err != nil {
				t.Fatal(err)
			}
			tree, err := configEditSyntaxTree(baseline.expanded.Contents)
			if err != nil {
				t.Fatal(err)
			}
			selectors := configEditorSelectors(baseline.config, nil)
			index := slices.IndexFunc(selectors, func(selector configEditSelector) bool {
				return selector.propertyName() == "servers[1].mountpoints.mountpoint-1.name"
			})
			if index < 0 {
				t.Fatal("mountpoint display name selector absent")
			}
			for _, selector := range selectors {
				if strings.Contains(selector.propertyName(), mountpoint) {
					t.Fatal("private mountpoint path exposed in a public field name")
				}
				if strings.Contains(selector.propertyName(), ".mountpoints.") && selector.property != "name" {
					t.Fatalf("exposed non-presentation mountpoint setting %q", selector.propertyName())
				}
			}
			selector := selectors[index]
			property, err := describeConfigEdit(document, baseline, tree, selector)
			if err != nil {
				t.Fatal(err)
			}
			wire, err := json.Marshal(configEditorField{Property: selector.propertyName(), Value: property.scalar.value})
			if err != nil || bytes.Contains(wire, []byte(mountpoint)) {
				t.Fatal("private path exposed in browser metadata")
			}
			if property.removal.occurrence != 0 {
				t.Fatal("resetting the label would expose the raw path in the widget")
			}
			for _, clearing := range []any{"", configEditReset{}} {
				if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, clearing}}); !errors.Is(err, errConfigEditOperations) {
					t.Fatalf("clearing the label was not rejected: %v", err)
				}
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "Cold storage"}})
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Replace(fixture.yaml, "'Archive'", "'Cold storage'", 1)
			if string(candidate.post) != want || !strings.HasSuffix(candidate.target.path, "widgets.yml") {
				t.Fatal("name edit changed the mountpoint path, original file, line endings or unrelated settings")
			}
			for _, action := range []string{configEditAddNamedEntry, configEditRemoveNamedEntry} {
				forged := selector
				forged.property, forged.structure = action, action
				if action == configEditAddNamedEntry {
					forged.parts = forged.parts[:len(forged.parts)-1]
				}
				if _, err := buildConfigEditCandidate(document, []configEditOperation{{forged, true}}); !errors.Is(err, errConfigEditOperations) {
					t.Fatalf("mountpoint membership operation was not rejected: %v", err)
				}
			}
		})
	}
}

func TestConfigEditMountpointProfileOperations(t *testing.T) {
	const initial = `server:
  config-inspector:
    editor:
      mountpoint-profiles:
        archive:
          path: /allowed/archive
        backup:
          path: /allowed/backup
        private-variable:
          path: ${MOUNTPOINT_PRIVATE_PATH}
        remote-only:
          path: /allowed/remote
          agent-url: https://agent.example.test
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: server-stats
            servers:
              - type: local
                hide-mountpoints-by-default: true # retain
`
	t.Setenv("MOUNTPOINT_PRIVATE_PATH", "/private/do-not-copy")
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", initial)
	read := func() *configEditDocument {
		t.Helper()
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		return document
	}
	base := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditMountpointAdd,
		parts: []configEditStep{{key: "servers"}, {index: 0}, {key: "mountpoints"}}}
	for _, operation := range []configEditOperation{{base, "archive"}} {
		if _, err := buildConfigEditCandidate(read(), []configEditOperation{operation}); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("writer without the profile privilege was not rejected: %v", err)
		}
	}
	base.privilege = configEditorProfilePrivilege
	for _, value := range []string{"/unapproved/path", "remote-only", "private-variable"} {
		if _, err := buildConfigEditCandidate(read(), []configEditOperation{{base, value}}); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("unapproved mountpoint was not rejected: %v", err)
		}
	}
	apply := func(t *testing.T, selector configEditSelector, value any) string {
		t.Helper()
		candidate, err := buildConfigEditCandidate(read(), []configEditOperation{{selector, value}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root, candidate.post, 0o600); err != nil {
			t.Fatal(err)
		}
		return string(candidate.post)
	}
	const settings = "                mountpoints:\n                  /allowed/archive:\n                    name: \"archive\"\n                    hide: false\n"
	// Insertion may precede or follow the first literal setting depending on
	// the parent mapping's proved boundary.
	current := apply(t, base, "archive")
	if strings.Replace(current, settings, "", 1) != initial {
		t.Fatal("mountpoint creation changed bytes outside the new entry")
	}
	entry := append(slices.Clone(base.parts), configEditStep{key: "/allowed/archive", label: "archive"})
	base.parts, base.structure = entry, configEditMountpointHide
	hidden := strings.Replace(current, "                    hide: false", "                    hide: true", 1)
	if actual := apply(t, base, true); actual != hidden {
		t.Fatal("hiding a profile changed unrelated bytes")
	}
	base.structure = configEditMountpointShow
	if actual := apply(t, base, true); actual != current {
		t.Fatal("showing a profile did not restore its visibility")
	}
	base.structure = configEditMountpointRekey
	changed := strings.Replace(current, "/allowed/archive:\n", "\"/allowed/backup\":\n", 1)
	if actual := apply(t, base, "backup"); actual != changed {
		t.Fatal("re-key changed bytes outside the mountpoint identity")
	}
	base.parts = append(slices.Clone(base.parts[:3]), configEditStep{key: "/allowed/backup", label: "backup"})
	base.structure = configEditMountpointRemove
	if actual := apply(t, base, true); actual != initial {
		t.Fatal("removing the last profile entry did not restore its original source")
	}

	const explicit = "            servers:\n              - type: local\n                hide-mountpoints-by-default: true # retain\n"
	base.parts, base.structure = base.parts[:3], configEditMountpointAdd
	for _, fixture := range []struct{ name, servers, suffix string }{
		{"omitted", "", ""},
		{"empty", "            servers: [] # retain\n", "  # retain"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			if err := os.WriteFile(root, []byte(strings.Replace(initial, explicit, fixture.servers, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			actual := apply(t, base, "archive")
			if !strings.Contains(actual, "servers:"+fixture.suffix+"\n") || !strings.Contains(actual, "- type: local\n") ||
				!strings.Contains(actual, "/allowed/archive:\n") || !strings.Contains(actual, "hide: false\n") {
				t.Fatalf("approved mountpoint did not materialize the implicit local server:\n%s", actual)
			}
		})
	}
	t.Run("remote", func(t *testing.T) {
		const remote = "            servers:\n              - type: remote\n                url: https://agent.example.test\n                token: ${MOUNTPOINT_PRIVATE_PATH}\n"
		configured := strings.Replace(initial, explicit, remote, 1)
		if err := os.WriteFile(root, []byte(configured), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := buildConfigEditCandidate(read(), []configEditOperation{{base, "archive"}}); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("local profile was accepted for the remote agent: %v", err)
		}
		actual := apply(t, base, "remote-only")
		const remoteSettings = "                mountpoints:\n                  /allowed/remote:\n                    name: \"remote only\"\n                    hide: false\n"
		if strings.Replace(actual, remoteSettings, "", 1) != configured {
			t.Fatal("remote profile changed the agent URL, token or other unrelated settings")
		}
	})
}
