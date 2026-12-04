package glance

import (
	"strings"

	"gopkg.in/yaml.v3"
)

func configEditScalarContextProven(document *configEditDocument, baseline *compiledConfigEdit, raw, expanded *yaml.Node, semantic string) bool {
	switch semantic {
	case "monitor-site-link":
		// The Monitor fetcher prefers check-url whenever it is nonempty. The
		// browser link is independent only with a proven literal check target.
		_, check := configEditMappingValue(raw, "check-url")
		_, effective := configEditMappingValue(expanded, "check-url")
		if check == nil || strings.TrimSpace(check.Value) == "" || strings.Contains(check.Value, "${") ||
			!configEditScalarNode(check, check.Value) || !configEditScalarNode(effective, check.Value) {
			return false
		}
		from, fromOK := document.parsed.sourceLocation(check.Line)
		to, toOK := baseline.expanded.sourceLocation(effective.Line)
		return fromOK && toOK && from == to
	case "extension-presentation-fallback":
		if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) {
			return false
		}
		_, allowHTML := configEditMappingValue(raw, "allow-potentially-dangerous-html")
		_, effective := configEditMappingValue(expanded, "allow-potentially-dangerous-html")
		return allowHTML == nil && effective == nil || configEditScalarNode(allowHTML, false) && configEditScalarNode(effective, false)
	case "hide-default-mountpoints":
		// An ordinary writer may turn off auto-discovery and bulk disclosure.
		// Setting false or resetting true would undo the operator's policy.
		_, hidden := configEditMappingValue(raw, "hide-mountpoints-by-default")
		_, effective := configEditMappingValue(expanded, "hide-mountpoints-by-default")
		return hidden == nil && effective == nil || configEditScalarNode(hidden, false) && configEditScalarNode(effective, false)
	}
	return true
}
