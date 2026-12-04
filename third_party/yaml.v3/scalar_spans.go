package yaml

import "fmt"

// ScalarPosition uses one-based line and character-column coordinates.
type ScalarPosition struct {
	Line, Column int
}

// ScalarSpan identifies the scanner's scalar token with an exclusive end.
// Decorated reports an anchor or explicit tag preceding the token.
type ScalarSpan struct {
	Start, End ScalarPosition
	Decorated  bool
}

// ParseScalarSpans parses a single YAML document with the normal v3 parser.
// The map is keyed by scalar nodes in the returned document. Synthesized
// scalars and alias reference nodes have no scalar span.
func ParseScalarSpans(data []byte) (doc *Node, spans map[*Node]ScalarSpan, err error) {
	defer handleErr(&err)
	p := newParser(data)
	defer p.destroy()
	p.scalarSpans = make(map[*Node]ScalarSpan)
	doc = p.parse()
	if doc == nil {
		return nil, nil, nil
	}
	if p.parse() != nil {
		return nil, nil, fmt.Errorf("yaml: expected a single document")
	}
	return doc, p.scalarSpans, nil
}
