package glance

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

func configEditAllRemovalKeys(string) bool { return true }

func configEditRemovalScalarItem(node *yaml.Node, item reflect.Type) bool {
	return node != nil && node.HeadComment == "" && node.FootComment == "" && configEditLiteralScalarItem(node, item)
}

func configEditCollectionRemovalKeys(node *yaml.Node, itemType reflect.Type) func(string) bool {
	fields := configEditorFields()(itemType)
	return func(key string) bool {
		field, known := fields[key]
		if !known || field.protected || field.replacement != "" {
			return false
		}
		if !configEditorProtectedKey(key) {
			return true
		}
		_, target := configEditMappingValue(node, key)
		return configEditorLiteralNavigationField(key, field, target)
	}
}

// Apply the existing removal field policy independently of physical ownership.
// A reference can detach a complete literal subtree without rewriting its
// contents, including single-line flow collections. Never admit aliases,
// anchors, variable expressions or protected fields through this path.
func (d *configEditDocument) removalLiteral(node *yaml.Node, nested bool, keys func(string) bool, profileReferences bool, depth int) bool {
	if node == nil || depth > configInspectorMaxSyntaxDepth || node.Anchor != "" || node.HeadComment != "" ||
		node.FootComment != "" || node.Style&yaml.TaggedStyle != 0 {
		return false
	}
	switch node.Kind {
	case yaml.ScalarNode:
		_, ok := d.lastStructuralToken(node, nested, keys, 0, profileReferences)
		return ok
	case yaml.MappingNode:
		if !directConfigEditorMapping(node) {
			return false
		}
		for i := 0; i < len(node.Content); i += 2 {
			if !keys(node.Content[i].Value) {
				return false
			}
		}
	case yaml.SequenceNode:
	default:
		return false
	}
	for _, child := range node.Content {
		if !nested && child.Kind != yaml.ScalarNode || !d.removalLiteral(child, nested, keys, profileReferences, depth+1) {
			return false
		}
	}
	return true
}

// Find the outermost complete include occurrence supplying exactly the
// selected entry. The referenced file may be shared or read-only; only the
// directive owner must be singly owned and writable. A multi-item fragment
// cannot be detached as a single item. Cache its parsed shape per occurrence
// so capability enumeration does not repeatedly expand large list files.
func (d *configEditDocument) removalReference(first *yaml.Node, kind yaml.Kind, content []*yaml.Node) (configEditToken, bool) {
	if first == nil || first.Line < 1 || first.Line > len(d.parsed.inspectorOccurrences) {
		return configEditToken{}, false
	}
	inspection := d.parsed.inspector
	if len(inspection.editFiles) != len(inspection.occurrences) {
		return configEditToken{}, false
	}
	if d.removalIncludes == nil {
		d.removalIncludes = make(map[int]*yaml.Node)
	}
	var selected configEditToken
	for id := int(d.parsed.inspectorOccurrences[first.Line-1]); id > 1; id = inspection.occurrences[id-1].Parent {
		token, ok := d.reorderIncludeDirective(id)
		if !ok {
			continue
		}
		entry, cached := d.removalIncludes[id]
		if !cached {
			source := inspection.editFiles[id]
			entry, _ = d.capturedFragmentTree(source.path, source.contents)
			d.removalIncludes[id] = entry
		}
		if entry != nil && entry.Kind == kind && entry.Style == 0 && entry.Anchor == "" &&
			slices.EqualFunc(entry.Content, content, sameInspectorYAMLNode) {
			selected = token
		}
	}
	return selected, selected.occurrence != 0
}

func (d *configEditDocument) spanRemovesIncludes(token configEditToken) bool {
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	return token.start >= 0 && token.start < token.end && token.end <= len(source) &&
		configIncludePattern.Match(source[token.start:token.end])
}

// Prefer detaching the reference over editing an included definition. Keep
// the existing inline-entry path for a uniquely owned multi-item list file.
// A literal container with its own nested includes may also be removed as a
// complete physical block, provided the ordinary removal policy permits it.
func (d *configEditDocument) removalSequenceEntry(node *yaml.Node, bounds func(*yaml.Node) (configEditToken, bool),
	allowed func(*yaml.Node) bool) (configEditToken, bool) {
	if allowed != nil && allowed(node) {
		if token, ok := d.removalReference(node, yaml.SequenceNode, []*yaml.Node{node}); ok {
			return token, true
		}
		if node.Kind == yaml.MappingNode {
			if token, ok := d.reorderBlockEntry(node); ok && d.spanRemovesIncludes(token) {
				return token, true
			}
		}
	}
	return bounds(node)
}

// Replace a final entry with an explicit empty list in its physical owner.
// A directive does not have a sequence dash; using a child's scalar offsets
// against the parent would be invalid. Preserve LF/CRLF and handle YAML's
// indentless block lists by ensuring the new flow value is below its key.
func (d *configEditDocument) emptyRemovalList(path []configEditStep, token configEditToken) ([]byte, bool) {
	if len(path) == 0 || path[len(path)-1].key == "" {
		return nil, false
	}
	owner := configEditOwner(d.root, path[:len(path)-1])
	key, _ := configEditMappingValue(owner, path[len(path)-1].key)
	if key == nil || key.Line < 1 || key.Line > len(d.lines) {
		return nil, false
	}
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	if token.start < 0 || token.start >= token.end || token.end > len(source) {
		return nil, false
	}
	block := source[token.start:token.end]
	indent := len(block) - len(bytes.TrimLeft(block, " "))
	if indent == len(block) || block[indent] == '\t' || !bytes.HasSuffix(block, []byte{'\n'}) {
		return nil, false
	}
	inherited := -1
	if int(d.parsed.inspectorOccurrences[key.Line-1]) == token.occurrence {
		inherited = d.parsed.editLines[key.Line-1].indent
	} else {
		for i, id := range d.parsed.inspectorOccurrences {
			if int(id) == token.occurrence {
				inherited = d.parsed.editLines[i].indent
				break
			}
		}
	}
	if inherited < 0 {
		return nil, false
	}
	if indent+inherited < key.Column {
		indent = key.Column + 1 - inherited
	}
	ending := "\n"
	if bytes.HasSuffix(block, []byte("\r\n")) {
		ending = "\r\n"
	}
	return []byte(strings.Repeat(" ", indent) + "[]" + ending), true
}

func (d *configEditDocument) planSequenceRemoval(path []configEditStep, raw, expanded *yaml.Node, index int,
	bounds func(*yaml.Node) (configEditToken, bool), allowed func(*yaml.Node) bool, allowEmpty, profile bool) (configEditSequencePlan, error) {
	if raw == nil || expanded == nil || len(raw.Content) != len(expanded.Content) || index < 0 || index >= len(raw.Content) ||
		!profile && !sameInspectorYAMLNode(raw.Content[index], expanded.Content[index]) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if len(raw.Content) == 1 && !allowEmpty {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	token, ok := d.removalSequenceEntry(raw.Content[index], bounds, allowed)
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	plan := configEditSequencePlan{token: token, sequence: expanded,
		items: slices.Delete(slices.Clone(expanded.Content), index, index+1), removesIncludes: d.spanRemovesIncludes(token)}
	if len(plan.items) == 0 {
		plan.post, ok = d.emptyRemovalList(path, token)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.emptyCollection = true
	}
	return plan, nil
}

// Only occurrences whose directives are covered by a verified removal span,
// and their descendants, may disappear. The remaining physical edges and
// multiplicity must agree exactly. Syntax validation separately proves that
// the expanded tree contains precisely the requested logical deletion.
func (d *configEditDocument) verifyRemovedIncludeEdges(after *parsedYAMLConfig, plans []configEditSequencePlan) bool {
	type lines struct{ occurrence, first, last int }
	var ranges []lines
	for _, plan := range plans {
		if !plan.removesIncludes {
			continue
		}
		token := plan.token
		if !d.spanRemovesIncludes(token) {
			return false
		}
		source := d.parsed.inspector.editFiles[token.occurrence].contents
		ranges = append(ranges, lines{token.occurrence, bytes.Count(source[:token.start], []byte{'\n'}) + 1,
			bytes.Count(source[:token.end], []byte{'\n'})})
	}
	removed := make(map[int]bool)
	for _, ref := range d.parsed.inspector.occurrences {
		if removed[ref.Parent] {
			removed[ref.ID] = true
			continue
		}
		for _, span := range ranges {
			if ref.Parent == span.occurrence && ref.Directive >= span.first && ref.Directive <= span.last {
				removed[ref.ID] = true
				break
			}
		}
	}
	for _, plan := range plans {
		if removed[plan.token.occurrence] {
			return false // Never write a source that this transaction detaches.
		}
	}
	if len(removed) == 0 {
		return false
	}
	expected, ok := configEditIncludeEdges(d.parsed, removed)
	actual, otherOK := configEditIncludeEdges(after, nil)
	if !ok || !otherOK || !maps.Equal(expected, actual) {
		return false
	}
	paths := make(map[string]struct{})
	for edge := range expected {
		paths[edge[1]] = struct{}{}
	}
	return maps.Equal(paths, after.Includes)
}

// Dashboard removal deletes membership, not page definitions. Authorization
// checks in planConfigEditDashboard run before any of these source proofs.
func (d *configEditDocument) planDashboardRemoval(raw, expanded *yaml.Node, index int) (configEditSequencePlan, error) {
	if len(raw.Content) <= 2 || index < 0 || index+1 >= len(raw.Content) || index%2 != 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	key, members := raw.Content[index], raw.Content[index+1]
	if members.Kind != yaml.SequenceNode || members.Anchor != "" || len(members.Content) == 0 || members.Style & ^yaml.FlowStyle != 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	for _, member := range members.Content {
		if !configEditLiteralScalarItem(member, reflect.TypeFor[string]()) {
			return configEditSequencePlan{}, errConfigEditSource
		}
	}
	var token configEditToken
	var post []byte
	var ok bool
	if raw.Style == yaml.FlowStyle {
		token, ok = d.dashboardFlowRemoval(raw, expanded, index)
	} else {
		// Detach a complete include before considering any physical member
		// bytes. The entire included file, including its comments, survives.
		pair := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: raw.Content[index : index+2]}
		token, ok = d.removalReference(key, yaml.MappingNode, pair.Content)
		if !ok {
			token, post, ok = d.dashboardRemovalBlock(pair, key, members)
		}
	}
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	return configEditSequencePlan{token: token, post: post, sequence: expanded,
		items: slices.Delete(slices.Clone(expanded.Content), index, index+2), removesIncludes: d.spanRemovesIncludes(token)}, nil
}

// Prove the physical extent of a dashboard's literal membership independently
// of the copy/reorder policy. Comments on a key or member do not make a
// deletion unsafe: leave standalone comments and blank lines intact, and
// reparse the exact captured fragment to establish that no other entry is
// being removed. Included member files are never rewritten.
func (d *configEditDocument) dashboardRemovalBlock(pair, key, members *yaml.Node) (configEditToken, []byte, bool) {
	fail := configEditToken{}
	first, err := d.token(key)
	if err != nil {
		return fail, nil, false
	}
	source := d.parsed.inspector.editFiles[first.occurrence].contents
	start := d.parsed.editLines[key.Line-1].offset
	if start < 0 || start > first.start || len(bytes.Trim(source[start:first.start], " ")) != 0 {
		return fail, nil, false
	}
	lineEnd := func(offset int) int {
		if n := bytes.IndexByte(source[offset:], '\n'); n >= 0 {
			return offset + n + 1
		}
		return len(source)
	}
	end := lineEnd(first.end)
	// Resolve every source line back to the owner of the dashboard key.
	// A descendant's complete directive, not its scalar offset, is the
	// physical boundary in that owner.
	includeLine := func(line int) bool {
		if line < 1 || line > len(d.parsed.editLines) {
			return false
		}
		id := int(d.parsed.inspectorOccurrences[line-1])
		if id == first.occurrence {
			offset := d.parsed.editLines[line-1].offset
			if offset < start || offset >= len(source) {
				return false
			}
			end = max(end, lineEnd(offset))
			return true
		}
		for id > 1 && d.parsed.inspector.occurrences[id-1].Parent != first.occurrence {
			id = d.parsed.inspector.occurrences[id-1].Parent
		}
		directive, ok := d.reorderIncludeDirective(id)
		if !ok || directive.occurrence != first.occurrence || directive.start < start {
			return false
		}
		end = max(end, directive.end)
		return true
	}
	if !includeLine(members.Line) {
		return fail, nil, false
	}
	for _, member := range members.Content {
		if _, err := d.tokenInOccurrence(member, false); err != nil || !includeLine(member.Line) {
			return fail, nil, false
		}
	}
	matches := func(end int) bool {
		entry, err := d.capturedFragmentTree(d.parsed.inspector.editFiles[first.occurrence].path, source[start:end])
		return err == nil && sameInspectorYAMLNode(entry, pair)
	}
	if !matches(end) {
		// A multiline flow list may close on a separate physical line.
		// Only consume blank/comment lines and the closing delimiter; a
		// different YAML entry can never become a removal boundary.
		if members.Style != yaml.FlowStyle {
			return fail, nil, false
		}
		found := false
		for cursor := end; cursor < len(source); {
			next := lineEnd(cursor)
			line := bytes.TrimSpace(source[cursor:next])
			if len(line) != 0 && line[0] != '#' {
				found = line[0] == ']' && matches(next)
				end = next
				break
			}
			cursor = next
		}
		if !found {
			return fail, nil, false
		}
	}
	var post []byte
	for _, line := range bytes.SplitAfter(source[start:end], []byte{'\n'}) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] == '#' {
			post = append(post, line...)
		}
	}
	return configEditToken{first.occurrence, start, end}, post, true
}

// Remove one pair from a literal, single-line flow dashboard mapping. Use
// the existing scalar-list proof for every member list and verify every
// separator/delimiter, without reserializing the remaining mapping.
func (d *configEditDocument) dashboardFlowRemoval(raw, expanded *yaml.Node, index int) (configEditToken, bool) {
	if !sameInspectorYAMLNode(raw, expanded) || raw.Line < 1 || raw.Line > len(d.lines) {
		return configEditToken{}, false
	}
	line := d.lines[raw.Line-1]
	edit := d.parsed.editLines[raw.Line-1]
	column := configEditColumnOffset(line, raw.Column, raw.Line == 1 && bytes.HasPrefix(line, []byte{0xef, 0xbb, 0xbf}))
	id := int(d.parsed.inspectorOccurrences[raw.Line-1])
	file, ok := d.parsed.inspector.editFiles[id]
	if !ok || !d.singlyOwned(id) || column < edit.indent || column >= len(line) || line[column] != '{' {
		return configEditToken{}, false
	}
	start := edit.offset + column - edit.indent
	if start < 0 || start >= len(file.contents) || file.contents[start] != '{' {
		return configEditToken{}, false
	}
	source := file.contents
	cursor := start + 1
	var pairs []configEditToken
	for i := 0; i < len(raw.Content); i += 2 {
		key, members := raw.Content[i], raw.Content[i+1]
		keyToken, err := d.token(key)
		if err != nil || key.Line != raw.Line || members.Line != raw.Line || keyToken.occurrence != id ||
			keyToken.start < cursor || key.HeadComment != "" || key.FootComment != "" || key.LineComment != "" {
			return configEditToken{}, false
		}
		separator := bytes.TrimSpace(source[cursor:keyToken.start])
		if i == 0 && len(separator) != 0 || i > 0 && !bytes.Equal(separator, []byte{','}) {
			return configEditToken{}, false
		}
		list, _, valid := d.scalarFlowListBounds(key, members, expanded.Content[i+1], reflect.TypeFor[string]())
		if !valid || list.occurrence != id || list.end <= keyToken.end {
			return configEditToken{}, false
		}
		pairs = append(pairs, configEditToken{id, keyToken.start, list.end})
		cursor = list.end
	}
	for cursor < len(source) && (source[cursor] == ' ' || source[cursor] == '\t') {
		cursor++
	}
	if cursor >= len(source) || source[cursor] != '}' || cursor-start+1 > len(line)-column ||
		!bytes.Equal(source[start:cursor+1], line[column:column+cursor-start+1]) {
		return configEditToken{}, false
	}
	parsed, err := configEditSyntaxTree(source[start : cursor+1])
	if err != nil || !sameInspectorYAMLNode(parsed, raw) {
		return configEditToken{}, false
	}
	n := index / 2
	token := pairs[n]
	if n > 0 {
		token.start = pairs[n-1].end
	} else {
		token.end = pairs[n+1].start
	}
	return token, true
}
