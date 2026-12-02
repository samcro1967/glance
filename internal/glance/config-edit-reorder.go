package glance

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Reordering never copies, removes or edits a widget's fields. Prove the
// complete physical entry independently of the narrower creation/copy policy.
// The cache is separate from ordinary block bounds: an include-containing
// entry must never become a valid anchor for a copy. Removal must separately
// prove that its existing field policy permits the entire selected entry.
func (d *configEditDocument) reorderEntry(node *yaml.Node, bounds func(*yaml.Node) (configEditToken, bool)) (configEditToken, bool) {
	if token, ok := bounds(node); ok {
		return token, true
	}
	if token, cached := d.reorderEntries[node]; cached {
		return token, token.occurrence != 0
	}
	token, ok := d.reorderBlockEntry(node)
	if d.reorderEntries == nil {
		d.reorderEntries = make(map[*yaml.Node]configEditToken)
	}
	d.reorderEntries[node] = token
	return token, ok
}

// Existing scalar-span ownership rules still apply. For a single-line flow
// collection, also account for its closing delimiter. The full entry is
// subsequently reparsed, so a guessed delimiter cannot authorize a move.
func (d *configEditDocument) lastReorderToken(node *yaml.Node, depth int) (yaml.ScalarPosition, bool) {
	if node == nil || depth > configInspectorMaxSyntaxDepth || node.Anchor != "" || node.HeadComment != "" ||
		node.FootComment != "" || node.Style&yaml.TaggedStyle != 0 {
		return yaml.ScalarPosition{}, false
	}
	if node.Kind == yaml.ScalarNode || len(node.Content) == 0 {
		return d.lastStructuralToken(node, true, func(string) bool { return true }, depth)
	}
	if node.Kind != yaml.SequenceNode && !directConfigEditorMapping(node) {
		return yaml.ScalarPosition{}, false
	}
	var end yaml.ScalarPosition
	for _, child := range node.Content {
		position, ok := d.lastReorderToken(child, depth+1)
		if !ok {
			return yaml.ScalarPosition{}, false
		}
		end = position
	}
	if node.Style&yaml.FlowStyle == 0 {
		return end, true
	}
	if end.Line != node.Line || end.Line < 1 || end.Line > len(d.lines) {
		return yaml.ScalarPosition{}, false
	}
	line := d.lines[end.Line-1]
	start := configEditColumnOffset(line, end.Column, end.Line == 1 && bytes.HasPrefix(line, []byte{0xef, 0xbb, 0xbf}))
	if start < 0 || start >= len(line) {
		return yaml.ScalarPosition{}, false
	}
	at := start
	for at < len(line) && (line[at] == ' ' || line[at] == '\t') {
		at++
	}
	if at < len(line) && line[at] == ',' {
		at++
		for at < len(line) && (line[at] == ' ' || line[at] == '\t') {
			at++
		}
	}
	close := byte(']')
	if node.Kind == yaml.MappingNode {
		close = '}'
	}
	if at >= len(line) || line[at] != close {
		return yaml.ScalarPosition{}, false
	}
	end.Column += utf8.RuneCount(line[start : at+1])
	return end, true
}

// Resolve a captured include occurrence to its exact directive in the parent.
// Only the parent file is rewritten; the included file is not moved, copied,
// inlined or modified. Keep the original spelling of the directive.
func (d *configEditDocument) reorderIncludeDirective(id int) (configEditToken, bool) {
	inspection := d.parsed.inspector
	if id <= 1 || id > len(inspection.occurrences) {
		return configEditToken{}, false
	}
	ref := inspection.occurrences[id-1]
	child, childOK := inspection.editFiles[id]
	parent, parentOK := inspection.editFiles[ref.Parent]
	if !childOK || !parentOK || !d.singlyOwned(ref.Parent) || ref.Directive < 1 {
		return configEditToken{}, false
	}
	lines := bytes.SplitAfter(parent.contents, []byte{'\n'})
	if ref.Directive > len(lines) {
		return configEditToken{}, false
	}
	line := lines[ref.Directive-1]
	if !bytes.HasSuffix(line, []byte{'\n'}) {
		return configEditToken{}, false
	}
	physical := bytes.TrimSuffix(line, []byte{'\n'})
	match := configIncludePattern.FindSubmatch(physical)
	if len(match) != 3 || !bytes.Equal(match[0], physical) {
		return configEditToken{}, false
	}
	name := strings.TrimSpace(string(match[2]))
	if !filepath.IsAbs(name) {
		name = filepath.Join(filepath.Dir(parent.path), name)
	}
	if filepath.Clean(name) != child.path {
		return configEditToken{}, false
	}
	start := 0
	for _, previous := range lines[:ref.Directive-1] {
		start += len(previous)
	}
	return configEditToken{ref.Parent, start, start + len(line)}, true
}

// Locate a mapping's complete physical block even when it contains an include
// or a literal flow collection. Re-expand only captured bytes, with no disk or
// environment reads. Requiring exactly one equal raw sequence item proves that
// no neighboring item or partial include has been absorbed into this range.
func (d *configEditDocument) reorderBlockEntry(node *yaml.Node) (configEditToken, bool) {
	return d.verifiedStructuralBlock(node, true)
}

// A dashboard mapping pair and a sequence mapping item have the same
// physical-boundary proof, but different opening syntax and fragment shape.
func (d *configEditDocument) verifiedStructuralBlock(node *yaml.Node, sequenceEntry bool) (configEditToken, bool) {
	if !directConfigEditorMapping(node) || node.Style != 0 || len(node.Content) == 0 {
		return configEditToken{}, false
	}
	first := node.Content[0]
	startToken, err := d.token(first)
	last, ok := d.lastReorderToken(node, 0)
	if err != nil || !ok || first.Line < 1 || last.Line < first.Line || last.Line > len(d.lines) {
		return configEditToken{}, false
	}
	source := d.parsed.inspector.editFiles[startToken.occurrence]
	start := d.parsed.editLines[first.Line-1].offset
	prefix := []byte(nil)
	if sequenceEntry {
		prefix = []byte("-")
	}
	if start < 0 || start > startToken.start || !bytes.Equal(bytes.TrimSpace(source.contents[start:startToken.start]), prefix) {
		return configEditToken{}, false
	}
	lastIndex := last.Line - 1
	column := configEditColumnOffset(d.lines[lastIndex], last.Column, false)
	if column < 0 {
		return configEditToken{}, false
	}
	if column == 0 {
		lastIndex--
	} else if tail := bytes.TrimSpace(d.lines[lastIndex][column:]); len(tail) != 0 && tail[0] != '#' {
		return configEditToken{}, false
	}
	if lastIndex < first.Line-1 {
		return configEditToken{}, false
	}
	id := int(d.parsed.inspectorOccurrences[lastIndex])
	var end int
	if id == startToken.occurrence {
		offset := d.parsed.editLines[lastIndex].offset
		if offset < start || offset > len(source.contents) {
			return configEditToken{}, false
		}
		if offset == len(source.contents) {
			end = offset // Synthetic empty line after a trailing LF.
		} else if newline := bytes.IndexByte(source.contents[offset:], '\n'); newline >= 0 {
			end = offset + newline + 1
		} else {
			return configEditToken{}, false
		}
	} else {
		// The final token must belong to a descendant of the physical owner.
		// Map it back to the direct include that appears in that owner.
		for id > 1 && d.parsed.inspector.occurrences[id-1].Parent != startToken.occurrence {
			id = d.parsed.inspector.occurrences[id-1].Parent
		}
		directive, ok := d.reorderIncludeDirective(id)
		if !ok || directive.occurrence != startToken.occurrence {
			return configEditToken{}, false
		}
		end = directive.end
	}
	if end <= start || end > len(source.contents) {
		return configEditToken{}, false
	}
	entry, err := d.capturedFragmentTree(source.path, source.contents[start:end])
	if err != nil {
		return configEditToken{}, false
	}
	if sequenceEntry {
		if entry.Kind != yaml.SequenceNode || len(entry.Content) != 1 || !sameInspectorYAMLNode(entry.Content[0], node) {
			return configEditToken{}, false
		}
	} else if !sameInspectorYAMLNode(entry, node) {
		return configEditToken{}, false
	}
	return configEditToken{startToken.occurrence, start, end}, true
}

// Parse a fragment with the canonical include walker using only captured
// inputs. Never read new files, follow symlinks or expand variables here.
func (d *configEditDocument) capturedFragmentTree(path string, fragment []byte) (*yaml.Node, error) {
	contents := fragment
	if configIncludePattern.Match(fragment) {
		files := make(map[string]configEditSource, len(d.parsed.inspector.editFiles))
		for _, file := range d.parsed.inspector.editFiles {
			files[file.path] = file
		}
		firstRead := true
		parsed, err := expandConfigIncludes(path, nil, 0, nil, 0, 0, func(name string, _ int) ([]byte, bool, os.FileInfo, error) {
			if firstRead {
				firstRead = false
				return fragment, false, nil, nil
			}
			file, ok := files[name]
			if !ok || name == path {
				return nil, false, nil, errConfigEditSource
			}
			return file.contents, false, nil, nil
		})
		if err != nil || len(parsed.Contents) > configInspectorMaxYAMLBytes {
			return nil, errConfigEditSource
		}
		contents = parsed.Contents
	}
	return configEditSyntaxTree(contents)
}

// A complete single-item include can move by exchanging its reference with
// another reference or an inline sibling in the same physical list. A
// partial multi-item include must not be mistaken for an individual reference.
func (d *configEditDocument) reorderEntryAncestors(token configEditToken) []configEditToken {
	out := []configEditToken{token}
	for token.occurrence > 1 {
		source := d.parsed.inspector.editFiles[token.occurrence].contents
		if token.start < 0 || token.end > len(source) || token.start >= token.end ||
			len(bytes.TrimSpace(source[:token.start])) != 0 || len(bytes.TrimSpace(source[token.end:])) != 0 {
			break
		}
		parent, ok := d.reorderIncludeDirective(token.occurrence)
		if !ok {
			break
		}
		out = append(out, parent)
		token = parent
	}
	return out
}

func (d *configEditDocument) swapLayoutEntries(raw, expanded *yaml.Node, index, neighbor int,
	bounds func(*yaml.Node) (configEditToken, bool)) (configEditSequencePlan, error) {
	return d.swapLayoutEntriesWithCommentGaps(raw, expanded, index, neighbor, bounds, false)
}

// Standalone comments in dashboard membership lists remain at their physical
// positions (including commented-out memberships). Inline comments travel with
// the entry. Other structural lists retain their stricter gap policy.
func (d *configEditDocument) swapLayoutEntriesWithCommentGaps(raw, expanded *yaml.Node, index, neighbor int,
	bounds func(*yaml.Node) (configEditToken, bool), preserveComments bool) (configEditSequencePlan, error) {
	if index < 0 || neighbor < 0 || index >= len(raw.Content) || neighbor >= len(raw.Content) ||
		index == neighbor || len(raw.Content) != len(expanded.Content) ||
		!sameInspectorYAMLNode(raw.Content[index], expanded.Content[index]) ||
		!sameInspectorYAMLNode(raw.Content[neighbor], expanded.Content[neighbor]) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	first, ok := d.reorderEntry(raw.Content[index], bounds)
	second, otherOK := d.reorderEntry(raw.Content[neighbor], bounds)
	if !ok || !otherOK {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if index > neighbor {
		first, second = second, first
	}
	for _, left := range d.reorderEntryAncestors(first) {
		for _, right := range d.reorderEntryAncestors(second) {
			if left.occurrence != right.occurrence || left.end > right.start {
				continue
			}
			source := d.parsed.inspector.editFiles[left.occurrence].contents
			a, gap, b := source[left.start:left.end], source[left.end:right.start], source[right.start:right.end]
			// Adjacent logical entries may have blank lines between them.
			// Dashboard membership also permits standalone comment gaps.
			// Equal-position micro items may have other physical entries between them.
			if max(index, neighbor)-min(index, neighbor) == 1 && len(bytes.TrimSpace(gap)) != 0 {
				if !preserveComments || !configEditCommentOnlyGap(gap) {
					continue
				}
			}
			indent := func(block []byte) []byte { return block[:len(block)-len(bytes.TrimLeft(block, " \t"))] }
			if !bytes.Equal(indent(a), indent(b)) {
				continue
			}
			plan := configEditSequencePlan{token: configEditToken{left.occurrence, left.start, right.end},
				sequence: expanded, items: slices.Clone(expanded.Content), changedLines: true,
				reordersIncludes: configIncludePattern.Match(a) || configIncludePattern.Match(b)}
			plan.post = append(bytes.Clone(b), gap...)
			plan.post = append(plan.post, a...)
			plan.items[index], plan.items[neighbor] = plan.items[neighbor], plan.items[index]
			return plan, nil
		}
	}
	return configEditSequencePlan{}, errConfigEditSource
}

// Only blank lines and standalone YAML comments may remain between two
// verified adjacent membership entries. Never skip a directive or YAML item.
func configEditCommentOnlyGap(gap []byte) bool {
	for _, line := range bytes.Split(gap, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) != 0 && line[0] != '#' {
			return false
		}
	}
	return true
}

// A reorder may change occurrence numbering, but never the include graph's
// physical parent/child edges or their multiplicity. Canonical compilation
// separately checks the entire expected expanded YAML tree.
func configEditSameIncludeEdges(before, after *parsedYAMLConfig) bool {
	if !maps.Equal(before.Includes, after.Includes) {
		return false
	}
	a, ok := configEditIncludeEdges(before, nil)
	b, otherOK := configEditIncludeEdges(after, nil)
	return ok && otherOK && maps.Equal(a, b)
}

func configEditIncludeEdges(parsed *parsedYAMLConfig, omitted map[int]bool) (map[[2]string]int, bool) {
	inspection := parsed.inspector
	if len(inspection.editFiles) != len(inspection.occurrences) {
		return nil, false
	}
	result := make(map[[2]string]int)
	for _, ref := range inspection.occurrences {
		if ref.Parent == 0 || omitted[ref.ID] {
			continue
		}
		parent, ok := inspection.editFiles[ref.Parent]
		child, childOK := inspection.editFiles[ref.ID]
		if !ok || !childOK {
			return nil, false
		}
		result[[2]string{parent.path, child.path}]++
	}
	return result, true
}
