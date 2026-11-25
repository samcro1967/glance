package yaml

import (
	"bytes"
	"reflect"
	"testing"
	"unicode/utf8"
)

// fixtureOffset translates scanner coordinates for these UTF-8 fixtures only.
// Any production source map must additionally prove include/variable ownership.
func fixtureOffset(t *testing.T, source []byte, position ScalarPosition) int {
	t.Helper()
	if position.Line < 1 || position.Column < 1 || !utf8.Valid(source) {
		t.Fatalf("invalid fixture coordinate: %+v", position)
	}
	offset := 0
	if bytes.HasPrefix(source, []byte{0xef, 0xbb, 0xbf}) {
		offset = 3
	}
	for line := 1; line < position.Line; line++ {
		next := bytes.IndexByte(source[offset:], '\n')
		if next < 0 {
			t.Fatalf("line outside fixture: %+v", position)
		}
		offset += next + 1
	}
	for col := 1; col < position.Column; col++ {
		if offset >= len(source) || source[offset] == '\n' || source[offset] == '\r' {
			t.Fatalf("column outside fixture: %+v", position)
		}
		_, width := utf8.DecodeRune(source[offset:])
		offset += width
	}
	return offset
}

func TestScalarSpans(t *testing.T) {
	fixtures := []struct {
		name, yaml string
		withSpan   []string
		decorated  []string
	}{
		{"BOM CRLF Unicode flow EOF", "\ufeffflow: {café: true, 😀: false}\r\nlast: true", []string{"flow", "café", "true", "😀", "false", "last", "true"}, nil},
		{"block comments quoting", "plain: false   # keep\nquoted: 'O''Brien'\ndouble: \"a\\nb\"\n", []string{"plain", "false", "quoted", "'O''Brien'", "double", "\"a\\nb\""}, nil},
		{"explicit tag anchor alias empty", "tagged: !!bool true\nwrapped: &a false\nref: *a\nempty:\nquoted-empty: ''\n", []string{"tagged", "true", "wrapped", "false", "ref", "empty", "quoted-empty", "''"}, []string{"true", "false"}},
		{"nested widget scalars", "pages:\n  - name: Café\n    center-vertically: false\n    columns:\n      - widgets:\n          - type: clock\n            hide-header: true # keep\n", []string{"pages", "name", "Café", "center-vertically", "false", "columns", "widgets", "type", "clock", "hide-header", "true"}, nil},
	}
	for _, f := range fixtures {
		t.Run(f.name, func(t *testing.T) {
			source := []byte(f.yaml)
			parsed, spans, err := ParseScalarSpans(source)
			if err != nil {
				t.Fatal(err)
			}
			var upstream Node
			if err := Unmarshal(source, &upstream); err != nil || !reflect.DeepEqual(parsed, &upstream) {
				t.Fatalf("parser node parity failed: %v", err)
			}
			var got, decorated []string
			var collect func(*Node)
			collect = func(node *Node) {
				if span, found := spans[node]; found {
					start := fixtureOffset(t, source, span.Start)
					end := fixtureOffset(t, source, span.End)
					if start >= end {
						t.Fatalf("empty token range for %q", node.Value)
					}
					raw := string(source[start:end])
					got = append(got, raw)
					if span.Decorated {
						decorated = append(decorated, raw)
					}
				}
				for _, child := range node.Content {
					collect(child)
				}
			}
			collect(parsed)
			if !reflect.DeepEqual(got, f.withSpan) || !reflect.DeepEqual(decorated, f.decorated) {
				t.Fatalf("raw tokens = %q, decorated = %q", got, decorated)
			}
		})
	}
}

func TestScalarSpansSplice(t *testing.T) {
	const prefix = "\ufeff# déjà vu\r\n{café: 😀, center-vertically: "
	const suffix = ", trailing: 'keep'} # same\r\n"
	before := []byte(prefix + "false" + suffix)
	doc, spans, err := ParseScalarSpans(before)
	if err != nil {
		t.Fatal(err)
	}
	value := doc.Content[0].Content[3]
	span, found := spans[value]
	if !found || value.ShortTag() != "!!bool" || value.Value != "false" || span.Decorated {
		t.Fatal("missing expected boolean span")
	}
	start, end := fixtureOffset(t, before, span.Start), fixtureOffset(t, before, span.End)
	after := append(append(append([]byte(nil), before[:start]...), "true"...), before[end:]...)
	if !bytes.Equal(after, []byte(prefix+"true"+suffix)) {
		t.Fatal("unrelated bytes changed")
	}
	var result map[string]interface{}
	if err := Unmarshal(after, &result); err != nil || result["center-vertically"] != true {
		t.Fatalf("canonical boolean decode failed: %v", err)
	}
}

func TestScalarSpansRejections(t *testing.T) {
	for _, source := range []string{"value: [\n", "---\nfirst: true\n---\nsecond: false\n"} {
		if _, _, err := ParseScalarSpans([]byte(source)); err == nil {
			t.Fatal("invalid or multiple-document input was accepted")
		}
	}
}
