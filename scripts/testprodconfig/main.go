// Command testprodconfig applies the isolated test configuration overlay.
// yaml.v3 supplies the structure and source positions. Only byte edits planned
// against those positions are written, and the result is checked before use.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

type request struct {
	Source               string
	Overlay              string
	HTTPS                bool
	Proxied              bool
	FrontendDiagnostics  bool
	ResourceProxyOrigins []string
	AllowReplacements    bool
}

type document struct {
	text    string
	lines   []string
	offsets []int
	root    *yaml.Node
	newline string
}

type edit struct {
	start, end int
	text       string
}

// Match the Glance include syntax from internal/glance/config.go. Includes
// remain unexpanded. Treat the legacy !include spelling as a regular YAML key
// for analysis only, and quote the path so YAML treats it as opaque text.
var include = regexp.MustCompile("(?m)^(([ \\t]*)(?:-[ \\t]*)?)[!\\x24]include:[ \\t]*(.+)$")
var errEmptyDocument = errors.New("expected a YAML mapping document")

func parse(input string) (document, error) {
	doc := document{text: input, newline: "\n"}
	if strings.ContainsAny(input, "\u0085\u2028\u2029") || strings.Contains(strings.ReplaceAll(input, "\r\n", ""), "\r") {
		return doc, errors.New("expected LF or CRLF YAML line endings")
	}
	if strings.Contains(input, "\r\n") {
		doc.newline = "\r\n"
	}
	doc.lines = strings.SplitAfter(input, "\n")
	doc.offsets = make([]int, len(doc.lines)+1)
	for i, line := range doc.lines {
		doc.offsets[i+1] = doc.offsets[i] + len(line)
	}
	analysis := include.ReplaceAllStringFunc(input, func(line string) string {
		parts := include.FindStringSubmatch(line)
		return parts[1] + "$include: " + strconv.Quote(strings.TrimSpace(parts[3]))
	})
	decoder := yaml.NewDecoder(strings.NewReader(analysis))
	var tree, extra yaml.Node
	if err := decoder.Decode(&tree); err != nil {
		if err == io.EOF {
			return doc, errEmptyDocument
		}
		return doc, errors.New("expected a single YAML mapping document")
	}
	if err := decoder.Decode(&extra); err != io.EOF {
		return doc, errors.New("expected exactly one YAML document")
	}
	if len(tree.Content) != 1 || tree.Content[0].Kind != yaml.MappingNode {
		return doc, errors.New("expected a YAML root mapping")
	}
	doc.root = tree.Content[0]
	return doc, nil
}

func (d document) directive(key *yaml.Node) bool {
	return key.Value == "$include" && key.Line > 0 && key.Line <= len(d.lines) &&
		include.MatchString(strings.TrimRight(d.lines[key.Line-1], "\r\n"))
}

func validate(d document, node *yaml.Node, overlay bool) error {
	if overlay && (node.Anchor != "" || node.Kind == yaml.AliasNode || node.Style&yaml.TaggedStyle != 0) {
		return fmt.Errorf("unsupported overlay anchor, alias, or tag at line %d", node.Line)
	}
	if node.Kind == yaml.MappingNode {
		seen := make(map[string]bool)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			// Glance expands a directive before YAML decoding. Outside an
			// edited mapping, repeated directives can legitimately coexist.
			if d.directive(key) {
				continue
			}
			var value any
			if key.Kind != yaml.ScalarNode || key.Decode(&value) != nil {
				return fmt.Errorf("unsupported mapping key at line %d", key.Line)
			}
			token := fmt.Sprintf("%s:%#v", key.ShortTag(), value)
			if seen[token] {
				return fmt.Errorf("duplicate mapping key at line %d", key.Line)
			}
			seen[token] = true
			if overlay && node != d.root && key.Value == replaceMetadata {
				return fmt.Errorf("test-replace must be a top-level overlay property at line %d", key.Line)
			}
			if overlay && (!ordinaryKey(key) || key.Value == "$include") {
				return fmt.Errorf("unsupported overlay mapping key at line %d", key.Line)
			}
		}
	}
	for _, child := range node.Content {
		if err := validate(d, child, overlay); err != nil {
			return err
		}
	}
	return nil
}

func ordinaryKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.ShortTag() == "!!str" &&
		key.Anchor == "" && key.Style&yaml.TaggedStyle == 0 &&
		!strings.ContainsAny(key.Value, "\r\n") && !strings.Contains(key.Value, "\x24{")
}

func (d document) mergeable(node *yaml.Node, limit int) error {
	if node.Kind != yaml.MappingNode || node.Anchor != "" ||
		node.Style&(yaml.FlowStyle|yaml.TaggedStyle) != 0 || len(node.Content) == 0 {
		return fmt.Errorf("expected an existing nonempty block mapping at line %d", node.Line)
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if !ordinaryKey(key) || d.directive(key) || key.Value == "$include" {
			return fmt.Errorf("ambiguous mapping ownership at line %d", key.Line)
		}
	}
	// Glance drops the "-" when expanding a directive in a list. An
	// indentless list include can add keys to this mapping even when the
	// unexpanded YAML parser places the directive inside a sequence item.
	first := node.Content[0]
	begin, err := d.keyStart(first)
	if err != nil {
		return err
	}
	if limit < begin || limit > len(d.text) {
		return errors.New("ambiguous mapping boundaries")
	}
	for _, match := range include.FindAllStringSubmatch(d.text[begin:limit], -1) {
		if len(match[2]) < first.Column || strings.Contains(match[2], "\t") {
			return fmt.Errorf("include may supply keys within mapping at line %d", first.Line)
		}
	}
	return nil
}

func (d document) memberEnd(node *yaml.Node, index, limit int) int {
	if index+2 < len(node.Content) {
		return d.offsets[node.Content[index+2].Line-1]
	}
	return limit
}

func member(node *yaml.Node, name string) int {
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].ShortTag() == "!!str" && node.Content[i].Value == name {
			return i
		}
	}
	return -1
}

// keyStart accepts only keys starting on a line of their own. Parser columns
// establish the location; checking the preceding bytes prevents editing an
// inline mapping or explicit key by treating it as a standalone entry.
func (d document) keyStart(key *yaml.Node) (int, error) {
	if key.Line < 1 || key.Line > len(d.lines) || key.Column < 1 {
		return 0, errors.New("YAML key has no usable source position")
	}
	line := strings.TrimPrefix(d.lines[key.Line-1], "\ufeff")
	indent := len(line) - len(strings.TrimLeft(line, " "))
	if key.Column != indent+1 || strings.HasPrefix(line[indent:], "? ") {
		return 0, fmt.Errorf("expected a standalone block key at line %d", key.Line)
	}
	return d.offsets[key.Line-1] + len(d.lines[key.Line-1]) - len(line), nil
}

func (d document) entryStart(key *yaml.Node) (int, error) {
	start, err := d.keyStart(key)
	if err != nil || key.HeadComment == "" {
		return start, err
	}
	comments := strings.Split(key.HeadComment, "\n")
	line := key.Line - 1 - len(comments)
	if line >= 0 {
		for i, comment := range comments {
			if strings.TrimSpace(d.lines[line+i]) != comment {
				return start, nil
			}
		}
		return d.offsets[line], nil
	}
	return start, nil
}

func same(a, b *yaml.Node) bool {
	if a.Kind != b.Kind || a.ShortTag() != b.ShortTag() || a.Value != b.Value ||
		a.Anchor != b.Anchor || len(a.Content) != len(b.Content) {
		return false
	}
	for i, child := range a.Content {
		if !same(child, b.Content[i]) {
			return false
		}
	}
	return true
}

func (d document) checked(edits []edit) (string, error) {
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start == edits[j].start {
			return edits[i].end < edits[j].end // Insertions precede replacement at a shared boundary.
		}
		return edits[i].start < edits[j].start
	})
	var out strings.Builder
	cursor := 0
	for _, e := range edits {
		if e.start < cursor || e.end < e.start || e.end > len(d.text) {
			return "", errors.New("overlapping source edits")
		}
		out.WriteString(d.text[cursor:e.start])
		out.WriteString(e.text)
		cursor = e.end
	}
	out.WriteString(d.text[cursor:])
	candidate := out.String()
	parsed, err := parse(candidate)
	if err != nil || !same(d.root, parsed.root) {
		return "", errors.New("prepared configuration failed semantic verification")
	}
	return candidate, nil
}

const replaceMetadata = "test-replace"

// Only these complete test-owned properties can replace the corresponding
// baseline values. The proxy enablement and other managed settings stay
// outside the allowlist.
var replaceable = map[string]yaml.Kind{
	"server.config-inspector.editor": yaml.MappingNode,
	"server.trusted-proxies":         yaml.SequenceNode,
	"auth.config-inspector":          yaml.MappingNode,
	"auth.config-inspector-writers":  yaml.MappingNode,
	"auth.guest":                     yaml.MappingNode,
}

// Keep trailing separators and same-level or outer comments in place. A
// deeper comment may belong to the old value or be literal scalar content.
func (d document) propertyEnd(key *yaml.Node, limit int) int {
	start := d.offsets[key.Line-1]
	for limit > start {
		lineStart := strings.LastIndexByte(strings.TrimSuffix(d.text[:limit], "\n"), '\n') + 1
		if lineStart <= start {
			break
		}
		line := d.text[lineStart:limit]
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if trimmed != "" && !(indent < key.Column && strings.HasPrefix(trimmed, "#")) &&
			!(indent == 0 && (trimmed == "..." || strings.HasPrefix(trimmed, "... #"))) {
			break
		}
		limit = lineStart
	}
	return limit
}

func checkReplacementValue(node *yaml.Node) error {
	if node.Anchor != "" || node.Kind == yaml.AliasNode || node.Style&yaml.TaggedStyle != 0 {
		return fmt.Errorf("unsupported replacement anchor, alias, or tag at line %d", node.Line)
	}
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if !ordinaryKey(key) || key.Value == "$include" || key.Value == "<<" {
				return fmt.Errorf("ambiguous replacement ownership at line %d", key.Line)
			}
		}
	}
	for _, child := range node.Content {
		if err := checkReplacementValue(child); err != nil {
			return err
		}
	}
	return nil
}

// Resolve declarations against actual YAML nodes, so literal keys containing
// dots cannot impersonate a nested property.
func (d document) replacementKey(path string) (*yaml.Node, error) {
	parent, limit := d.root, len(d.text)
	parts := strings.Split(path, ".")
	for depth, part := range parts {
		if err := d.mergeable(parent, limit); err != nil {
			return nil, err
		}
		index := member(parent, part)
		if index < 0 {
			return nil, fmt.Errorf("test-replace requires an overlay value for %s", path)
		}
		key, value := parent.Content[index], parent.Content[index+1]
		if _, err := d.keyStart(key); err != nil {
			return nil, err
		}
		limit = d.memberEnd(parent, index, limit)
		if depth == len(parts)-1 {
			if value.Kind != replaceable[path] {
				return nil, fmt.Errorf("test-replace has the wrong value type for %s", path)
			}
			if err := checkReplacementValue(value); err != nil {
				return nil, err
			}
			return key, nil
		}
		parent = value
	}
	return nil, errors.New("invalid test-replace path")
}

func (d document) takeReplacements(allowed bool) (document, map[*yaml.Node]bool, error) {
	i := member(d.root, replaceMetadata)
	if i < 0 {
		return d, nil, nil
	}
	if !allowed {
		return d, nil, errors.New("test-replace requires isolated editor configuration preparation")
	}
	key, value := d.root.Content[i], d.root.Content[i+1]
	if value.Kind != yaml.SequenceNode || len(value.Content) == 0 {
		return d, nil, errors.New("test-replace must contain a nonempty sequence of property paths")
	}
	seen := make(map[string]bool)
	for _, item := range value.Content {
		if !ordinaryKey(item) || replaceable[item.Value] == 0 {
			return d, nil, fmt.Errorf("unsupported test-replace path at line %d", item.Line)
		}
		if seen[item.Value] {
			return d, nil, fmt.Errorf("duplicate test-replace path at line %d", item.Line)
		}
		seen[item.Value] = true
	}
	start, err := d.keyStart(key)
	if err != nil {
		return d, nil, err
	}
	end := d.propertyEnd(key, d.memberEnd(d.root, i, len(d.text)))
	d.root.Content = append(d.root.Content[:i], d.root.Content[i+2:]...)
	if len(d.root.Content) == 0 {
		return d, nil, errors.New("test-replace requires replacement values in the overlay")
	}
	cleaned, err := d.checked([]edit{{start, end, ""}})
	if err != nil {
		return d, nil, err
	}
	d, err = parse(cleaned)
	if err != nil {
		return d, nil, err
	}
	if index := member(d.root, "server"); index >= 0 {
		server := d.root.Content[index+1]
		if server.Kind == yaml.MappingNode {
			for _, property := range []string{"https", "proxied", "frontend-diagnostics"} {
				if member(server, property) >= 0 {
					return d, nil, fmt.Errorf("test-replace overlay must inherit managed server.%s", property)
				}
			}
		}
	}
	keys := make(map[*yaml.Node]bool)
	for _, item := range value.Content {
		key, err := d.replacementKey(item.Value)
		if err != nil {
			return d, nil, err
		}
		keys[key] = true
	}
	return d, keys, nil
}

func replaceProperty(base document, target *yaml.Node, index, limit int, overlay document, key, value *yaml.Node, end int) (edit, error) {
	oldKey := target.Content[index]
	var change edit
	if oldKey.Column != key.Column {
		return change, fmt.Errorf("replacement indentation differs from target at line %d", key.Line)
	}
	if err := checkReplacementValue(target.Content[index+1]); err != nil {
		return change, err
	}
	start, err := base.keyStart(oldKey)
	if err != nil {
		return change, err
	}
	from, err := overlay.keyStart(key)
	if err != nil {
		return change, err
	}
	text := overlay.text[from:overlay.propertyEnd(key, end)]
	to := base.propertyEnd(oldKey, base.memberEnd(target, index, limit))
	if to < len(base.text) && !strings.HasSuffix(text, "\n") {
		text += base.newline
	}
	target.Content[index+1] = value
	return edit{start, to, text}, nil
}

func additions(base document, target *yaml.Node, targetEnd int, overlay document, extra *yaml.Node, extraEnd int, replacements map[*yaml.Node]bool, changes *[]edit) error {
	if err := base.mergeable(target, targetEnd); err != nil {
		return err
	}
	if err := overlay.mergeable(extra, extraEnd); err != nil {
		return err
	}
	offset, err := base.entryStart(target.Content[0])
	if err != nil {
		return err
	}
	var text strings.Builder
	var added []*yaml.Node
	for i := 0; i < len(extra.Content); i += 2 {
		key, value := extra.Content[i], extra.Content[i+1]
		start, err := overlay.entryStart(key)
		if err != nil {
			return err
		}
		end := extraEnd
		if i+2 < len(extra.Content) {
			end, err = overlay.entryStart(extra.Content[i+2])
			if err != nil {
				return err
			}
		}
		if end <= start {
			return fmt.Errorf("ambiguous overlay entry boundaries at line %d", key.Line)
		}
		if existing := member(target, key.Value); existing >= 0 {
			if replacements[key] {
				change, err := replaceProperty(base, target, existing, targetEnd, overlay, key, value, end)
				if err != nil {
					return err
				}
				*changes = append(*changes, change)
				continue
			}
			if value.Kind != yaml.MappingNode || target.Content[existing+1].Kind != yaml.MappingNode {
				return fmt.Errorf("overlay conflicts with an existing property at line %d", key.Line)
			}
			existingEnd := base.memberEnd(target, existing, targetEnd)
			if err := additions(base, target.Content[existing+1], existingEnd, overlay, value, end, replacements, changes); err != nil {
				return err
			}
			continue
		}
		if key.Column != target.Content[0].Column {
			return fmt.Errorf("overlay indentation differs from target mapping at line %d", key.Line)
		}
		part := overlay.text[start:end]
		text.WriteString(part)
		if !strings.HasSuffix(part, "\n") {
			text.WriteString(base.newline)
		}
		added = append(added, key, value)
	}
	if len(added) > 0 {
		*changes = append(*changes, edit{offset, offset, text.String()})
		target.Content = append(added, target.Content...)
	}
	return nil
}

func lineSlot(doc document, key, value *yaml.Node) (int, int, error) {
	if value.Kind != yaml.ScalarNode || value.Line != key.Line || value.Anchor != "" ||
		value.Style&(yaml.TaggedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return 0, 0, fmt.Errorf("expected a standalone server scalar at line %d", key.Line)
	}
	line := strings.TrimRight(doc.lines[key.Line-1], "\r\n")
	index := 0
	for col := 1; col < value.Column && index < len(line); col++ {
		_, width := utf8.DecodeRuneInString(line[index:])
		index += width
	}
	end := len(line)
	commentText := value.LineComment
	if commentText == "" {
		commentText = key.LineComment
	}
	if commentText != "" {
		comment := strings.LastIndex(line, commentText)
		if comment < index {
			return 0, 0, fmt.Errorf("ambiguous server scalar boundary at line %d", key.Line)
		}
		end = comment
	}
	end = len(strings.TrimRight(line[:end], " \t"))
	if end < index {
		index = end
	}
	offset := doc.offsets[key.Line-1]
	return offset + index, offset + end, nil
}

func overrides(base document, req request) (string, error) {
	if err := base.mergeable(base.root, len(base.text)); err != nil {
		return "", err
	}
	i := member(base.root, "server")
	if i < 0 {
		return "", errors.New("expected exactly one top-level server mapping")
	}
	key, server := base.root.Content[i], base.root.Content[i+1]
	empty := server.Kind == yaml.ScalarNode && server.ShortTag() == "!!null" &&
		server.Value == "" && server.Anchor == "" && server.Line == key.Line
	column := key.Column + 2
	_, err := base.keyStart(key)
	if err != nil {
		return "", err
	}
	var insert int
	if empty {
		insert = base.offsets[key.Line]
	} else {
		if err := base.mergeable(server, base.memberEnd(base.root, i, len(base.text))); err != nil {
			return "", err
		}
		column = server.Content[0].Column
		insert, err = base.keyStart(server.Content[0])
		if err != nil {
			return "", err
		}
	}

	prefix := strings.Repeat(" ", column-1)
	newline := base.newline
	var updates []edit
	var newProperties strings.Builder
	for _, setting := range []struct {
		key     string
		enabled bool
	}{
		{"https", req.HTTPS},
		{"proxied", req.Proxied},
		{"frontend-diagnostics", req.FrontendDiagnostics},
	} {
		value := strconv.FormatBool(setting.enabled)
		if j := member(server, setting.key); j >= 0 {
			existing := server.Content[j+1]
			if existing.ShortTag() == "!!bool" && existing.Value == value && existing.Anchor == "" {
				continue
			}
			begin, end, err := lineSlot(base, server.Content[j], existing)
			if err != nil {
				return "", err
			}
			replacement := value
			if existing.ShortTag() == "!!null" && existing.Value == "" {
				replacement = " " + value
			}
			updates = append(updates, edit{begin, end, replacement})
			server.Content[j+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: value}
		} else if setting.enabled {
			newProperties.WriteString(prefix + setting.key + ": true" + newline)
		}
	}
	if len(req.ResourceProxyOrigins) > 0 {
		if member(server, "resource-proxy") >= 0 {
			return "", errors.New("production config already contains server resource-proxy")
		}
		newProperties.WriteString(prefix + "resource-proxy:" + newline + prefix + "  allowed-origins:" + newline)
		for _, origin := range req.ResourceProxyOrigins {
			text := strconv.Quote(origin)
			if (strings.HasPrefix(origin, "http://") || strings.HasPrefix(origin, "https://")) &&
				!strings.ContainsAny(origin, " \t\r\n") && !strings.HasSuffix(origin, ":") {
				text = origin
			}
			newProperties.WriteString(prefix + "    - " + text + newline)
		}
	}
	if newFields := newProperties.String(); newFields != "" {
		added, err := parse(newFields)
		if err != nil {
			// The generated mapping is indented as a standalone document.
			return "", errors.New("could not construct server overrides")
		}
		if empty {
			*server = *added.root
			if insert > 0 && base.text[insert-1] != '\n' {
				newFields = newline + newFields
			}
		} else {
			server.Content = append(added.root.Content, server.Content...)
		}
		updates = append(updates, edit{insert, insert, newFields})
	}
	return base.checked(updates)
}

// isolatedRecovery keeps editor recovery inside the private test mount.
func isolatedRecovery(input string) (string, error) {
	base, err := parse(input)
	if err != nil {
		return "", err
	}
	parent, limit := base.root, len(base.text)
	for _, name := range []string{"server", "config-inspector", "editor"} {
		if parent.Kind != yaml.MappingNode {
			return input, nil
		}
		i := member(parent, name)
		if i < 0 {
			return input, nil
		}
		if err := base.mergeable(parent, limit); err != nil {
			return "", err
		}
		limit = base.memberEnd(parent, i, limit)
		parent = parent.Content[i+1]
	}
	if parent.Kind != yaml.MappingNode {
		return input, nil
	}
	i := member(parent, "recovery-directory")
	if i < 0 {
		return input, nil
	}
	if err := base.mergeable(parent, limit); err != nil {
		return "", err
	}
	const recovery = "/app/config-editor-recovery"
	value := parent.Content[i+1]
	if value.ShortTag() == "!!str" && value.Value == recovery && value.Anchor == "" {
		return input, nil
	}
	begin, end, err := lineSlot(base, parent.Content[i], value)
	if err != nil {
		return "", err
	}
	replacement := recovery
	if value.ShortTag() == "!!null" && value.Value == "" {
		replacement = " " + recovery
	}
	parent.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: recovery}
	return base.checked([]edit{{begin, end, replacement}})
}

func prepare(req request) (string, error) {
	base, err := parse(req.Source)
	if err != nil {
		return "", fmt.Errorf("source: %w", err)
	}
	if err := validate(base, base.root, false); err != nil {
		return "", fmt.Errorf("source: %w", err)
	}
	if member(base.root, replaceMetadata) >= 0 {
		return "", errors.New("test-replace is reserved for the private test overlay")
	}
	result, err := overrides(base, req)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(req.Overlay) == "" {
		return isolatedRecovery(result)
	}
	extra, err := parse(req.Overlay)
	if errors.Is(err, errEmptyDocument) {
		return isolatedRecovery(result)
	}
	if err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	if err := validate(extra, extra.root, true); err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	extra, replacements, err := extra.takeReplacements(req.AllowReplacements)
	if err != nil {
		return "", fmt.Errorf("overlay: %w", err)
	}
	base, err = parse(result)
	if err != nil {
		return "", err
	}
	var changes []edit
	if err := additions(base, base.root, len(base.text), extra, extra.root, len(extra.text), replacements, &changes); err != nil {
		return "", err
	}
	result, err = base.checked(changes)
	if err != nil {
		return "", err
	}
	return isolatedRecovery(result)
}

func main() {
	var req request
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		fmt.Fprintln(os.Stderr, "invalid test configuration preparation request")
		os.Exit(1)
	}
	result, err := prepare(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err := io.WriteString(os.Stdout, result); err != nil {
		fmt.Fprintln(os.Stderr, "could not write the prepared test configuration")
		os.Exit(1)
	}
}
