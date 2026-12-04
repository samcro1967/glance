package glance

import (
	"bytes"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
)

// Require a literal of the destination type before moving or removing an
// item. Coercions and substituted values do not establish source ownership.
func configEditLiteralScalarItem(node *yaml.Node, item reflect.Type) bool {
	field, ok := configEditScalarItemField(item)
	if !ok || node == nil || node.Kind != yaml.ScalarNode || node.Anchor != "" || node.Style&yaml.TaggedStyle != 0 {
		return false
	}
	wantTag := map[string]string{"text": "!!str", "boolean": "!!bool", "integer": "!!int", "decimal": "!!float"}[field.Kind]
	return node.ShortTag() == wantTag && (field.Kind != "text" || configEditorSafeText(node.Value)) && node.Decode(reflect.New(item).Interface()) == nil
}

// A flow list is supported only when all its scalar tokens and delimiters
// are on one physical source line and reparsing that exact slice agrees
// with the expanded tree. Do not rewrite the surrounding mapping or comment.
func (d *configEditDocument) scalarFlowListBounds(key, raw, expanded *yaml.Node, item reflect.Type) (configEditToken, []configEditToken, bool) {
	if key == nil || raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || raw.Style != yaml.FlowStyle || raw.Anchor != "" || !sameInspectorYAMLNode(raw, expanded) || (raw.Line < key.Line || raw.Line > key.Line+1) || raw.Line < 1 || raw.Line > len(d.lines) {
		return configEditToken{}, nil, false
	}
	keyToken, err := d.token(key)
	if err != nil {
		return configEditToken{}, nil, false
	}
	index := raw.Line - 1
	line, edit := d.lines[index], d.parsed.editLines[index]
	column := configEditColumnOffset(line, raw.Column, index == 0 && bytes.HasPrefix(line, []byte{0xef, 0xbb, 0xbf}))
	if column < edit.indent || column >= len(line) || line[column] != '[' || int(d.parsed.inspectorOccurrences[index]) != keyToken.occurrence {
		return configEditToken{}, nil, false
	}
	source := d.parsed.inspector.editFiles[keyToken.occurrence].contents
	start := edit.offset + column - edit.indent
	if start <= keyToken.end || start >= len(source) || !bytes.Equal(bytes.TrimSpace(source[keyToken.end:start]), []byte(":")) {
		return configEditToken{}, nil, false
	}
	cursor := start + 1
	items := make([]configEditToken, 0, len(raw.Content))
	for i, node := range raw.Content {
		if !configEditLiteralScalarItem(node, item) || node.Line != raw.Line || node.HeadComment != "" || node.FootComment != "" || node.LineComment != "" {
			return configEditToken{}, nil, false
		}
		token, err := d.token(node)
		if err != nil || token.occurrence != keyToken.occurrence || token.start < cursor {
			return configEditToken{}, nil, false
		}
		separator := bytes.TrimSpace(source[cursor:token.start])
		if i == 0 && len(separator) != 0 || i > 0 && !bytes.Equal(separator, []byte(",")) {
			return configEditToken{}, nil, false
		}
		items = append(items, token)
		cursor = token.end
	}
	for cursor < len(source) && (source[cursor] == ' ' || source[cursor] == '\t') {
		cursor++
	}
	if cursor >= len(source) || source[cursor] != ']' {
		return configEditToken{}, nil, false
	}
	end := cursor + 1
	if end-start > len(line)-column || !bytes.Equal(source[start:end], line[column:column+end-start]) {
		return configEditToken{}, nil, false
	}
	var parsed yaml.Node
	if yaml.Unmarshal(source[start:end], &parsed) != nil || len(parsed.Content) != 1 || !sameInspectorYAMLNode(parsed.Content[0], raw) {
		return configEditToken{}, nil, false
	}
	return configEditToken{keyToken.occurrence, start, end}, items, true
}

// Append and remove a literal item without converting an inline list into
// a block. In particular, appending to [] and removing that item restores
// the original delimiters, spacing, and comments exactly.
func (d *configEditDocument) planConfigEditScalarFlowList(before *yaml.Node, path []configEditStep, item reflect.Type, length, remove int, encoded string, stage bool) (configEditSequencePlan, error) {
	parent, name := path[:len(path)-1], path[len(path)-1].key
	rawOwner, expandedOwner := configEditOwner(d.root, parent), configEditOwner(before, parent)
	if !directConfigEditorMapping(rawOwner) || !directConfigEditorMapping(expandedOwner) || rawOwner.Style != 0 || expandedOwner.Style != 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	key, raw := configEditMappingValue(rawOwner, name)
	_, expanded := configEditMappingValue(expandedOwner, name)
	span, tokens, ok := d.scalarFlowListBounds(key, raw, expanded, item)
	if !ok || len(tokens) != length || remove >= length {
		return configEditSequencePlan{}, errConfigEditSource
	}
	plan := configEditSequencePlan{sequence: expanded, token: span, items: slices.Clone(expanded.Content)}
	if remove >= 0 {
		token := tokens[remove]
		if remove > 0 {
			token.start = tokens[remove-1].end
		} else if len(tokens) > 1 {
			token.end = tokens[1].start
		}
		plan.token = token
		plan.items = slices.Delete(plan.items, remove, remove+1)
		return plan, nil
	}
	offset, prefix := span.start+1, ""
	if length > 0 {
		offset, prefix = tokens[length-1].end, ", "
	}
	plan.token.start, plan.token.end = offset, offset
	if stage {
		var parsed yaml.Node
		if yaml.Unmarshal([]byte(encoded), &parsed) != nil || len(parsed.Content) != 1 || !configEditLiteralScalarItem(parsed.Content[0], item) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		plan.post = []byte(prefix + encoded)
		plan.items = append(plan.items, parsed.Content[0])
	}
	return plan, nil
}

// Swap only the two scalar tokens, preserving every delimiter and all
// spacing in a verified inline list. The same proof is used for membership
// lists and ordinary scalar widget collections.
func (d *configEditDocument) planConfigEditScalarFlowReorder(before *yaml.Node, path []configEditStep, item reflect.Type, length, index, neighbor int) (configEditSequencePlan, error) {
	if len(path) == 0 || index < 0 || neighbor < 0 || index >= length || neighbor >= length || index == neighbor {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	parent, name := path[:len(path)-1], path[len(path)-1].key
	rawOwner, expandedOwner := configEditOwner(d.root, parent), configEditOwner(before, parent)
	if !directConfigEditorMapping(rawOwner) || !directConfigEditorMapping(expandedOwner) || rawOwner.Style != 0 || expandedOwner.Style != 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	key, raw := configEditMappingValue(rawOwner, name)
	_, expanded := configEditMappingValue(expandedOwner, name)
	_, tokens, ok := d.scalarFlowListBounds(key, raw, expanded, item)
	if !ok || len(tokens) != length {
		return configEditSequencePlan{}, errConfigEditSource
	}
	first, second := tokens[min(index, neighbor)], tokens[max(index, neighbor)]
	source := d.parsed.inspector.editFiles[first.occurrence].contents
	plan := configEditSequencePlan{token: configEditToken{first.occurrence, first.start, second.end},
		sequence: expanded, items: slices.Clone(expanded.Content)}
	plan.post = append(bytes.Clone(source[second.start:second.end]), source[first.end:second.start]...)
	plan.post = append(plan.post, source[first.start:first.end]...)
	plan.items[index], plan.items[neighbor] = plan.items[neighbor], plan.items[index]
	return plan, nil
}

// Reset is distinct from removing an item: it removes the entire override.
// Only a comment-free, contiguous, literal scalar list in a block mapping
// can be reset. The parent and any sibling settings remain untouched.
func planConfigEditScalarListReset(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	path, list := configEditCollectionDestination(c, tree, selector)
	if len(path) == 0 || value != nil && value != true {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	item := list.Type().Elem()
	if _, ok := configEditScalarItemField(item); !ok {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	parent, name := path[:len(path)-1], path[len(path)-1].key
	owner, expandedOwner := configEditOwner(d.root, parent), configEditOwner(tree, parent)
	if !directConfigEditorMapping(owner) || !directConfigEditorMapping(expandedOwner) || owner.Style != 0 || expandedOwner.Style != 0 || len(owner.Content) < 4 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	key, raw := configEditMappingValue(owner, name)
	other, expanded := configEditMappingValue(expandedOwner, name)
	if key == nil || other == nil || raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || raw.Anchor != "" || len(raw.Content) != list.Len() || !sameInspectorYAMLNode(key, other) || !sameInspectorYAMLNode(raw, expanded) || key.HeadComment != "" || key.LineComment != "" || key.FootComment != "" || raw.HeadComment != "" || raw.LineComment != "" || raw.FootComment != "" {
		return configEditSequencePlan{}, errConfigEditSource
	}
	token, err := d.token(key)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	start := d.parsed.editLines[key.Line-1].offset
	newline := bytes.IndexByte(source[token.end:], '\n')
	if newline < 0 || len(bytes.TrimSpace(source[start:token.start])) != 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	end := token.end + newline + 1
	switch raw.Style {
	case yaml.FlowStyle:
		span, _, ok := d.scalarFlowListBounds(key, raw, expanded, item)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		if span.end > end {
			newline := bytes.IndexByte(source[span.end:], '\n')
			if newline < 0 {
				return configEditSequencePlan{}, errConfigEditSource
			}
			end = span.end + newline + 1
		}
		if len(bytes.TrimSpace(source[span.end:end])) != 0 {
			return configEditSequencePlan{}, errConfigEditSource
		}
	case 0:
		if len(raw.Content) == 0 || !bytes.Equal(bytes.TrimSpace(source[token.end:end]), []byte(":")) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		for _, node := range raw.Content {
			span, ok := d.collectionEntry(node, item, false)
			if !ok || span.occurrence != token.occurrence || span.start != end || node.LineComment != "" {
				return configEditSequencePlan{}, errConfigEditSource
			}
			end = span.end
		}
	default:
		return configEditSequencePlan{}, errConfigEditSource
	}
	index := slices.Index(expandedOwner.Content, other)
	if index < 0 || index%2 != 0 || index+1 >= len(expandedOwner.Content) || expandedOwner.Content[index+1] != expanded {
		return configEditSequencePlan{}, errConfigEditSource
	}
	return configEditSequencePlan{token: configEditToken{token.occurrence, start, end}, sequence: expandedOwner, items: slices.Delete(slices.Clone(expandedOwner.Content), index, index+2)}, nil
}
