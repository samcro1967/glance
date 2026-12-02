package glance

import (
	"bytes"
	"slices"

	"gopkg.in/yaml.v3"
)

const configEditUngroup = "ungroup"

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
func configEditUnindentGroup(block []byte, indent int) ([]byte, bool) {
	var result []byte
	prefix := bytes.Repeat([]byte{' '}, indent)
	for _, line := range bytes.SplitAfter(block, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		if !bytes.HasPrefix(line, prefix) {
			return nil, false
		}
		result = append(result, line[indent:]...)
	}
	return result, true
}

func planConfigEditUngroup(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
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
	plan.post, ok = configEditUnindentGroup(source[start:end], childIndent-indent)
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	plan.items = slices.Replace(slices.Clone(expanded.Content), index, index+1, current.Content...)
	plan.changedLines = true
	return plan, nil
}
