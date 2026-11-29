package glance

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type configEditReset struct{}
type configEditEmptyMapping struct{}

type configEditProperty struct {
	token      configEditToken
	insertion  string
	lineEnding string
	owner      *yaml.Node
	node       *yaml.Node
	scalar     configEditorScalar
	field      string
	removal    configEditToken
	missing    []string
	resetOwner *yaml.Node
	resetField string
	// Existing-only named entries keep their identity when their last leaf
	// is reset, and accept an override again from their explicit empty map.
	namedMapTransition bool
	insertPrefix       string
}

func configEditorDefaultProven(raw, expanded *yaml.Node, widgetType, field string, effective any) bool {
	if _, participates := configEditorFields()(reflect.TypeFor[widgetDefaultValues]())[field]; !participates {
		return true
	}
	// Check the default inputs in source order before projecting an effective
	// value. The canonical compiler has already applied the actual defaults.
	_, raw = configEditMappingValue(raw, "widget-defaults")
	_, expanded = configEditMappingValue(expanded, "widget-defaults")
	if raw == nil || expanded == nil {
		return raw == expanded
	}
	paths := [][]string{{"types", widgetType, field}, {"global", field}}
	for _, path := range paths {
		a, b := raw, expanded
		for _, key := range path {
			if a == nil && b == nil {
				break
			}
			if !directConfigEditorMapping(a) || !directConfigEditorMapping(b) {
				return false
			}
			_, a = configEditMappingValue(a, key)
			_, b = configEditMappingValue(b, key)
		}
		if a != nil || b != nil {
			return configEditScalarNode(a, effective) && configEditScalarNode(b, effective)
		}
	}
	return true
}

func directConfigEditorMapping(node *yaml.Node) bool {
	if node == nil || node.Kind != yaml.MappingNode || node.Anchor != "" || node.Style&yaml.TaggedStyle != 0 {
		return false
	}
	if len(node.Content) == 0 {
		return true
	}
	key, _ := configEditMappingValue(node, node.Content[0].Value)
	return key == node.Content[0]
}

// Insert only after a scanner-proven complete scalar entry in the physical
// owner mapping. This works for ordinary block mappings, including the first
// mapping key after a sequence dash. It never guesses a collection end.
func (d *configEditDocument) mappingInsert(owner, expanded *yaml.Node) (configEditToken, string, string, bool) {
	if owner == nil || len(owner.Content) < 2 || owner.Content[0].Line != owner.Line {
		return configEditToken{}, "", "", false
	}
	return d.mappingInsertAfter(owner, expanded, owner.Content[0].Value)
}

func (d *configEditDocument) mappingInsertAfter(owner, expanded *yaml.Node, field string) (configEditToken, string, string, bool) {
	if owner == nil || expanded == nil || owner.Style != 0 || expanded.Style != 0 {
		return configEditToken{}, "", "", false
	}
	key, value := configEditMappingValue(owner, field)
	other, _ := configEditMappingValue(expanded, field)
	if key == nil || value == nil || other == nil || key.Line != value.Line || key.Line != other.Line {
		return configEditToken{}, "", "", false
	}
	keyToken, keyErr := d.token(key)
	valueToken, valueErr := d.token(value)
	if keyErr != nil || valueErr != nil || keyToken.occurrence != valueToken.occurrence {
		return configEditToken{}, "", "", false
	}
	line := d.parsed.editLines[key.Line-1]
	source := d.parsed.inspector.editFiles[keyToken.occurrence].contents
	newline := bytes.IndexByte(source[valueToken.end:], '\n')
	if newline < 0 {
		return configEditToken{}, "", "", false
	}
	end := valueToken.end + newline + 1
	tail := bytes.TrimSpace(source[valueToken.end:end])
	if len(tail) > 0 && tail[0] != '#' {
		return configEditToken{}, "", "", false
	}
	prefix := source[line.offset:keyToken.start]
	if !bytes.Equal(prefix, bytes.Repeat([]byte{' '}, len(prefix))) &&
		(key.Line != owner.Line || strings.TrimSpace(string(prefix)) != "-") {
		return configEditToken{}, "", "", false
	}
	ending := "\n"
	if end > 1 && source[end-2] == '\r' {
		ending = "\r\n"
	}
	return configEditToken{keyToken.occurrence, end, end}, strings.Repeat(" ", len(prefix)), ending, true
}

func (d *configEditDocument) mappingRemove(owner *yaml.Node, field string, token configEditToken) configEditToken {
	key, value := configEditMappingValue(owner, field)
	if owner.Style != 0 || len(owner.Content) <= 2 || key.Line != value.Line {
		return configEditToken{}
	}
	line := d.parsed.editLines[key.Line-1]
	start, err := d.token(key)
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	newline := bytes.IndexByte(source[token.end:], '\n')
	if err != nil || newline < 0 || start.occurrence != token.occurrence ||
		len(bytes.TrimSpace(source[line.offset:start.start])) != 0 ||
		len(bytes.TrimSpace(source[token.end:token.end+newline])) != 0 {
		// Keep standalone and trailing comments where the operator placed
		// them. Inline sequence keys also own the entry's dash.
		return configEditToken{}
	}
	return configEditToken{token.occurrence, line.offset, token.end + newline + 1}
}

// A missing ancestor is different from an existing empty/merged/aliased
// mapping. Walk the actual raw and expanded owners together, stopping at
// the first absent key. Never invent a sequence index or follow an alias.
func (d *configEditDocument) missingMapping(path []configEditStep, before *yaml.Node, field string, scalar configEditorScalar) (configEditProperty, bool) {
	raw, expanded := d.root, before
	for i, step := range path {
		if step.key == "" {
			if raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || expanded.Kind != yaml.SequenceNode ||
				raw.Anchor != "" || expanded.Anchor != "" || raw.Style != 0 || expanded.Style != 0 ||
				step.index < 0 || step.index >= len(raw.Content) || step.index >= len(expanded.Content) {
				return configEditProperty{}, false
			}
			raw, expanded = raw.Content[step.index], expanded.Content[step.index]
			continue
		}
		if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) || raw.Style != 0 || expanded.Style != 0 {
			return configEditProperty{}, false
		}
		_, a := configEditMappingValue(raw, step.key)
		_, b := configEditMappingValue(expanded, step.key)
		if a == nil && b == nil {
			keys := make([]string, 0, len(path)-i)
			for _, rest := range path[i+1:] {
				if rest.key == "" {
					return configEditProperty{}, false
				}
				keys = append(keys, rest.key)
			}
			keys = append(keys, field)
			token, indent, ending, ok := d.mappingInsert(raw, expanded)
			if !ok {
				token, indent, ending, ok = d.mappingInsertBefore(raw, expanded)
			}
			if !ok {
				return configEditProperty{}, false
			}
			// The inherited/initialized value may have come from an expression.
			// Do not reveal it when the actual owner has no source at all.
			scalar.value = nil
			return configEditProperty{token: token, insertion: indent, lineEnding: ending,
				owner: expanded, field: step.key, scalar: scalar, missing: keys}, true
		}
		if a == nil || b == nil {
			return configEditProperty{}, false
		}
		raw, expanded = a, b
	}
	return configEditProperty{}, false
}

// A root or nested block may begin with a collection rather than a scalar.
// A scanner-proven first key on a standalone line is another safe boundary.
// Do not separate a comment from the first key, or insert before a dash.
func (d *configEditDocument) mappingInsertBefore(owner, expanded *yaml.Node) (configEditToken, string, string, bool) {
	if !directConfigEditorMapping(owner) || !directConfigEditorMapping(expanded) || owner.Style != 0 || expanded.Style != 0 ||
		len(owner.Content) < 2 || len(expanded.Content) < 2 || owner.HeadComment != "" || owner.Content[0].HeadComment != "" ||
		!sameInspectorYAMLNode(owner.Content[0], expanded.Content[0]) {
		return configEditToken{}, "", "", false
	}
	key := owner.Content[0]
	token, err := d.token(key)
	if err != nil {
		return configEditToken{}, "", "", false
	}
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	start := d.parsed.editLines[key.Line-1].offset
	prefix := source[start:token.start]
	if !bytes.Equal(prefix, bytes.Repeat([]byte{' '}, len(prefix))) {
		return configEditToken{}, "", "", false
	}
	newline := bytes.IndexByte(source[token.end:], '\n')
	if newline < 0 {
		return configEditToken{}, "", "", false
	}
	ending := "\n"
	if newline > 0 && source[token.end+newline-1] == '\r' {
		ending = "\r\n"
	}
	return configEditToken{token.occurrence, start, start}, string(prefix), ending, true
}

// Resetting the only scalar in a chain of ordinary block mappings may
// remove that chain, but only if every byte belongs to the chain. Preserve
// comments, blank lines, explicit flow mappings and any sibling settings.
func (d *configEditDocument) mappingRemoveBranch(owner *yaml.Node, field string) (configEditToken, bool) {
	if !directConfigEditorMapping(owner) || owner.Style != 0 || len(owner.Content) < 4 {
		return configEditToken{}, false
	}
	key, value := configEditMappingValue(owner, field)
	if key == nil || value == nil || value.Kind != yaml.MappingNode {
		return configEditToken{}, false
	}
	first, err := d.token(key)
	if err != nil {
		return configEditToken{}, false
	}
	source := d.parsed.inspector.editFiles[first.occurrence].contents
	start := d.parsed.editLines[key.Line-1].offset
	cursor := start
	for {
		if key.HeadComment != "" || key.LineComment != "" || key.FootComment != "" || value.HeadComment != "" || value.LineComment != "" || value.FootComment != "" {
			return configEditToken{}, false
		}
		token, err := d.token(key)
		if err != nil || token.occurrence != first.occurrence || d.parsed.editLines[key.Line-1].offset != cursor ||
			len(bytes.TrimSpace(source[cursor:token.start])) != 0 {
			return configEditToken{}, false
		}
		newline := bytes.IndexByte(source[token.end:], '\n')
		if newline < 0 {
			return configEditToken{}, false
		}
		end := token.end + newline + 1
		if value.Kind == yaml.MappingNode {
			if !directConfigEditorMapping(value) || value.Style != 0 || len(value.Content) != 2 ||
				!bytes.Equal(bytes.TrimSpace(source[token.end:end]), []byte(":")) {
				return configEditToken{}, false
			}
			cursor = end
			key, value = value.Content[0], value.Content[1]
			continue
		}
		scalar, err := d.token(value)
		if err != nil || scalar.occurrence != token.occurrence || value.Line != key.Line || scalar.start <= token.end || scalar.end > end ||
			!bytes.Equal(bytes.TrimSpace(source[token.end:scalar.start]), []byte(":")) || len(bytes.TrimSpace(source[scalar.end:end])) != 0 {
			return configEditToken{}, false
		}
		return configEditToken{first.occurrence, start, end}, true
	}
}

func (d *configEditDocument) describeBranchReset(path []configEditStep, before *yaml.Node, property *configEditProperty, minimum int) {
	for i := len(path) - 1; i >= minimum; i-- {
		step := path[i]
		if step.key == "" {
			// A scalar reset must not remove an independently configured list item.
			return
		}
		raw, expanded := configEditOwner(d.root, path[:i]), configEditOwner(before, path[:i])
		if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) || raw.Style != 0 || expanded.Style != 0 {
			return
		}
		key, value := configEditMappingValue(raw, step.key)
		other, compiled := configEditMappingValue(expanded, step.key)
		if key == nil || value == nil || other == nil || compiled == nil || !sameInspectorYAMLNode(value, compiled) ||
			!directConfigEditorMapping(value) || value.Style != 0 || len(value.Content) != 2 {
			return
		}
		if len(raw.Content) == 2 {
			continue
		}
		token, ok := d.mappingRemoveBranch(raw, step.key)
		if ok && token.occurrence == property.token.occurrence {
			property.removal, property.resetOwner, property.resetField = token, expanded, step.key
			property.scalar.help = strings.TrimSpace(property.scalar.help + " Reset removes the empty parent mapping when its complete source can be verified.")
		}
		return
	}
}

// A small typed tree combines several staged sibling overrides into one
// missing mapping. Only fields already resolved by server-owned selectors
// enter this tree; encoded leaf values use the existing scalar codec.
type configEditInsertedMapping map[string]any

type configEditInsertedScalar struct {
	typed configEditTypedValue
	text  string
}

func (m configEditInsertedMapping) insert(path []string, value configEditInsertedScalar) bool {
	if len(path) == 0 {
		return false
	}
	key := path[0]
	prior, exists := m[key]
	if len(path) == 1 {
		if exists {
			return false
		}
		m[key] = value
		return true
	}
	child, ok := prior.(configEditInsertedMapping)
	if !exists {
		child, ok = make(configEditInsertedMapping), true
		m[key] = child
	}
	return ok && child.insert(path[1:], value)
}

// A registry key can be a YAML number (for example 2048). Emit a string
// key, not a numeric key, and use the same rule in the syntax proof.
func configEditMappingKeyText(key string) string {
	var node yaml.Node
	if yaml.Unmarshal([]byte(key), &node) == nil && len(node.Content) == 1 &&
		node.Content[0].Kind == yaml.ScalarNode && node.Content[0].ShortTag() == "!!str" && node.Content[0].Value == key {
		return key
	}
	return strconv.Quote(key)
}

func configEditInsertedKey(node *yaml.Node) bool {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" || node.Anchor != "" {
		return false
	}
	if configEditMappingKeyText(node.Value) == node.Value {
		return node.Style == 0
	}
	return node.Style == yaml.DoubleQuotedStyle
}

func (m configEditInsertedMapping) text(indent, ending string) string {
	var result strings.Builder
	for _, key := range slices.Sorted(maps.Keys(m)) {
		switch value := m[key].(type) {
		case configEditInsertedScalar:
			result.WriteString(indent + configEditMappingKeyText(key) + ": " + value.text + ending)
		case configEditInsertedMapping:
			result.WriteString(indent + configEditMappingKeyText(key) + ":" + ending)
			result.WriteString(value.text(indent+"  ", ending))
		}
	}
	return result.String()
}

func matchesConfigEditInsertedValue(node *yaml.Node, expected any) bool {
	switch value := expected.(type) {
	case configEditEmptyMapping:
		return directConfigEditorMapping(node) && node.Style == yaml.FlowStyle && len(node.Content) == 0
	case configEditInsertedScalar:
		return configEditScalarNode(node, value.typed)
	case configEditInsertedMapping:
		if !directConfigEditorMapping(node) || node.Style != 0 || len(node.Content) != 2*len(value) {
			return false
		}
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			child, known := value[key.Value]
			if !known || !configEditInsertedKey(key) || !matchesConfigEditInsertedValue(node.Content[i+1], child) {
				return false
			}
		}
		return true
	default:
		return configEditScalarNode(node, expected)
	}
}

type configEditMappingChanges map[*yaml.Node]map[string]any

func (changes configEditMappingChanges) add(owner *yaml.Node, key string, value any) bool {
	fields := changes[owner]
	if fields == nil {
		fields = make(map[string]any)
		changes[owner] = fields
	}
	if _, exists := fields[key]; exists {
		return false
	}
	fields[key] = value
	return true
}

func sameConfigEditMapping(before, after *yaml.Node, edited map[*yaml.Node]any, mappings configEditMappingChanges, changes map[string]any) bool {
	left := make([]*yaml.Node, 0, len(before.Content))
	right := make([]*yaml.Node, 0, len(after.Content))
	added := 0
	for i := 0; i < len(before.Content); i += 2 {
		key := before.Content[i]
		value, touched := changes[key.Value]
		if _, reset := value.(configEditReset); touched && reset {
			continue
		}
		left = append(left, before.Content[i:i+2]...)
	}
	for i := 0; i < len(after.Content); i += 2 {
		key := after.Content[i]
		value, touched := changes[key.Value]
		if !touched {
			right = append(right, after.Content[i:i+2]...)
			continue
		}
		if !matchesConfigEditInsertedValue(after.Content[i+1], value) || !configEditInsertedKey(key) {
			return false
		}
		added++
	}
	if len(left) != len(right) || added+len(before.Content)/2-len(left)/2 != len(changes) {
		return false
	}
	for i := range left {
		if !sameConfigEditSyntax(left[i], right[i], edited, mappings) {
			return false
		}
	}
	return true
}
