package glance

import (
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Navigation URLs are allowed only on fields explicitly identified as browser
// links. They do not authorize editing server request destinations. Keep URLs
// with credential-bearing components, substitutions and ambiguous encodings
// out of both capability values and mutations. An empty optional link is a
// legitimate override; required creation fields reject it in the shared codec.
func configEditorSafeNavigationURL(text string) bool {
	if text == "" {
		return true
	}
	if len(text) > 160 || strings.Contains(text, "${") ||
		strings.ContainsAny(text, "\\<>?#") || strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 {
		return false
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Opaque != "" || parsed.User != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Hostname() == "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return false
	}
	// The same strict host/port grammar used at the editor origin boundary
	// also excludes misleading host spellings, zone IDs and invalid ports.
	if _, ok := configEditorHTTPSOrigin("https://" + parsed.Host); !ok {
		return false
	}
	if strings.Contains(parsed.Path, "${") || strings.ContainsAny(parsed.Path, "\\<>?#") ||
		strings.IndexFunc(parsed.Path, unicode.IsControl) >= 0 {
		return false
	}
	return safeExternalURL(text) == text
}

// Shortcuts are client-side destinations. Allow Glance-relative paths in
// addition to the ordinary browser URL policy. Check decoded paths too, so
// encoded delimiters cannot disguise a protocol-relative URL or substitution.
func configEditorSafeSearchShortcutURL(text string) bool {
	if !strings.HasPrefix(text, "/") {
		return configEditorSafeNavigationURL(text)
	}
	// A relative destination must not begin with an authority delimiter.
	if len(text) > 1 && (text[1] == '/' || text[1] == '\\') {
		return false
	}
	if !safeSearchDestination(text) || !configEditorSafeNavigationURL("https://shortcut.invalid"+text) {
		return false
	}
	decoded, err := url.PathUnescape(text)
	return err == nil && !strings.HasPrefix(decoded, "//")
}

// Markets substitute the symbol into browser links. Keep the origin fixed
// and permit substitution only in the path. Legacy forms with query strings
// or other placeholder locations remain readable only from their YAML source.
func configEditorSafeMarketLinkTemplate(text string) bool {
	if text == "" {
		return true
	}
	const placeholder = "{SYMBOL}"
	prefix, suffix, found := strings.Cut(text, placeholder)
	if !found {
		return configEditorSafeNavigationURL(text)
	}
	_, hostAndPath, absolute := strings.Cut(prefix, "://")
	return absolute && strings.Contains(hostAndPath, "/") && len(text) <= 160 &&
		!strings.ContainsAny(prefix+suffix, "{}") && configEditorSafeNavigationURL(prefix+"GLANCE"+suffix)
}

var configEditorTemplateQueryKey = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Browser links substitute values after the authority. A path can combine
// literal text and provider placeholders. Every query value must be a single
// known placeholder so an existing literal credential never becomes an
// editable value. Runtime-only search markers also stay outside the editor.
func configEditorSafeBrowserTemplate(text string, placeholders ...string) bool {
	if text == "" {
		return true
	}
	if len(text) > 160 || strings.Contains(text, "${") || strings.Contains(text, "!QUERY!") {
		return false
	}
	scheme, rest, ok := strings.Cut(text, "://")
	if !ok {
		return false
	}
	delimiter := strings.IndexAny(rest, "/?")
	if delimiter < 0 {
		return configEditorSafeNavigationURL(text) && !strings.ContainsAny(text, "{}")
	}
	authority := scheme + "://" + rest[:delimiter]
	if strings.ContainsAny(authority, "{}") || !configEditorSafeNavigationURL(authority) {
		return false
	}
	pathTemplate, query, queryPresent := strings.Cut(rest[delimiter:], "?")
	probePath := pathTemplate
	for _, placeholder := range placeholders {
		probePath = strings.ReplaceAll(probePath, placeholder, "glance")
	}
	if strings.ContainsAny(probePath, "{}") || !configEditorSafeNavigationURL(authority+probePath) {
		return false
	}
	if !queryPresent {
		return true
	}
	for _, parameter := range strings.Split(query, "&") {
		key, value, ok := strings.Cut(parameter, "=")
		if !ok || !configEditorTemplateQueryKey.MatchString(key) || !slices.Contains(placeholders, value) {
			return false
		}
	}
	return true
}

var configEditorIconName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*(?:\.(?:svg|png|webp))?$`)
var configEditorIconAssetPart = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)
var configEditorEmojiCodepoint = regexp.MustCompile(`^[0-9a-f]{1,6}$`)

// The decoder accepts arbitrary strings and may resolve HTTP images through
// the server resource proxy. Only known library references, explicit local
// asset images and HTTPS browser images are exposed by this editor control.
// Retain the source spelling, including auto-invert and the file extension;
// the canonical decoder remains the owner of rendering semantics.
func configEditorSafeIcon(text string) bool {
	if text == "" {
		return true
	}
	if len(text) > 160 || strings.Contains(text, "${") {
		return false
	}
	value := strings.TrimPrefix(text, "auto-invert ")
	if strings.HasPrefix(value, "https://") {
		return configEditorSafeNavigationURL(value)
	}
	if asset, ok := strings.CutPrefix(value, "/assets/"); ok {
		for _, part := range strings.Split(asset, "/") {
			if !configEditorIconAssetPart.MatchString(part) {
				return false
			}
		}
		switch strings.ToLower(path.Ext(asset)) {
		case ".svg", ".png", ".webp", ".jpg", ".jpeg", ".gif", ".ico", ".avif":
			return true
		}
		return false
	}
	prefix, name, found := strings.Cut(value, ":")
	if !found {
		return false
	}
	switch prefix {
	case "si", "mdi", "di", "hla", "sh":
		return configEditorIconName.MatchString(name)
	case "twemoji":
		for _, part := range strings.Split(name, "-") {
			if !configEditorEmojiCodepoint.MatchString(part) {
				return false
			}
			n, err := strconv.ParseUint(part, 16, 32)
			if err != nil || n > unicode.MaxRune || n >= 0xd800 && n <= 0xdfff {
				return false
			}
		}
		return true
	}
	return false
}
