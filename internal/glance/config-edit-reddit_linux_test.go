package glance

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConfigEditRedditProxyTimeout(t *testing.T) {
	const root = `widget-defaults:
  types:
    reddit:
      proxy:
        url: https://default.example.test
        timeout: 15s
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          $include: widgets.yml
`
	const entry = "- type: reddit\r\n  subreddit: glance\r\n"
	const origin = "https://proxy-user:proxy-secret@proxy.example.test"
	const mapping = "  proxy:\r\n    url: " + origin + " # keep credentials here\r\n    allow-insecure: false\r\n"
	const timeout = "    timeout: 10s\r\n"
	t.Setenv("GLANCE_CONFIG_EDIT_PROXY_URL", origin)
	for _, tc := range []struct {
		name, contents, want string
		value                any
		budget               time.Duration
	}{
		{"replace", mapping + timeout, mapping + "    timeout: \"20s\"\r\n", "20s", 20 * time.Second},
		{"insert", mapping, strings.Replace(mapping, "    allow-insecure", "    timeout: \"20s\"\r\n    allow-insecure", 1), "20s", 20 * time.Second},
		{"reset", mapping + timeout, mapping, configEditReset{}, 0},
		{"commented reset", mapping + "    timeout: 10s # preserve\r\n", "", configEditReset{}, 0},
		{"shorthand", "  proxy: " + origin + "\r\n", "", "20s", 0},
		{"flow", "  proxy: {url: " + origin + ", timeout: 10s}\r\n", "", "20s", 0},
		{"inherited", "", "", "20s", 0},
		{"interpolated", "  proxy:\r\n    url: ${GLANCE_CONFIG_EDIT_PROXY_URL}\r\n" + timeout, "", "20s", 0},
		{"anchored", "  proxy: &proxy\r\n    url: " + origin + "\r\n" + timeout, "", "20s", 0},
		{"missing origin", "  proxy:\r\n" + timeout, "", "20s", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			path := writeEditSourceFixture(t, dir, "glance.yml", root)
			writeEditSourceFixture(t, dir, "widgets.yml", entry+tc.contents)
			document, err := readConfigEditDocument(path)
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
				return selector.propertyName() == "proxy.timeout"
			})
			if index < 0 || slices.ContainsFunc(selectors, func(selector configEditSelector) bool {
				return strings.Contains(selector.propertyName(), "proxy.") && selector.propertyName() != "proxy.timeout"
			}) {
				t.Fatal("the timeout must be the sole selectable proxy property")
			}
			selector := selectors[index]
			property, descriptionErr := describeConfigEdit(document, baseline, tree, selector)
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, tc.value}})
			if tc.want == "" {
				if tc.name == "commented reset" {
					if descriptionErr != nil || property.removal.occurrence != 0 || !errors.Is(err, errConfigEditOperations) {
						t.Fatal("reset must preserve an operator comment")
					}
				} else if !errors.Is(descriptionErr, errConfigEditSource) || !errors.Is(err, errConfigEditSource) {
					t.Fatalf("unproved mapping must fail source checks, description=%v edit=%v", descriptionErr, err)
				}
				return
			}
			if descriptionErr != nil || err != nil {
				t.Fatalf("description=%v edit=%v", descriptionErr, err)
			}
			if property.scalar.kind != "duration" || strings.Contains(property.scalar.value.(string), "proxy") ||
				!strings.HasSuffix(candidate.target.path, "widgets.yml") || string(candidate.post) != entry+tc.want {
				t.Fatal("timeout edit modified unrelated source or exposed the destination")
			}
			item := candidate.compiled.config.Pages[0].Columns[0].Widgets[0].(*redditWidget)
			if item.Proxy.URL != origin || item.Proxy.AllowInsecure || time.Duration(item.Proxy.Timeout) != tc.budget {
				t.Fatal("edit changed destination, policy or effective timeout")
			}
		})
	}
	if slices.ContainsFunc(configEditCreationFields(reflect.ValueOf(&redditWidget{})), func(field configEditorCreationField) bool {
		return field.Name == "proxy"
	}) {
		t.Fatal("ordinary creation must retain inherited proxy options")
	}
}
