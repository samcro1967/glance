package glance

import (
	"errors"
	"strings"
	"testing"
)

func readContextEditFixture(t *testing.T, contents string) *configEditDocument {
	t.Helper()
	dir := t.TempDir()
	requireEditRoot(t, dir)
	document, err := readConfigEditDocument(writeEditSourceFixture(t, dir, "glance.yml", contents))
	if err != nil {
		t.Fatal(err)
	}
	return document
}

func TestConfigEditMonitorBrowserLinkContext(t *testing.T) {
	const standard = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: monitor\n            sites:\n              - url: 'https://dashboard.example.test/original' # preserve\n"
	const compact = "footer-micro-widgets:\n  left:\n    - type: monitor\n      position: 1\n      sites:\n        - url: 'https://dashboard.example.test/original' # preserve\npages:\n  - name: Home\n    columns:\n      - size: full\n"
	const link = "https://dashboard.example.test/replacement"
	t.Setenv("MONITOR_CHECK_TEST_URL", "https://health.example.test/check")
	for _, fixture := range []struct {
		name, initial, indent string
		selector              configEditSelector
	}{
		{"standard", standard, "                ", configEditSelector{region: "widgets", widgets: []int{0}}},
		{"compact", compact, "          ", configEditSelector{scope: configEditorFooterScope, region: "left", widgets: []int{0}}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			selector := fixture.selector
			selector.parts, selector.property = []configEditStep{{key: "sites"}, {index: 0}}, "url"
			withCheck := func(check string) string {
				return strings.Replace(fixture.initial, " # preserve\n", " # preserve\n"+fixture.indent+"check-url: "+check+"\n", 1)
			}
			for _, source := range []string{fixture.initial, withCheck(`""`), withCheck("${MONITOR_CHECK_TEST_URL}")} {
				document := readContextEditFixture(t, source)
				_, err := buildConfigEditCandidate(document, []configEditOperation{{selector, link}})
				if !errors.Is(err, errConfigEditOperations) && !errors.Is(err, errConfigEditSource) {
					t.Fatalf("link edit accepted without a literal independent check address: %v", err)
				}
			}
			initial := withCheck("https://health.example.test/check?token=existing")
			document := readContextEditFixture(t, initial)
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, link}})
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Replace(initial, "https://dashboard.example.test/original", link, 1)
			if string(candidate.post) != want {
				t.Fatal("browser link edit altered the server check or unrelated YAML")
			}
			if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "javascript:alert(1)"}}); !errors.Is(err, errConfigEditOperations) {
				t.Fatalf("invalid browser destination was accepted: %v", err)
			}
		})
	}
}

func TestConfigEditExtensionPresentationFallbackContext(t *testing.T) {
	const initial = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: extension\n            url: https://provider.example.test/data\n"
	const html = "            allow-potentially-dangerous-html: "
	const fallback = "            fallback-content-type: "
	selector := configEditSelector{region: "widgets", widgets: []int{0}, property: "fallback-content-type"}
	t.Setenv("EXTENSION_TEST_RAW_HTML", "false")
	for _, unsafe := range []string{html + "true\n", html + "${EXTENSION_TEST_RAW_HTML}\n", fallback + "html\n"} {
		document := readContextEditFixture(t, initial+unsafe)
		_, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "presentation-v1"}})
		if !errors.Is(err, errConfigEditOperations) && !errors.Is(err, errConfigEditSource) {
			t.Fatalf("extension fallback changed a protected rendering configuration: %v", err)
		}
	}
	for _, configured := range []string{"", html + "false\n", fallback + `""` + "\n"} {
		document := readContextEditFixture(t, initial+configured)
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "presentation-v1"}})
		if err != nil {
			t.Fatal(err)
		}
		_, item, _ := selector.widgetLocation(candidate.compiled.config)
		if widget, ok := item.(*extensionWidget); !ok || widget.FallbackContentType != "presentation-v1" || widget.AllowHtml {
			t.Fatal("presentation fallback did not activate with raw HTML disabled")
		}
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "html"}}); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("HTML fallback was accepted: %v", err)
		}
		document = readContextEditFixture(t, string(candidate.post))
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, configEditReset{}}}); err != nil {
			t.Fatalf("presentation fallback could not be reset: %v", err)
		}
	}
}

func TestConfigEditHideMountpointsContext(t *testing.T) {
	const initial = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: server-stats\n            servers:\n              - type: local\n                hide-mountpoints-by-default: false # preserve\n"
	selector := configEditSelector{region: "widgets", widgets: []int{0}, parts: []configEditStep{{key: "servers"}, {index: 0}}, property: "hide-mountpoints-by-default"}
	document := readContextEditFixture(t, initial)
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, true}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(initial, "false # preserve", "true # preserve", 1)
	if string(candidate.post) != want {
		t.Fatal("hide operation changed bytes outside the visibility policy")
	}
	document = readContextEditFixture(t, want)
	for _, value := range []any{false, configEditReset{}} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}}); !errors.Is(err, errConfigEditSource) {
			t.Fatalf("editor allowed automatic mountpoint discovery to be enabled: %v", err)
		}
	}
}
