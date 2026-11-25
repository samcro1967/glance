package glance

import (
	"bytes"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

type configEditReset struct{}

type configEditProperty struct {
	token      configEditToken
	insertion  string
	lineEnding string
	owner      *yaml.Node
	node       *yaml.Node
	scalar     configEditorScalar
	field      string
	removal    configEditToken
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
	if owner == nil || expanded == nil || owner.Style != 0 || expanded.Style != 0 || len(owner.Content) < 2 {
		return configEditToken{}, "", "", false
	}
	key, value := owner.Content[0], owner.Content[1]
	raw, _ := configEditMappingValue(owner, key.Value)
	other, _ := configEditMappingValue(expanded, key.Value)
	if raw != key || other == nil || key.Line != owner.Line || key.Line != value.Line || key.Line != other.Line {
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
		strings.TrimSpace(string(prefix)) != "-" {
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
		if !configEditScalarNode(after.Content[i+1], value) || key.ShortTag() != "!!str" || key.Style != 0 {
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
