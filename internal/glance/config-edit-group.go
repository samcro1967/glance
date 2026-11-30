package glance

import (
	"bytes"
	"reflect"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"
)

const (
	configEditGroupSiblings = "group-siblings"
	configEditUngroup       = "ungroup"
	configEditGroupLimit    = 8
)

func configEditGroupMember(d *configEditDocument, raw, expanded *yaml.Node) (configEditToken, bool) {
	_, kind := configEditMappingValue(raw, "type")
	if !inspectorScalarCandidate(kind) || !sameInspectorYAMLNode(raw, expanded) ||
		!configEditCreationLiteralWidget(raw, kind.Value, false, 0, false, false) {
		return configEditToken{}, false
	}
	return d.blockMappingEntry(raw, true, func(string) bool { return true })
}

func configEditGroupIndent(d *configEditDocument, entry configEditToken, node *yaml.Node) (int, bool) {
	key, err := d.token(node.Content[0])
	if err != nil || key.occurrence != entry.occurrence || key.start < entry.start+2 {
		return 0, false
	}
	source := d.parsed.inspector.editFiles[entry.occurrence].contents
	prefix := source[entry.start:key.start]
	indent := len(prefix) - 2
	return indent, bytes.Equal(prefix, append(bytes.Repeat([]byte{' '}, indent), '-', ' '))
}

// Only entire, contiguous literal mappings can be reindented. Keep the
// original YAML tokens, comments, newline style and quoting inside each item.
func configEditAdjustGroupIndent(block []byte, delta int) ([]byte, bool) {
	var result []byte
	for _, line := range bytes.SplitAfter(block, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		if delta > 0 {
			result = append(result, bytes.Repeat([]byte{' '}, delta)...)
		} else {
			prefix := bytes.Repeat([]byte{' '}, -delta)
			if !bytes.HasPrefix(line, prefix) {
				return nil, false
			}
			line = line[-delta:]
		}
		result = append(result, line...)
	}
	return result, true
}

func planConfigEditGrouping(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	location, item, _ := selector.widgetLocation(c)
	if selector.scope != "" || item == nil || len(selector.widgets) == 0 || len(location) < 2 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	index := location[len(location)-1].index
	parent := location[:len(location)-1]
	destination := selector
	destination.structure = configEditAppendWidget
	destination.widgets = selector.widgets[:len(selector.widgets)-1]
	destinationTypes := configEditWidgetTypes(c, destination)
	raw, expanded := configEditWidgetSequence(d.root, parent), configEditWidgetSequence(tree, parent)
	if raw == nil || expanded == nil || index >= len(raw.Content) || len(raw.Content) != len(expanded.Content) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	entry, ok := configEditGroupMember(d, raw.Content[index], expanded.Content[index])
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	indent, ok := configEditGroupIndent(d, entry, raw.Content[index])
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	source := d.parsed.inspector.editFiles[entry.occurrence].contents
	plan := configEditSequencePlan{token: entry, sequence: expanded}
	if selector.structure == configEditUngroup {
		if value != nil && value != true || item.GetType() != "group" {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		node := raw.Content[index]
		for i := 0; i < len(node.Content); i += 2 {
			if !slices.Contains([]string{"type", "title", "widgets"}, node.Content[i].Value) {
				return configEditSequencePlan{}, errConfigEditOperations
			}
		}
		_, members := configEditMappingValue(node, "widgets")
		_, current := configEditMappingValue(expanded.Content[index], "widgets")
		if members == nil || current == nil || members.Kind != yaml.SequenceNode || len(members.Content) == 0 ||
			len(members.Content) != len(current.Content) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		start := -1
		end := -1
		childIndent := 0
		for i, child := range members.Content {
			token, proven := configEditGroupMember(d, child, current.Content[i])
			_, childType := configEditMappingValue(child, "type")
			if !proven || token.occurrence != entry.occurrence || token.start <= entry.start ||
				token.end > entry.end || end != -1 && token.start != end || !slices.Contains(destinationTypes, childType.Value) {
				return configEditSequencePlan{}, errConfigEditSource
			}
			if start == -1 {
				start = token.start
				childIndent, proven = configEditGroupIndent(d, token, child)
				if !proven || childIndent <= indent {
					return configEditSequencePlan{}, errConfigEditSource
				}
			}
			end = token.end
		}
		if end != entry.end {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.post, ok = configEditAdjustGroupIndent(source[start:end], indent-childIndent)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.items = slices.Replace(slices.Clone(expanded.Content), index, index+1, current.Content...)
		plan.changedLines = true
		return plan, nil
	}

	count := 2
	if !slices.Contains(destinationTypes, "group") {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if value != nil {
		number, ok := value.(string)
		var err error
		count, err = strconv.Atoi(number)
		if !ok || err != nil || strconv.Itoa(count) != number {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	}
	if count < 2 || count > configEditGroupLimit || count > len(raw.Content)-index {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	_, allowed := configEditNestedWidgetCatalog(reflect.TypeFor[groupWidget](), reflect.TypeFor[widgets]())
	for i := index; i < index+count; i++ {
		node := raw.Content[i]
		_, kind := configEditMappingValue(node, "type")
		token, proven := configEditGroupMember(d, node, expanded.Content[i])
		if !proven || !slices.Contains(allowed, kind.Value) || token.occurrence != entry.occurrence ||
			i != index && token.start != plan.token.end {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.token.end = token.end
	}
	members, _ := configEditAdjustGroupIndent(source[entry.start:plan.token.end], 4)
	ending := "\n"
	if bytes.HasSuffix(source[entry.start:entry.end], []byte("\r\n")) {
		ending = "\r\n"
	}
	padding := bytes.Repeat([]byte{' '}, indent)
	plan.post = append(append(bytes.Clone(padding), "- type: group"+ending...), padding...)
	plan.post = append(plan.post, "  widgets:"+ending...)
	plan.post = append(plan.post, members...)
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "type"}, {Kind: yaml.ScalarNode, Tag: "!!str", Value: "group"},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "widgets"},
		{Kind: yaml.SequenceNode, Tag: "!!seq", Content: slices.Clone(expanded.Content[index : index+count])},
	}}
	plan.items = slices.Replace(slices.Clone(expanded.Content), index, index+count, node)
	return plan, nil
}
