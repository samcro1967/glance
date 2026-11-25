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
	parsed *parsedYAMLConfig
	root   *yaml.Node
	spans  map[*yaml.Node]yaml.ScalarSpan
	lines  [][]byte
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
	span, ok := d.spans[node]
	if !ok || span.Decorated || span.Start.Line != span.End.Line ||
		span.Start.Line < 1 || span.Start.Line > len(d.lines) ||
		strings.Contains(node.Value, "${") {
		return configEditToken{}, errConfigEditSource
	}
	index := span.Start.Line - 1
	occurrence := int(d.parsed.inspectorOccurrences[index])
	if !d.singlyOwned(occurrence) {
		return configEditToken{}, errConfigEditSource
	}
	source := d.parsed.inspector.editFiles[occurrence]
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
