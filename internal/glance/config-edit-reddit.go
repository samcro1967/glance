package glance

import "gopkg.in/yaml.v3"

// Adding a proxy mapping would override the entire type default. Only offer a
// timeout when an explicit block already owns its destination and TLS policy.
func configEditRedditProxyMapping(document *configEditDocument, baseline *compiledConfigEdit, tree *yaml.Node, path []configEditStep, raw, expanded *yaml.Node) bool {
	if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) || raw.Style != 0 || expanded.Style != 0 ||
		len(raw.Content) > 6 || len(raw.Content) != len(expanded.Content) {
		return false
	}
	parent := path[:len(path)-1]
	key, _ := configEditMappingValue(configEditOwner(document.root, parent), "proxy")
	other, _ := configEditMappingValue(configEditOwner(tree, parent), "proxy")
	if key == nil || other == nil {
		return false
	}
	outer, err := document.token(key)
	if err != nil {
		return false
	}
	sameSource := func(a, b *yaml.Node) bool {
		if !sameInspectorYAMLNode(a, b) {
			return false
		}
		token, err := document.tokenInOccurrence(a, false)
		if err != nil || token.occurrence != outer.occurrence {
			return false
		}
		from, fromOK := document.parsed.sourceLocation(a.Line)
		to, toOK := baseline.expanded.sourceLocation(b.Line)
		return fromOK && toOK && from == to
	}
	if !sameSource(key, other) {
		return false
	}
	hasOrigin := false
	for i := 0; i < len(raw.Content); i += 2 {
		field, value := raw.Content[i], raw.Content[i+1]
		if value.Kind != yaml.ScalarNode || !sameSource(field, expanded.Content[i]) || !sameSource(value, expanded.Content[i+1]) {
			return false
		}
		switch field.Value {
		case "url":
			hasOrigin = value.ShortTag() == "!!str" && value.Value != ""
		case "timeout", "allow-insecure":
		default:
			return false
		}
	}
	return hasOrigin
}
