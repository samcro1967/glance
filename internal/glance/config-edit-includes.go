package glance

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	configEditExtractInclude = "extract-include"
	configEditAttachInclude  = "attach-include"
	configEditInlineInclude  = "inline-include"
)

var configEditIncludeFilename = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}\.ya?ml$`)

func configEditIncludeAction(action string) bool {
	return action == configEditExtractInclude || action == configEditAttachInclude || action == configEditInlineInclude
}

func configEditIncludeNode(document *configEditDocument, baseline *config, tree *yaml.Node, selector configEditSelector) (*yaml.Node, configEditToken, bool) {
	if selector.scope == configEditDefinition && selector.page >= 0 && selector.page < len(baseline.Pages) {
		node := configEditOwner(document.root, []configEditStep{{key: "pages"}, {index: selector.page}})
		if token, ok := document.includeBlock(node, selector.structure); ok {
			return node, token, true
		}
		return nil, configEditToken{}, false
	}
	path, item, _ := selector.widgetLocation(baseline)
	if item == nil {
		return nil, configEditToken{}, false
	}
	path = configEditWidgetSourcePath(item, tree, path)
	if len(path) == 0 {
		return nil, configEditToken{}, false
	}
	node := configEditOwner(document.root, path)
	if len(selector.parts) == 1 {
		name := selector.parts[0].key
		var ok bool
		switch item.GetType() {
		case "html":
			ok = name == "source"
		case "custom-api":
			ok = name == "template" || name == "expanded-template"
		default:
			ok = false
		}
		if !ok {
			return nil, configEditToken{}, false
		}
		key, value := configEditMappingValue(node, name)
		token, ok := document.templateIncludeSpan(value)
		if !ok {
			token, ok = document.inlineTemplateEntry(key, value, selector.structure != configEditInlineInclude)
		}
		return value, token, ok
	}
	token, ok := document.includeBlock(node, selector.structure)
	return node, token, ok
}

func (d *configEditDocument) includeBlock(node *yaml.Node, action string) (configEditToken, bool) {
	if !directConfigEditorMapping(node) || len(node.Content) == 0 || node.Style != 0 {
		return configEditToken{}, false
	}
	return d.blockSequenceEntryWithOwnership(node, true, func(string) bool { return true }, action != configEditInlineInclude)
}

// Inline quoted templates can move as a complete mapping entry. This also
// covers templates originally created with the editor's quoted scalar codec.
func (d *configEditDocument) inlineTemplateEntry(key, value *yaml.Node, requireUnique bool) (configEditToken, bool) {
	if key == nil || value == nil || value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" || key.Line != value.Line {
		return configEditToken{}, false
	}
	first, firstErr := d.tokenInOccurrence(key, requireUnique)
	last, lastErr := d.tokenInOccurrence(value, requireUnique)
	if firstErr != nil || lastErr != nil || first.occurrence != last.occurrence || first.end >= last.start {
		return configEditToken{}, false
	}
	start := d.parsed.editLines[key.Line-1].offset
	raw := d.parsed.inspector.editFiles[first.occurrence].contents
	newline := bytes.IndexByte(raw[last.end:], '\n')
	if newline < 0 || len(bytes.Trim(raw[start:first.start], " ")) != 0 ||
		!bytes.Equal(bytes.TrimSpace(raw[first.end:last.start]), []byte{':'}) {
		return configEditToken{}, false
	}
	end := last.end + newline + 1
	tail := bytes.TrimSpace(raw[last.end:end])
	if len(tail) > 0 && tail[0] != '#' {
		return configEditToken{}, false
	}
	return configEditToken{first.occurrence, start, end}, true
}

// A template include replaces the indented body, keeping the block scalar
// header and its chomping and indentation indicators in the parent.
func (d *configEditDocument) templateIncludeSpan(node *yaml.Node) (configEditToken, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Style != yaml.LiteralStyle ||
		node.Anchor != "" || strings.Contains(node.Value, "${") {
		return configEditToken{}, false
	}
	span, ok := d.spans[node]
	if !ok || span.Decorated || span.End.Line <= span.Start.Line || node.Line >= len(d.lines) {
		return configEditToken{}, false
	}
	first := node.Line // Zero-based index of the first line after the header.
	last := span.End.Line - 1
	if span.End.Column == 1 {
		last--
	}
	if last < first || last >= len(d.lines) {
		return configEditToken{}, false
	}
	if !strings.HasSuffix(node.Value, "\n\n") {
		for last > first && len(bytes.TrimSpace(d.lines[last])) == 0 {
			last--
		}
	}
	id := int(d.parsed.inspectorOccurrences[first])
	source, ok := d.parsed.inspector.editFiles[id]
	if !ok {
		return configEditToken{}, false
	}
	start := d.parsed.editLines[first].offset
	end := start
	for i := first; i <= last; i++ {
		line, geometry := d.lines[i], d.parsed.editLines[i]
		if end == len(source.contents) &&
			(int(d.parsed.inspectorOccurrences[i]) != id || len(line) == geometry.indent) {
			for _, remaining := range d.lines[i : last+1] {
				if len(bytes.TrimSpace(remaining)) != 0 {
					return configEditToken{}, false
				}
			}
			break
		}
		if int(d.parsed.inspectorOccurrences[i]) != id || geometry.offset != end || geometry.indent > len(line) ||
			!bytes.HasPrefix(source.contents[end:], line[geometry.indent:]) {
			return configEditToken{}, false
		}
		length := bytes.IndexByte(source.contents[end:], '\n')
		if length < 0 || !bytes.Equal(bytes.TrimSuffix(source.contents[end:end+length], []byte{'\r'}), line[geometry.indent:]) {
			return configEditToken{}, false
		}
		end += length + 1
	}
	return configEditToken{id, start, end}, true
}

type configEditIncludePlan struct {
	token     configEditToken
	contents  []byte
	reference int
}

func describeConfigEditInclude(document *configEditDocument, baseline *config, tree *yaml.Node, selector configEditSelector) (configEditIncludePlan, error) {
	node, token, ok := configEditIncludeNode(document, baseline, tree, selector)
	if !ok {
		return configEditIncludePlan{}, errConfigEditSource
	}
	source := document.parsed.inspector.editFiles[token.occurrence]
	body := source.contents[token.start:token.end]
	if bytes.Contains(body, []byte("${")) {
		return configEditIncludePlan{}, errConfigEditSource
	}
	for _, line := range bytes.Split(body, []byte{'\n'}) {
		if configIncludePattern.Match(line) {
			return configEditIncludePlan{}, errConfigEditSource
		}
	}
	if selector.structure != configEditInlineInclude {
		if !document.singlyOwned(token.occurrence) ||
			token.occurrence > 1 && token.start == 0 && len(bytes.TrimSpace(source.contents[token.end:])) == 0 {
			return configEditIncludePlan{}, errConfigEditSource
		}
		return configEditIncludePlan{token: token, contents: body}, nil
	}

	// Inline only a complete leaf occurrence so neighboring items and other
	// references to the same physical file remain intact.
	if token.occurrence <= 1 || token.start != 0 ||
		len(bytes.TrimSpace(source.contents[token.end:])) != 0 {
		return configEditIncludePlan{}, errConfigEditSource
	}
	reference := document.parsed.inspector.occurrences[token.occurrence-1]
	parent, ok := document.parsed.inspector.editFiles[reference.Parent]
	if !ok || !document.singlyOwned(reference.Parent) || reference.Directive < 1 {
		return configEditIncludePlan{}, errConfigEditSource
	}
	lines := bytes.SplitAfter(parent.contents, []byte{'\n'})
	if reference.Directive > len(lines) {
		return configEditIncludePlan{}, errConfigEditSource
	}
	line := lines[reference.Directive-1]
	matches := configIncludePattern.FindSubmatch(bytes.TrimSuffix(line, []byte{'\n'}))
	if len(matches) != 3 || len(line) == 0 || line[len(line)-1] != '\n' ||
		!bytes.HasPrefix(line, append(bytes.Clone(matches[1]), '$')) && !bytes.HasPrefix(line, append(bytes.Clone(matches[1]), '!')) {
		return configEditIncludePlan{}, errConfigEditSource
	}
	offset := 0
	for _, before := range lines[:reference.Directive-1] {
		offset += len(before)
	}
	var inlined bytes.Buffer
	parts := bytes.Split(source.contents, []byte{'\n'})
	// The directive already has a line ending. Drop the synthetic final
	// blank line unless it contributes to a keep-chomped scalar.
	if !strings.HasSuffix(node.Value, "\n\n") && len(parts) > 1 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	for i, part := range parts {
		if i > 0 {
			inlined.WriteByte('\n')
		}
		inlined.Write(matches[1])
		if i == len(parts)-1 && bytes.HasSuffix(part, []byte{'\r'}) {
			part = bytes.TrimSuffix(part, []byte{'\r'})
		}
		inlined.Write(part)
	}
	if bytes.HasSuffix(line, []byte("\r\n")) {
		inlined.WriteByte('\r')
	}
	inlined.WriteByte('\n')
	return configEditIncludePlan{configEditToken{reference.Parent, offset, offset + len(line)}, inlined.Bytes(), token.occurrence}, nil
}

func buildConfigEditIncludeCandidate(document *configEditDocument, inputs *frozenConfigEditInputs, baseline *compiledConfigEdit, before *yaml.Node, operation configEditOperation) (*configEditCandidate, error) {
	selector := operation.selector
	if selector.dashboardCount(baseline.config) > 1 && !selector.allowShared {
		return nil, errConfigEditOperations
	}
	plan, err := describeConfigEditInclude(document, baseline.config, before, selector)
	if err != nil {
		return nil, err
	}
	parent := document.parsed.inspector.editFiles[plan.token.occurrence]
	var additional *configEditChange
	var dependency configEditSource
	if selector.structure == configEditInlineInclude {
		if operation.value != true {
			return nil, errConfigEditOperations
		}
		dependency = document.parsed.inspector.editFiles[plan.reference]
	} else {
		name, ok := operation.value.(string)
		if !ok || !configEditIncludeFilename.MatchString(name) {
			return nil, errConfigEditOperations
		}
		path := filepath.Join(filepath.Dir(parent.path), name)
		if path == parent.path || path == inputs.root.path {
			return nil, errConfigEditSource
		}
		ending := "\n"
		body := bytes.TrimSuffix(plan.contents, []byte{'\n'})
		if bytes.HasSuffix(body, []byte{'\r'}) {
			body = bytes.TrimSuffix(body, []byte{'\r'})
			ending = "\r\n"
		}
		indent := body[:len(body)-len(bytes.TrimLeft(body, " "))]
		var extracted bytes.Buffer
		for i, line := range bytes.Split(body, []byte{'\n'}) {
			if i > 0 {
				extracted.WriteByte('\n')
			}
			if len(bytes.TrimSpace(line)) != 0 && !bytes.HasPrefix(line, indent) {
				return nil, errConfigEditSource
			}
			extracted.Write(bytes.TrimPrefix(line, indent))
		}
		if selector.structure == configEditAttachInclude {
			dependency, err = readConfigEditIncludeDependency(filepath.Dir(inputs.root.path), path)
			if err != nil {
				return nil, err
			}
			if bytes.Contains(dependency.contents, []byte("${")) {
				return nil, errConfigEditSource
			}
			for _, line := range bytes.Split(dependency.contents, []byte{'\n'}) {
				if configIncludePattern.Match(line) {
					return nil, errConfigEditSource
				}
			}
		} else {
			extracted.WriteString(ending)
			additional, err = configEditCreateIncludeFile(inputs, baseline.config, parent.path, name, extracted.Bytes())
			if err != nil {
				return nil, err
			}
		}
		plan.contents = []byte(string(indent) + "$include: " + name + ending)
	}
	changes, err := document.spliceChanges([]configEditSplice{{plan.token, string(plan.contents), true}})
	if err != nil || len(changes) != 1 {
		return nil, errConfigEditSource
	}
	if additional != nil {
		changes = append([]configEditChange{*additional}, changes...)
	}
	if dependency.path != "" {
		if current, ok := inputs.files[dependency.path]; ok &&
			(!sameConfigEditSourceIdentity(current, dependency) || !bytes.Equal(current.contents, dependency.contents)) {
			return nil, errConfigEditConflict
		}
		inputs.dependencies = map[string]configEditSource{dependency.path: dependency}
	}
	compiled, err := inputs.compileSourceGraph(changes, true, true)
	if err != nil {
		return nil, err
	}
	tree, err := configEditSyntaxTree(compiled.expanded.Contents)
	digest := configEditSemanticDigest(before)
	raw, rawErr := configEditSyntaxTree(compiled.source.Contents)
	prior, priorErr := configEditSyntaxTree(document.parsed.Contents)
	if err != nil || rawErr != nil || priorErr != nil || configEditSemanticDigest(tree) != digest ||
		configEditSemanticDigest(raw) != configEditSemanticDigest(prior) {
		return nil, errConfigEditValidation
	}
	return &configEditCandidate{inputs: inputs, compiled: compiled, changes: changes, baseline: digest, graphEdit: true}, nil
}

// A typed sequence insertion produces a single new entry, optionally
// preceded by the verified list header. Keep that header in its source.
func configEditExtractCreatedEntry(post []byte, filename string) ([]byte, []byte, error) {
	var offset int
	for _, line := range bytes.SplitAfter(post, []byte{'\n'}) {
		trimmed := bytes.TrimLeft(line, " ")
		if bytes.HasPrefix(trimmed, []byte("- ")) {
			indent := line[:len(line)-len(trimmed)]
			ending := "\n"
			if bytes.HasSuffix(line, []byte("\r\n")) {
				ending = "\r\n"
			}
			var fragment bytes.Buffer
			for _, entryLine := range bytes.SplitAfter(post[offset:], []byte{'\n'}) {
				if len(entryLine) == 0 {
					continue
				}
				body, ok := bytes.CutPrefix(entryLine, indent)
				if !ok {
					return nil, nil, errConfigEditSource
				}
				fragment.Write(body)
			}
			reference := append(bytes.Clone(post[:offset]), indent...)
			reference = append(reference, "$include: "+filename+ending...)
			return reference, fragment.Bytes(), nil
		}
		offset += len(line)
	}
	return nil, nil, errConfigEditSource
}

func configEditCreateIncludeFile(inputs *frozenConfigEditInputs, c *config, parent, filename string, body []byte) (*configEditChange, error) {
	// Validate at the shared creation boundary as well as at the callers.
	if !filepath.IsLocal(filename) ||
		(!configEditIncludeFilename.MatchString(filename) &&
			(parent != inputs.root.path || !configEditRootPagePath(filename))) {
		return nil, errConfigEditSource
	}
	path := filepath.Join(filepath.Dir(parent), filename)
	relative, err := filepath.Rel(filepath.Dir(inputs.root.path), path)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return nil, errConfigEditSource
	}
	if _, exists := inputs.files[path]; exists {
		return nil, errConfigEditConflict
	}
	if !configEditIncludeCreationAllowed(c, filepath.Dir(inputs.root.path), path) {
		return nil, errConfigEditSource
	}
	return &configEditChange{configEditSource{path: path}, body}, nil
}

// An extracted file may contain private configuration. Keep it outside the
// browser asset tree, including an alternate path to the same asset root.
func configEditIncludeCreationAllowed(c *config, rootPath, path string) bool {
	if !filepath.IsAbs(rootPath) || filepath.Clean(rootPath) != rootPath ||
		!filepath.IsAbs(path) || filepath.Clean(path) != path || inspectorHasParentTraversal(path) {
		return false
	}
	destination, err := filepath.Rel(rootPath, path)
	if err != nil || !filepath.IsLocal(destination) || destination == "." {
		return false
	}
	assets := c.Server.AssetsPath
	if assets == "" {
		return true
	}
	absolute, err := filepath.Abs(assets)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(absolute, path)
	if err != nil || filepath.IsLocal(relative) {
		return false
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return false
	}
	// Inspect request-derived ancestors only through the trusted root.
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	for dir := filepath.Dir(destination); ; dir = filepath.Dir(dir) {
		parent, err := root.Stat(dir)
		if err != nil || !parent.IsDir() || os.SameFile(info, parent) {
			return false
		}
		if dir == "." {
			break
		}
	}
	// Assets may also alias an ancestor above the configuration root.
	// These paths are derived exclusively from the trusted root.
	for dir := rootPath; ; dir = filepath.Dir(dir) {
		parent, err := os.Stat(dir)
		if err != nil || os.SameFile(info, parent) {
			return false
		}
		if filepath.Dir(dir) == dir {
			return true
		}
	}
}
