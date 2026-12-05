package glance

import "testing"

func TestConfigEditorSemanticValuePolicy(t *testing.T) {
	for _, tc := range []struct {
		name            string
		validate        func(string) bool
		allowed, denied []string
	}{
		{"navigation", configEditorSafeNavigationURL,
			[]string{"", "https://example.org/guide", "http://internal.example:8080/status", "https://[2001:db8::1]/index", "https://example.org/a%20b"},
			[]string{"javascript:alert(1)", "//example.org/path", "/local", "https://user:pass@example.org/", "https://example.org/?token=fixture", "https://example.org/#secret", "https://example.org/?", "https://example.org/#", "https://example.org/${LINK}", "https://example.org/%24%7BLINK%7D", "https://example.org/%0a", "https://example.org/%5cfoo", "https://example.org:65536/", "https://example.org:/", "https://example.org/a b", "https://example.org/\\evil"}},
		{"search shortcut", configEditorSafeSearchShortcutURL,
			[]string{"/", "/operations/servers", "/operations/a%20b", "http://internal.example:8080/status", "https://example.org/guide"},
			[]string{"//example.org/path", "///example.org/path", "/%2Fexample.org/path", "/%2fexample.org/path", "/%5Cexample.org/path", "/%5cpath", "/\\example.org/path", "/%0apath", "/guide?key=fixture", "/guide#fixture", "/%24%7blink%7d", "https://user:pass@example.org/"}},
		{"market link template", configEditorSafeMarketLinkTemplate,
			[]string{"", "https://example.org/chart/{SYMBOL}", "https://example.org/guide"},
			[]string{"https://{SYMBOL}.example.org/chart", "https://example.org/{SYMBOL}/{SYMBOL}", "https://example.org/?symbol={SYMBOL}", "https://example.org/#{SYMBOL}", "https://user:pass@example.org/{SYMBOL}", "//example.org/{SYMBOL}", "https://example.org/${TOKEN}/{SYMBOL}"}},
		{"icon", configEditorSafeIcon,
			[]string{"", "mdi:home", "auto-invert sh:glance-dark", "di:plex.png", "twemoji:1f1fa-1f1f8", "/assets/icons/house.svg", "auto-invert /assets/icons/house.png", "https://example.org/icon.png"},
			[]string{"unknown:icon", "mdi:../icon", "di:foo.bad", "mdi:foo?token=fixture", "twemoji:110000", "twemoji:d800", "twemoji:1f383-", "auto-invert ", "auto-invert auto-invert mdi:home", "http://example.org/icon.png", "https://example.org/icon.png?token=fixture", "/assets/../config.yml", "/assets/a/%2e%2e/secret.png", "/assets/a//icon.svg", "/assets/script.js", "${ICON}", "data:image/png;base64,fixture"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, value := range tc.allowed {
				if !tc.validate(value) {
					t.Errorf("rejected supported fixture %q", value)
				}
			}
			for _, value := range tc.denied {
				if tc.validate(value) {
					t.Errorf("accepted protected fixture %q", value)
				}
			}
		})
	}
}
