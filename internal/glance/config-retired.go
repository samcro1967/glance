package glance

import (
	"bytes"
	"errors"
	"maps"
	"reflect"
	"slices"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// These are compatibility markers, not registered widgets or providers. Keep
// the list explicit so spelling mistakes and unrelated errors remain strict.
const retiredRedditType = "reddit"

var errRetiredRedditWidget = errors.New("the Reddit widget has been retired; remove its configuration")

// Filter out retired map entries before decoding their settings. In particular,
// a removed recipe must never enter the editor's active provider registry.
// Decode the raw map first to retain YAML key/merge validation, then decode all
// remaining values together using the normal typed decoder. The source tree is
// never modified (including anchors shared with other settings).
func decodeRetiredConfigMap[T any](node *yaml.Node, target *map[string]T, retired func(string, *yaml.Node) bool) error {
	var entries map[string]yaml.Node
	if err := node.Decode(&entries); err != nil {
		return err
	}
	removed := false
	for name, value := range entries {
		if retired(name, &value) {
			delete(entries, name)
			removed = true
		}
	}
	if !removed {
		return node.Decode(target)
	}
	filtered := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: node.Line, Column: node.Column}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		value := entries[name]
		filtered.Content = append(filtered.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name, Line: value.Line}, &value)
	}
	return filtered.Decode(target)
}

type widgetDefaultTypes map[string]widgetDefaultValues

func (types *widgetDefaultTypes) UnmarshalYAML(node *yaml.Node) error {
	return decodeRetiredConfigMap(node, (*map[string]widgetDefaultValues)(types), func(name string, _ *yaml.Node) bool {
		return name == retiredRedditType
	})
}

type configEditorProviderProfiles map[string]configEditorProviderProfile

func (profiles *configEditorProviderProfiles) UnmarshalYAML(node *yaml.Node) error {
	return decodeRetiredConfigMap(node, (*map[string]configEditorProviderProfile)(profiles), retiredRedditProfile)
}

func retiredRedditProfile(name string, value *yaml.Node) bool {
	var meta struct {
		Type string `yaml:"type"`
	}
	return configEditorNamedKey(name) && value.Decode(&meta) == nil && meta.Type == retiredRedditType
}

type retiredConfigSpan struct{ start, end int }

// Identify variable expressions in physically owned, retired scalar tokens.
// Use the same property scanner as validation and the existing YAML scanner's
// exact scalar spans, not indentation or textual key matching. Never exempt a
// shared anchor: its values may still be required by an active setting.
func retiredConfigVariableSpans(contents []byte) []retiredConfigSpan {
	if !bytes.Contains(contents, []byte("${")) ||
		!bytes.Contains(contents, []byte("playwright")) && !bytes.Contains(contents, []byte("reddit")) && !bytes.Contains(contents, []byte("proxy")) {
		return nil
	}
	if !utf8.Valid(contents) || bytes.ContainsAny(contents, "\u0085\u2028\u2029") ||
		bytes.Contains(bytes.ReplaceAll(contents, []byte("\r\n"), nil), []byte{'\r'}) {
		return nil
	}
	document, spans, err := yaml.ParseScalarSpans(contents)
	if err != nil || document == nil || len(document.Content) != 1 {
		return nil // ordinary variable validation still applies
	}
	retired := make(map[*yaml.Node]bool)
	scanner := configPropertyScanner{
		fields: make(map[reflect.Type]map[string]configPropertyField), active: make(map[*yaml.Node]bool), seen: make(map[string]bool),
		retired: func(node *yaml.Node) { retired[node] = true },
	}
	scanner.walk(document.Content[0], reflect.TypeFor[config](), "", "")
	if len(retired) == 0 {
		return nil
	}
	lines := bytes.Split(contents, []byte{'\n'})
	offsets := make([]int, len(lines))
	for i := 1; i < len(lines); i++ {
		offsets[i] = offsets[i-1] + len(lines[i-1]) + 1
	}
	position := func(pos yaml.ScalarPosition) int {
		i := pos.Line - 1
		if i < 0 || i >= len(lines) {
			return -1
		}
		column := configEditColumnOffset(lines[i], pos.Column, i == 0 && bytes.HasPrefix(lines[i], []byte("\xef\xbb\xbf")))
		if column < 0 || column > len(lines[i]) {
			return -1
		}
		return offsets[i] + column
	}
	// An anchor with no alias use is physically owned like any other node.
	// For referenced anchors, retain ordinary variable requirements even if
	// all currently visible aliases appear to belong to retired settings.
	referenced := make(map[*yaml.Node]bool)
	var collectAliases func(*yaml.Node)
	collectAliases = func(node *yaml.Node) {
		if node.Kind == yaml.AliasNode {
			referenced[node.Alias] = true
		}
		for _, child := range node.Content {
			collectAliases(child)
		}
	}
	collectAliases(document)
	var result []retiredConfigSpan
	var walk func(*yaml.Node, bool, bool)
	walk = func(node *yaml.Node, ignored, shared bool) {
		ignored = ignored || retired[node]
		shared = shared || referenced[node]
		if ignored && !shared {
			if span, ok := spans[node]; ok && !span.Decorated {
				start, end := position(span.Start), position(span.End)
				if start >= 0 && end > start && end <= len(contents) && bytes.Contains(contents[start:end], []byte("${")) {
					result = append(result, retiredConfigSpan{start, end})
				}
			}
		}
		// Content is the physical tree, deliberately not Alias targets.
		for _, child := range node.Content {
			walk(child, ignored, shared)
		}
	}
	walk(document, false, false)
	slices.SortFunc(result, func(a, b retiredConfigSpan) int { return a.start - b.start })
	return result
}

func retiredConfigSpanContains(spans []retiredConfigSpan, start, end int) bool {
	// The scalar tokens are non-overlapping and ordered by source position.
	i, _ := slices.BinarySearchFunc(spans, start, func(span retiredConfigSpan, position int) int {
		if span.end <= position {
			return -1
		}
		if span.start > position {
			return 1
		}
		return 0
	})
	return i < len(spans) && spans[i].start <= start && end <= spans[i].end
}
