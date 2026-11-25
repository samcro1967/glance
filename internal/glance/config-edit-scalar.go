package glance

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"
)

const configEditMaxOperations = 16

var errConfigEditOperations = errors.New("configuration edit operations are invalid")

var configEditPageWidths = [...]string{"default", "slim", "wide"}

// A selector is server-owned. Browser submissions will resolve opaque handles
// to these positions in the accepted configuration.
type configEditSelector struct {
	page, column int
	region       string
	widgets      []int
	property     string
}

type configEditOperation struct {
	selector configEditSelector
	value    any
}

type configEditStep struct {
	key   string
	index int
}

type configEditCandidate struct {
	inputs    *frozenConfigEditInputs
	compiled  *compiledConfigEdit
	target    configEditSource
	post      []byte
	baseline  [sha256.Size]byte
	persisted configEditSource
}

func (selector configEditSelector) resolve(c *config) ([]configEditStep, string, any, bool) {
	if selector.page < 0 || selector.page >= len(c.Pages) || len(selector.widgets) > configInspectorMaxDepth {
		return nil, "", false, false
	}
	page := &c.Pages[selector.page]
	memberships := 0
	for _, slugs := range c.Dashboards.Items() {
		if slices.Contains(slugs, page.Slug) {
			memberships++
		}
	}
	if memberships > 1 {
		return nil, "", false, false
	}
	path := []configEditStep{{key: "pages"}, {index: selector.page}}
	if selector.region == "" && len(selector.widgets) == 0 {
		if selector.property == "width" {
			width := page.Width
			if width == "" {
				width = "default"
			}
			return path, "width", width, true
		}
		return path, "center-vertically", page.CenterVertically, true
	}
	var list widgets
	switch selector.region {
	case "head-widgets":
		list = page.HeadWidgets
	case "bottom-widgets":
		list = page.BottomWidgets
	case "widgets":
		if selector.column < 0 || selector.column >= len(page.Columns) {
			return nil, "", false, false
		}
		list = page.Columns[selector.column].Widgets
		path = append(path, configEditStep{key: "columns"}, configEditStep{index: selector.column})
	default:
		return nil, "", false, false
	}
	path = append(path, configEditStep{key: selector.region})
	for i, index := range selector.widgets {
		if index < 0 || index >= len(list) {
			return nil, "", false, false
		}
		item := list[index]
		path = append(path, configEditStep{index: index})
		if i == len(selector.widgets)-1 {
			clock, ok := item.(*clockWidget)
			if !ok {
				return nil, "", false, false
			}
			return path, "hide-header", clock.HideHeader, true
		}
		switch parent := item.(type) {
		case *groupWidget:
			// A group's immediate children always suppress their headers.
			if i == len(selector.widgets)-2 {
				return nil, "", false, false
			}
			list = parent.childWidgets()
		case *stackWidget:
			list = parent.childWidgets()
		case *splitColumnWidget:
			list = parent.childWidgets()
		default:
			return nil, "", false, false
		}
		path = append(path, configEditStep{key: "widgets"})
	}
	return nil, "", false, false
}

func configEditOwner(root *yaml.Node, path []configEditStep) *yaml.Node {
	for _, step := range path {
		if root == nil {
			return nil
		}
		if step.key != "" {
			_, root = configEditMappingValue(root, step.key)
			continue
		}
		if root.Kind != yaml.SequenceNode || root.Anchor != "" || root.Style&yaml.TaggedStyle != 0 ||
			step.index < 0 || step.index >= len(root.Content) {
			return nil
		}
		root = root.Content[step.index]
	}
	return root
}

func configEditScalarNode(node *yaml.Node, want any) bool {
	if node == nil || node.Kind != yaml.ScalarNode || node.Style != 0 || node.Anchor != "" {
		return false
	}
	switch want := want.(type) {
	case bool:
		var value bool
		return node.ShortTag() == "!!bool" && node.Decode(&value) == nil && value == want
	case string:
		return node.ShortTag() == "!!str" && node.Value == want
	default:
		return false
	}
}

func describeConfigEdit(document *configEditDocument, baseline *compiledConfigEdit, beforeTree *yaml.Node, selector configEditSelector) (configEditToken, *yaml.Node, any, string, error) {
	path, field, value, ok := selector.resolve(baseline.config)
	if !ok {
		return configEditToken{}, nil, false, "", errConfigEditOperations
	}
	owner := configEditOwner(document.root, path)
	_, raw := configEditMappingValue(owner, field)
	_, expanded := configEditMappingValue(configEditOwner(beforeTree, path), field)
	if !configEditScalarNode(raw, value) || !configEditScalarNode(expanded, value) {
		return configEditToken{}, nil, false, "", errConfigEditSource
	}
	if field == "hide-header" {
		_, kind := configEditMappingValue(owner, "type")
		if kind == nil || !inspectorScalarCandidate(kind) || kind.Anchor != "" || kind.Value != "clock" {
			return configEditToken{}, nil, false, "", errConfigEditSource
		}
	}
	token, err := document.explicitScalar(owner, field)
	if err != nil {
		return configEditToken{}, nil, false, "", err
	}
	left, leftOK := document.parsed.sourceLocation(raw.Line)
	right, rightOK := baseline.expanded.sourceLocation(expanded.Line)
	if !leftOK || !rightOK || left != right {
		return configEditToken{}, nil, false, "", errConfigEditSource
	}
	return token, expanded, value, field, nil
}

func buildConfigEditCandidate(document *configEditDocument, operations []configEditOperation) (*configEditCandidate, error) {
	if len(operations) == 0 || len(operations) > configEditMaxOperations {
		return nil, errConfigEditOperations
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		return nil, err
	}
	baseline, err := inputs.compile("", nil)
	if err != nil {
		return nil, err
	}
	beforeTree, err := configEditSyntaxTree(baseline.expanded.Contents)
	if err != nil {
		return nil, err
	}
	type splice struct {
		token   configEditToken
		text    string
		changed bool
	}
	splices := make([]splice, 0, len(operations))
	edited := make(map[*yaml.Node]any, len(operations))
	for _, operation := range operations {
		token, expanded, value, field, err := describeConfigEdit(document, baseline, beforeTree, operation.selector)
		if err != nil {
			return nil, err
		}
		if _, duplicate := edited[expanded]; duplicate {
			return nil, errConfigEditOperations
		}
		var text string
		switch requested := operation.value.(type) {
		case bool:
			if field == "width" {
				return nil, errConfigEditOperations
			}
			text = strconv.FormatBool(requested)
		case string:
			if field != "width" || !slices.Contains(configEditPageWidths[:], requested) {
				return nil, errConfigEditOperations
			}
			text = requested
		default:
			return nil, errConfigEditOperations
		}
		edited[expanded] = operation.value
		splices = append(splices, splice{token, text, value != operation.value})
	}
	slices.SortFunc(splices, func(a, b splice) int { return cmp.Compare(a.token.start, b.token.start) })
	source := document.parsed.inspector.editFiles[splices[0].token.occurrence]
	cursor, changes := 0, 0
	post := make([]byte, 0, len(source.contents))
	for _, edit := range splices {
		if edit.token.occurrence != splices[0].token.occurrence || edit.token.start < cursor {
			return nil, errConfigEditOperations
		}
		post = append(post, source.contents[cursor:edit.token.start]...)
		if edit.changed {
			post = append(post, edit.text...)
			changes++
		} else {
			post = append(post, source.contents[edit.token.start:edit.token.end]...)
		}
		cursor = edit.token.end
	}
	baselineDigest := configEditSemanticDigest(beforeTree)
	if changes == 0 {
		return &configEditCandidate{inputs: inputs, target: source, baseline: baselineDigest}, nil
	}
	post = append(post, source.contents[cursor:]...)
	candidate, err := inputs.compile(source.path, post)
	if err != nil {
		return nil, err
	}
	afterTree, err := configEditSyntaxTree(candidate.expanded.Contents)
	if err != nil || !sameConfigEditSyntax(beforeTree, afterTree, edited) {
		return nil, errConfigEditValidation
	}
	for _, operation := range operations {
		_, _, value, ok := operation.selector.resolve(candidate.config)
		if !ok || value != operation.value {
			return nil, errConfigEditValidation
		}
	}
	return &configEditCandidate{inputs: inputs, compiled: candidate, target: source, post: post, baseline: baselineDigest}, nil
}

// Match both the source revision and the effective accepted tree. A change
// to a referenced secret or variable can change the latter without a source
// edit. A source-only refresh can update the former without changing YAML.
func (candidate *configEditCandidate) matchesAccepted(app *application, revision string) bool {
	state := app.configInspector.Load()
	return state != nil && revision != "" && state.Revision == revision && !state.Rejected && !state.Unavailable &&
		state.digest != "" && state.digest == hex.EncodeToString(candidate.inputs.original.inspector.hash.Sum(nil)) &&
		candidate.baseline == app.Config.editSemanticDigest
}

func configEditSemanticDigest(root *yaml.Node) [sha256.Size]byte {
	digest := sha256.New()
	var number [8]byte
	writeNumber := func(value int) {
		binary.LittleEndian.PutUint64(number[:], uint64(value))
		_, _ = digest.Write(number[:])
	}
	writeString := func(value string) {
		writeNumber(len(value))
		_, _ = digest.Write([]byte(value))
	}
	var walk func(*yaml.Node)
	walk = func(node *yaml.Node) {
		writeNumber(int(node.Kind))
		writeNumber(int(node.Style))
		writeString(node.Tag)
		writeString(node.Value)
		writeString(node.Anchor)
		writeNumber(len(node.Content))
		for _, child := range node.Content {
			walk(child)
		}
	}
	walk(root)
	return [sha256.Size]byte(digest.Sum(nil))
}

func configEditSyntaxTree(contents []byte) (*yaml.Node, error) {
	var document yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	if err := decoder.Decode(&document); err != nil || len(document.Content) != 1 {
		return nil, errConfigEditValidation
	}
	var trailing yaml.Node
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errConfigEditValidation
	}
	return document.Content[0], nil
}

func sameConfigEditSyntax(before, after *yaml.Node, edited map[*yaml.Node]any) bool {
	if before.Kind != after.Kind || before.Style != after.Style || before.Tag != after.Tag ||
		before.Anchor != after.Anchor || len(before.Content) != len(after.Content) {
		return false
	}
	if expected, ok := edited[before]; ok {
		return configEditScalarNode(after, expected)
	}
	if before.Value != after.Value {
		return false
	}
	for i := range before.Content {
		if !sameConfigEditSyntax(before.Content[i], after.Content[i], edited) {
			return false
		}
	}
	return true
}
