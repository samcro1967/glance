package glance

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var errConfigEditSource = errors.New("configuration source cannot be verified for editing")

// Offsets are recorded by the include walker before it inserts indentation.
// Occurrence IDs remain in the existing inspector provenance map.
type configEditLine struct {
	offset, indent int
}

type configEditSource struct {
	path     string
	contents []byte
	info     os.FileInfo
}

type configEditToken struct {
	occurrence int
	start, end int
}

// The captured bytes, file identities and span map are private to the caller.
// Source capture is opt-in. Ordinary loading and inspector projection do not
// allocate this map or retain physical configuration bytes.
type configEditDocument struct {
	parsed          *parsedYAMLConfig
	root            *yaml.Node
	spans           map[*yaml.Node]yaml.ScalarSpan
	lines           [][]byte
	entries         map[*yaml.Node]configEditToken
	reorderEntries  map[*yaml.Node]configEditToken
	removalIncludes map[int]*yaml.Node
}

func readConfigEditDocument(path string) (*configEditDocument, error) {
	files := make(map[int]configEditSource)
	parsed, err := readConfigIncludesCaptured(path, files)
	if err != nil {
		return nil, err
	}
	if parsed.inspector.failure.Code != "" || len(parsed.Contents) > configInspectorMaxYAMLBytes ||
		len(parsed.editLines) != len(parsed.Sources) || len(parsed.inspectorOccurrences) != len(parsed.editLines) {
		return nil, errConfigEditSource
	}
	// YAML accepts other Unicode line separators. Restrict this source mapping
	// to encodings and line breaks represented by the canonical include walker.
	if !utf8.Valid(parsed.Contents) || bytes.ContainsAny(parsed.Contents, "\u0085\u2028\u2029") {
		return nil, errConfigEditSource
	}
	lines := bytes.Split(parsed.Contents, []byte{'\n'})
	for i, line := range lines {
		if i < len(lines)-1 {
			line = bytes.TrimSuffix(line, []byte{'\r'})
		}
		if bytes.IndexByte(line, '\r') >= 0 {
			return nil, errConfigEditSource
		}
	}
	if len(lines) != len(parsed.editLines) {
		return nil, errConfigEditSource
	}
	document, spans, err := yaml.ParseScalarSpans(parsed.Contents)
	if err != nil {
		return nil, err
	}
	if document == nil || len(document.Content) != 1 {
		return nil, errConfigEditSource
	}
	return &configEditDocument{parsed: parsed, root: document.Content[0], spans: spans, lines: lines}, nil
}

// This proves the physical token location. Before granting an editable
// property, callers must also prove the semantic owner and its effective
// value after variable expansion and canonical compilation.
func (d *configEditDocument) token(node *yaml.Node) (configEditToken, error) {
	return d.tokenInOccurrence(node, true)
}

func (d *configEditDocument) tokenInOccurrence(node *yaml.Node, requireUnique bool) (configEditToken, error) {
	span, ok := d.spans[node]
	if !ok || span.Decorated || span.Start.Line != span.End.Line ||
		span.Start.Line < 1 || span.Start.Line > len(d.lines) ||
		strings.Contains(node.Value, "${") {
		return configEditToken{}, errConfigEditSource
	}
	index := span.Start.Line - 1
	occurrence := int(d.parsed.inspectorOccurrences[index])
	source, ok := d.parsed.inspector.editFiles[occurrence]
	if !ok || requireUnique && !d.singlyOwned(occurrence) {
		return configEditToken{}, errConfigEditSource
	}
	line := d.lines[index]
	edit := d.parsed.editLines[index]
	initialBOM := index == 0 && bytes.HasPrefix(line, []byte("\xef\xbb\xbf"))
	start := configEditColumnOffset(line, span.Start.Column, initialBOM)
	end := configEditColumnOffset(line, span.End.Column, initialBOM)
	if start < edit.indent || end <= start {
		return configEditToken{}, errConfigEditSource
	}
	physical := edit.offset + start - edit.indent
	physicalEnd := physical + end - start
	if physical < 0 || physicalEnd > len(source.contents) ||
		!bytes.Equal(source.contents[physical:physicalEnd], line[start:end]) {
		return configEditToken{}, errConfigEditSource
	}
	return configEditToken{occurrence, physical, physicalEnd}, nil
}

// A complete block entry is bounded by its first and last scanner tokens.
// Verify each intervening line against one physical source occurrence, then
// parse just that slice to prove it contains exactly the selected subtree.
// Comments with uncertain ownership and decorated or interpolated nodes are
// excluded before offering any structural operation.
func (d *configEditDocument) blockSequenceEntry(node *yaml.Node, allowNested bool, allowKey func(string) bool) (configEditToken, bool) {
	return d.blockSequenceEntryWithOwnership(node, allowNested, allowKey, true)
}

func (d *configEditDocument) blockSequenceEntryWithOwnership(node *yaml.Node, allowNested bool, allowKey func(string) bool, requireUnique bool, allowProfileReferences ...bool) (configEditToken, bool) {
	first := node.Content[0]
	startIndex := first.Line - 1
	last, ok := d.lastStructuralToken(node, allowNested, allowKey, 0, allowProfileReferences...)
	if !ok || startIndex < 0 || last.Line <= startIndex || last.Line > len(d.lines) {
		return configEditToken{}, false
	}
	// Source geometry is stable for the captured document. Policy still runs
	// for each operation, including those that can copy or remove content.
	if token, found := d.entries[node]; found && (!requireUnique || d.singlyOwned(token.occurrence)) {
		return token, true
	}
	startToken, err := d.tokenInOccurrence(first, requireUnique)
	if err != nil {
		return configEditToken{}, false
	}
	start := d.parsed.editLines[startIndex].offset
	source := d.parsed.inspector.editFiles[startToken.occurrence].contents
	if !bytes.Equal(bytes.TrimSpace(source[start:startToken.start]), []byte("-")) {
		return configEditToken{}, false
	}

	lastIndex := last.Line - 1
	endColumn := configEditColumnOffset(d.lines[lastIndex], last.Column, false)
	if endColumn < 0 {
		return configEditToken{}, false
	}
	if endColumn == 0 {
		// A block scalar can end at the start of the next line.
		lastIndex--
	} else {
		tail := bytes.TrimSpace(d.lines[lastIndex][endColumn:])
		if len(tail) != 0 && tail[0] != '#' {
			return configEditToken{}, false
		}
	}
	if lastIndex < startIndex {
		return configEditToken{}, false
	}
	end := start
	for i := startIndex; i <= lastIndex; i++ {
		line, edit := d.lines[i], d.parsed.editLines[i]
		if allowNested && i == lastIndex && int(d.parsed.inspectorOccurrences[i]) == startToken.occurrence &&
			edit.offset == len(source) && len(line) == edit.indent && end == len(source) {
			// The include walker emits an empty line after a trailing LF.
			break
		}
		if int(d.parsed.inspectorOccurrences[i]) != startToken.occurrence || end != edit.offset ||
			edit.indent > len(line) || end+len(line)-edit.indent >= len(source) ||
			!bytes.Equal(line[edit.indent:], source[end:end+len(line)-edit.indent]) {
			return configEditToken{}, false
		}
		end += len(line) - edit.indent
		if source[end] != '\n' {
			return configEditToken{}, false
		}
		end++
	}
	var entry yaml.Node
	if yaml.Unmarshal(source[start:end], &entry) != nil || len(entry.Content) != 1 ||
		entry.Content[0].Kind != yaml.SequenceNode || len(entry.Content[0].Content) != 1 ||
		!sameInspectorYAMLNode(entry.Content[0].Content[0], node) {
		return configEditToken{}, false
	}
	token := configEditToken{startToken.occurrence, start, end}
	if d.entries == nil {
		d.entries = make(map[*yaml.Node]configEditToken)
	}
	d.entries[node] = token
	return token, true
}

func (d *configEditDocument) lastStructuralToken(node *yaml.Node, allowNested bool, allowKey func(string) bool, depth int, allowProfileReferences ...bool) (yaml.ScalarPosition, bool) {
	if depth > configInspectorMaxSyntaxDepth || node.Anchor != "" || node.HeadComment != "" ||
		node.FootComment != "" || node.Style&yaml.TaggedStyle != 0 {
		return yaml.ScalarPosition{}, false
	}
	if node.Style&yaml.FlowStyle != 0 {
		// The last-item removal emits an explicit empty collection. A
		// containing page or widget can still have a provable block boundary.
		if !allowNested || len(node.Content) != 0 || node.Line < 1 || node.Line > len(d.lines) {
			return yaml.ScalarPosition{}, false
		}
		literal := "[]"
		if node.Kind == yaml.MappingNode {
			literal = "{}"
		} else if node.Kind != yaml.SequenceNode {
			return yaml.ScalarPosition{}, false
		}
		line := d.lines[node.Line-1]
		column := configEditColumnOffset(line, node.Column, node.Line == 1 && bytes.HasPrefix(line, []byte("\xef\xbb\xbf")))
		if column < 0 || !bytes.HasPrefix(line[column:], []byte(literal)) {
			return yaml.ScalarPosition{}, false
		}
		return yaml.ScalarPosition{Line: node.Line, Column: node.Column + len(literal)}, true
	}
	switch node.Kind {
	case yaml.ScalarNode:
		span, ok := d.spans[node]
		reference := len(allowProfileReferences) != 0 && allowProfileReferences[0] && configEditProviderProfileReference.MatchString(node.Value)
		return span.End, ok && !span.Decorated && (allowNested || span.Start.Line == span.End.Line) &&
			(!strings.Contains(node.Value, "${") || reference)
	case yaml.MappingNode:
		if !directConfigEditorMapping(node) {
			return yaml.ScalarPosition{}, false
		}
		for i := 0; i < len(node.Content); i += 2 {
			if !allowKey(node.Content[i].Value) {
				return yaml.ScalarPosition{}, false
			}
		}
	case yaml.SequenceNode:
	default:
		return yaml.ScalarPosition{}, false
	}
	var end yaml.ScalarPosition
	for _, child := range node.Content {
		if !allowNested && child.Kind != yaml.ScalarNode {
			return yaml.ScalarPosition{}, false
		}
		position, ok := d.lastStructuralToken(child, allowNested, allowKey, depth+1, allowProfileReferences...)
		if !ok {
			return yaml.ScalarPosition{}, false
		}
		end = position
	}
	return end, end.Line != 0
}

// An explicit empty flow collection can be replaced with a block collection using the
// parser's opening delimiter position. Require the exact literal and keep
// its original line suffix so an inline comment stays with the parent key.
func (d *configEditDocument) emptyBlockCollection(key, collection *yaml.Node) (configEditToken, []byte, string, string, bool) {
	if key == nil || collection == nil || collection.Style != yaml.FlowStyle || collection.Anchor != "" || len(collection.Content) != 0 ||
		collection.Line < max(1, key.Line) || collection.Line > min(len(d.lines), key.Line+1) {
		return configEditToken{}, nil, "", "", false
	}
	literal := "[]"
	if collection.Kind == yaml.MappingNode {
		literal = "{}"
	} else if collection.Kind != yaml.SequenceNode {
		return configEditToken{}, nil, "", "", false
	}
	token, err := d.token(key)
	if err != nil {
		return configEditToken{}, nil, "", "", false
	}
	index := collection.Line - 1
	line, edit := d.lines[index], d.parsed.editLines[index]
	bom := index == 0 && bytes.HasPrefix(line, []byte("\xef\xbb\xbf"))
	column := configEditColumnOffset(line, collection.Column, bom)
	if column < edit.indent || !bytes.HasPrefix(line[column:], []byte(literal)) {
		return configEditToken{}, nil, "", "", false
	}
	tail := bytes.TrimSpace(line[column+2:])
	indent := token.start - edit.offset
	start, end := edit.offset+column-edit.indent, edit.offset+len(line)-edit.indent
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	if int(d.parsed.inspectorOccurrences[index]) != token.occurrence || start <= token.end ||
		end >= len(source) || !bytes.Equal(source[start:end], line[column:]) {
		return configEditToken{}, nil, "", "", false
	}
	if source[end] == '\r' {
		end++
	}
	if end >= len(source) || source[end] != '\n' {
		return configEditToken{}, nil, "", "", false
	}
	ending := "\n"
	if bytes.HasSuffix(source[start:end+1], []byte("\r\n")) {
		ending = "\r\n"
	}
	if collection.Line != key.Line {
		if len(tail) > 0 || len(bytes.TrimSpace(source[edit.offset:start])) > 0 {
			return configEditToken{}, nil, "", "", false
		}
		return configEditToken{token.occurrence, edit.offset, end + 1}, nil, string(source[edit.offset:start]), ending, true
	}
	if (len(tail) > 0 && tail[0] != '#') || !bytes.Equal(bytes.TrimSpace(source[token.end:start]), []byte(":")) ||
		len(bytes.Trim(source[edit.offset:token.start], " -")) != 0 {
		return configEditToken{}, nil, "", "", false
	}
	return configEditToken{token.occurrence, start, end + 1}, source[start+2 : end+1], strings.Repeat(" ", indent+2), ending, true
}

// Direct mappings on an editable path cannot be shared, merged, or dynamic.
func configEditMappingValue(owner *yaml.Node, name string) (*yaml.Node, *yaml.Node) {
	if owner == nil || owner.Kind != yaml.MappingNode || owner.Anchor != "" || owner.Style&yaml.TaggedStyle != 0 {
		return nil, nil
	}
	var key, value *yaml.Node
	seen := make(map[string]struct{}, len(owner.Content)/2)
	for i := 0; i+1 < len(owner.Content); i += 2 {
		candidate := owner.Content[i]
		if candidate.Kind != yaml.ScalarNode || candidate.ShortTag() != "!!str" ||
			candidate.Anchor != "" || candidate.Style&yaml.TaggedStyle != 0 || strings.Contains(candidate.Value, "${") {
			return nil, nil
		}
		if _, duplicate := seen[candidate.Value]; duplicate {
			return nil, nil
		}
		seen[candidate.Value] = struct{}{}
		if candidate.Value == name {
			key, value = candidate, owner.Content[i+1]
		}
	}
	return key, value
}

func (d *configEditDocument) explicitScalar(owner *yaml.Node, name string) (configEditToken, error) {
	key, value := configEditMappingValue(owner, name)
	keyToken, err := d.token(key)
	if err != nil {
		return configEditToken{}, err
	}
	valueToken, err := d.token(value)
	if err != nil || keyToken.occurrence != valueToken.occurrence {
		return configEditToken{}, errConfigEditSource
	}
	return valueToken, nil
}

func (d *configEditDocument) singlyOwned(occurrence int) bool {
	files := d.parsed.inspector.editFiles
	// An opaque dependency cannot be ruled out as another occurrence.
	if len(files) != len(d.parsed.inspector.occurrences) {
		return false
	}
	target, ok := files[occurrence]
	if !ok {
		return false
	}
	for id, source := range files {
		if id != occurrence && (source.path == target.path || os.SameFile(source.info, target.info)) {
			return false
		}
	}
	return true
}

func configEditColumnOffset(line []byte, column int, initialBOM bool) int {
	if column < 1 {
		return -1
	}
	offset := 0
	if initialBOM {
		offset = len("\xef\xbb\xbf")
	}
	for position := 1; position < column; position++ {
		if offset >= len(line) || line[offset] == '\r' {
			return -1
		}
		_, width := utf8.DecodeRune(line[offset:])
		offset += width
	}
	return offset
}

func sameConfigEditSourceIdentity(a, b configEditSource) bool {
	return a.info != nil && b.info != nil && os.SameFile(a.info, b.info)
}
