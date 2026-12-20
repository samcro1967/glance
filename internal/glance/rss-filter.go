package glance

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mmcdole/gofeed"
)

// RSS filters are literal, case-insensitive words or contiguous phrases.
// Exclusions take precedence over inclusion at both configuration levels.
func validateRSSFilterRules(include, exclude []string) error {
	for _, group := range []struct {
		name  string
		rules []string
	}{{"include", include}, {"exclude", exclude}} {
		if len(group.rules) > 100 {
			return fmt.Errorf("%s has more than 100 rules", group.name)
		}
		for i, rule := range group.rules {
			if rule == "" || strings.TrimSpace(rule) != rule || len(rule) > 160 || !utf8.ValidString(rule) {
				return fmt.Errorf("%s rule %d must be nonempty, trimmed UTF-8 text of at most 160 bytes", group.name, i+1)
			}
			for _, ch := range rule {
				if unicode.IsControl(ch) {
					return fmt.Errorf("%s rule %d contains a control character", group.name, i+1)
				}
			}
		}
	}
	return nil
}

func rssItemMatchesFilters(item *gofeed.Item, include, exclude []string) bool {
	if len(include) == 0 && len(exclude) == 0 {
		return true
	}
	fields := []string{sanitizeFeedDescription(item.Title), sanitizeFeedDescription(item.Description), sanitizeFeedDescription(item.Content)}
	fields = append(fields, item.Categories...)
	matches := func(rule string) bool {
		for _, field := range fields {
			if rssLiteralPhraseMatch(field, rule) {
				return true
			}
		}
		return false
	}
	for _, rule := range exclude {
		if matches(rule) {
			return false
		}
	}
	if len(include) == 0 {
		return true
	}
	for _, rule := range include {
		if matches(rule) {
			return true
		}
	}
	return false
}

// A boundary is required only when the corresponding edge of the rule is a
// letter or digit. This keeps C++, C#, and .NET literal while preventing
// short words such as go from matching google.
func rssLiteralPhraseMatch(field, rule string) bool {
	haystack, needle := []rune(strings.ToLower(field)), []rune(strings.ToLower(rule))
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	isWord := func(ch rune) bool { return unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == '_' }
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if isWord(needle[0]) && i > 0 && isWord(haystack[i-1]) {
			continue
		}
		if isWord(needle[len(needle)-1]) && i+len(needle) < len(haystack) && isWord(haystack[i+len(needle)]) {
			continue
		}
		ok := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}
