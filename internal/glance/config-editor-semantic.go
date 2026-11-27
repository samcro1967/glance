package glance

import (
	"net/url"
	"path"
	"regexp"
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
