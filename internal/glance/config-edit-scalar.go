package glance

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

func configEditEqual(left, right any) bool {
	if a, ok := left.(json.Number); ok {
		b, ok := right.(json.Number)
		if !ok {
			return false
		}
		l, lerr := a.Float64()
		r, rerr := b.Float64()
		return lerr == nil && rerr == nil && l == r
	}
	return left == right
}

const configEditMaxOperations = 16

var errConfigEditOperations = errors.New("configuration edit operations are invalid")

// A selector is server-owned. Browser submissions will resolve opaque handles
// to these positions in the accepted configuration.
type configEditSelector struct {
	page, column   int
	region         string
	widgets        []int
	property       string
	parts          []configEditStep
	scope          string
	allowShared    bool
	structure      string
	collection     bool
	dashboard      string
	dashboardID    int
	privilege      configEditorPrivilege
	profileOptions []string
}

type configEditOperation struct {
	selector configEditSelector
	value    any
}

type configEditStep struct {
	key   string
	index int
	label string
}

func (selector configEditSelector) propertyName() string {
	var name strings.Builder
	for _, step := range selector.parts {
		if step.key == "" {
			name.WriteByte('[')
			name.WriteString(strconv.Itoa(step.index + 1))
			name.WriteByte(']')
		} else {
			if name.Len() > 0 {
				name.WriteByte('.')
			}
			if step.label != "" {
				name.WriteString(step.label)
			} else {
				name.WriteString(step.key)
			}
		}
	}
	if name.Len() > 0 && selector.property != "" {
		name.WriteByte('.')
	}
	name.WriteString(selector.property)
	return name.String()
}

type configEditCandidate struct {
	inputs         *frozenConfigEditInputs
	compiled       *compiledConfigEdit
	target         configEditSource
	post           []byte
	baseline       [sha256.Size]byte
	persisted      configEditSource
	graphEdit      bool
	changes        []configEditChange // Journaled batches and include graph changes.
	persistedFiles map[string]configEditSource
	privilege      configEditorPrivilege
}

func (selector configEditSelector) resolve(c *config) ([]configEditStep, string, configEditorScalar, bool) {
	if selector.stylesheetProfile() {
		return selector.resolveStylesheetProfile(c)
	}
	if selector.scope == configEditorGlobalScope {
		if len(selector.parts) == 0 || !configEditorGlobalProperty(selector.parts[0].key) {
			return nil, "", configEditorScalar{}, false
		}
		if selector.parts[0].key == "footer-micro-widgets" && (len(selector.parts) != 1 || selector.property != "max-per-side") {
			return nil, "", configEditorScalar{}, false
		}
		if selector.parts[0].key == "widget-defaults" && !configEditorDefaultFieldAllowed(selector.parts[1:], selector.property) {
			return nil, "", configEditorScalar{}, false
		}
		scalar, ok := readConfigEditorScalar(configEditorReflectOwner(reflect.ValueOf(c), selector.parts), selector.property)
		return selector.parts, selector.property, scalar, ok
	}
	if selector.scope != configEditorFooterScope {
		if selector.page < 0 || selector.page >= len(c.Pages) {
			return nil, "", configEditorScalar{}, false
		}
		page := &c.Pages[selector.page]
		path := []configEditStep{{key: "pages"}, {index: selector.page}}
		if selector.scope == configEditorColumnScope {
			if selector.column < 0 || selector.column >= len(page.Columns) {
				return nil, "", configEditorScalar{}, false
			}
			column := reflect.ValueOf(&page.Columns[selector.column])
			scalar, ok := readConfigEditorScalar(configEditorReflectOwner(column, selector.parts), selector.property)
			path = append(path, configEditStep{key: "columns"}, configEditStep{index: selector.column})
			return append(path, selector.parts...), selector.property, scalar, ok
		}
		if selector.region == "" && len(selector.widgets) == 0 {
			key := selector.property
			if key == "" {
				key = "center-vertically"
			}
			scalar, ok := readConfigEditorScalar(configEditorReflectOwner(reflect.ValueOf(page), selector.parts), key)
			return append(path, selector.parts...), key, scalar, ok
		}
	}
	path, item, forcedHeader := selector.widgetLocation(c)
	if item == nil {
		return nil, "", configEditorScalar{}, false
	}
	if astronomy, ok := item.(*astronomyWidget); ok && selector.collection && selector.property == "" &&
		len(selector.parts) == 2 && selector.parts[0].key == "sections" && selector.parts[1].key == "" {
		index := selector.parts[1].index
		if index < 0 || index >= len(astronomy.Sections) {
			return nil, "", configEditorScalar{}, false
		}
		return append(path, selector.parts...), "", configEditorScalar{kind: "text",
			value: astronomy.Sections[index], options: astronomySectionNames, required: true}, true
	}
	key := selector.property
	if key == "" {
		key = "hide-header"
	}
	if forcedHeader && key == "hide-header" {
		return nil, "", configEditorScalar{}, false
	}
	scalar, ok := readConfigEditorScalar(configEditorReflectOwner(reflect.ValueOf(item), selector.parts), key)
	return append(path, selector.parts...), key, scalar, ok
}

func (selector configEditSelector) widgetLocation(c *config) ([]configEditStep, widget, bool) {
	if len(selector.widgets) > configInspectorMaxDepth {
		return nil, nil, false
	}
	path, list := selector.widgetRegion(c)
	if path == nil {
		return nil, nil, false
	}
	forcedHeader := false
	for i, index := range selector.widgets {
		if index < 0 || index >= len(list) {
			return nil, nil, false
		}
		item := list[index]
		path = append(path, configEditStep{index: index})
		if i == len(selector.widgets)-1 {
			return path, item, forcedHeader
		}
		if _, grouped := item.(*groupWidget); grouped && i == len(selector.widgets)-2 {
			forcedHeader = true
		}
		container, ok := item.(widgetContainer)
		if !ok {
			return nil, nil, false
		}
		list = container.childWidgets()
		path = append(path, configEditStep{key: "widgets"})
	}
	return nil, nil, false
}

func (selector configEditSelector) widgetRegion(c *config) ([]configEditStep, widgets) {
	var list widgets
	var path []configEditStep
	if selector.scope == configEditorFooterScope {
		path = []configEditStep{{key: "footer-micro-widgets"}}
		switch selector.region {
		case "left":
			list = c.FooterMicroWidgets.Left.asWidgets()
		case "right":
			list = c.FooterMicroWidgets.Right.asWidgets()
		default:
			return nil, nil
		}
	} else {
		if selector.page < 0 || selector.page >= len(c.Pages) {
			return nil, nil
		}
		page := &c.Pages[selector.page]
		path = []configEditStep{{key: "pages"}, {index: selector.page}}
		switch selector.region {
		case "head-widgets":
			list = page.HeadWidgets
		case "bottom-widgets":
			list = page.BottomWidgets
		case "widgets":
			if selector.column < 0 || selector.column >= len(page.Columns) {
				return nil, nil
			}
			list = page.Columns[selector.column].Widgets
			path = append(path, configEditStep{key: "columns"}, configEditStep{index: selector.column})
		default:
			return nil, nil
		}
	}
	return append(path, configEditStep{key: selector.region}), list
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

func configEditWidgetSourceMatches(item widget, node *yaml.Node) bool {
	if _, micro := item.(microWidget); !micro {
		return true
	}
	// The micro-widget decoder sorts by position. The runtime index alone
	// cannot prove that it matches this YAML entry.
	base, ok := widgetBaseOf(item)
	return ok && node != nil && base.configLine == node.Line
}

func configEditWidgetSourceIndex(item widget, sequence *yaml.Node) int {
	if sequence == nil || sequence.Kind != yaml.SequenceNode {
		return -1
	}
	index := -1
	for i, node := range sequence.Content {
		if configEditWidgetSourceMatches(item, node) {
			if index >= 0 {
				return -1
			}
			index = i
		}
	}
	return index
}

func configEditWidgetSourcePath(item widget, tree *yaml.Node, path []configEditStep) []configEditStep {
	if _, micro := item.(microWidget); !micro {
		return path
	}
	if len(path) == 0 {
		return nil
	}
	parent := path[:len(path)-1]
	index := configEditWidgetSourceIndex(item, configEditOwner(tree, parent))
	if index < 0 {
		return nil
	}
	return append(slices.Clone(parent), configEditStep{index: index})
}

func configEditScalarNode(node *yaml.Node, want any) bool {
	if expected, ok := want.(configEditTemplateValue); ok {
		return node != nil && node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" &&
			node.Anchor == "" && node.Style&yaml.TaggedStyle == 0 &&
			strings.TrimRight(node.Value, "\n") == string(expected)
	}
	if node == nil || node.Kind != yaml.ScalarNode || node.Style & ^(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle) != 0 || node.Anchor != "" {
		return false
	}
	switch want := want.(type) {
	case configEditTypedValue:
		if text, ok := want.value.(string); ok {
			// Docker's canonical string map accepts YAML boolean literals too.
			if node.ShortTag() != "!!str" && !(want.kind == "docker-label-flag" && node.ShortTag() == "!!bool") {
				return false
			}
			raw, rawOK := configEditorText(want.kind, node.Value)
			expect, expectOK := configEditorText(want.kind, text)
			return rawOK && expectOK && raw == expect
		}
		return configEditScalarNode(node, want.value)
	case bool:
		var value bool
		return node.ShortTag() == "!!bool" && node.Decode(&value) == nil && value == want
	case string:
		return node.ShortTag() == "!!str" && node.Value == want
	case json.Number:
		switch node.ShortTag() {
		case "!!int":
			var value int64
			return node.Decode(&value) == nil && configEditEqual(json.Number(strconv.FormatInt(value, 10)), want)
		case "!!float":
			var value float64
			number, err := want.Float64()
			return err == nil && node.Decode(&value) == nil && value == number
		}
	}
	return false
}

type configEditTypedValue struct {
	kind  string
	value any
}

func (selector configEditSelector) dashboardCount(c *config) int {
	if selector.dashboard != "" {
		return 1
	}
	if selector.scope == configEditRootFileScope && selector.structure != configEditRootFileRetarget {
		return 0
	}
	count := 0
	if selector.scope == configEditorGlobalScope || selector.scope == configEditorFooterScope {
		for range c.Dashboards.Items() {
			count++
		}
		return count
	}
	slug := c.Pages[selector.page].Slug
	for _, slugs := range c.Dashboards.Items() {
		if slices.Contains(slugs, slug) {
			count++
		}
	}
	return count
}

func describeConfigEdit(document *configEditDocument, baseline *compiledConfigEdit, beforeTree *yaml.Node, selector configEditSelector) (configEditProperty, error) {
	path, field, scalar, ok := selector.resolve(baseline.config)
	if !ok {
		return configEditProperty{}, errConfigEditOperations
	}
	var widgetKind string
	if selector.region != "" {
		widgetPath := path[:len(path)-len(selector.parts)]
		_, item, _ := selector.widgetLocation(baseline.config)
		if configEditIsolatedProvider(item) && (len(selector.parts) != 0 ||
			!slices.Contains([]string{"title", "title-url", "icon", "hide-header", "css-class", "same-tab", "position"}, field)) {
			return configEditProperty{}, errConfigEditSource
		}
		widgetPath = configEditWidgetSourcePath(item, beforeTree, widgetPath)
		if len(widgetPath) == 0 {
			return configEditProperty{}, errConfigEditSource
		}
		path = append(slices.Clone(widgetPath), selector.parts...)
		_, kind := configEditMappingValue(configEditOwner(document.root, widgetPath), "type")
		_, expandedKind := configEditMappingValue(configEditOwner(beforeTree, widgetPath), "type")
		if kind == nil || expandedKind == nil || !inspectorScalarCandidate(kind) || kind.Anchor != "" ||
			kind.Value != expandedKind.Value || kind.ShortTag() != "!!str" {
			return configEditProperty{}, errConfigEditSource
		}
		widgetKind = kind.Value
	}
	owner := configEditOwner(document.root, path)
	expandedOwner := configEditOwner(beforeTree, path)
	if field == "" && selector.collection {
		if !configEditScalarNode(owner, scalar.value) || !configEditScalarNode(expandedOwner, scalar.value) ||
			!sameInspectorYAMLNode(owner, expandedOwner) {
			return configEditProperty{}, errConfigEditSource
		}
		listPath := path[:len(path)-1]
		list, expandedList := configEditOwner(document.root, listPath), configEditOwner(beforeTree, listPath)
		if list == nil || expandedList == nil || list.Kind != yaml.SequenceNode || list.Anchor != "" ||
			!sameInspectorYAMLNode(list, expandedList) {
			return configEditProperty{}, errConfigEditSource
		}
		token, err := document.token(owner)
		if err != nil {
			return configEditProperty{}, err
		}
		left, leftOK := document.parsed.sourceLocation(owner.Line)
		right, rightOK := baseline.expanded.sourceLocation(expandedOwner.Line)
		if !leftOK || !rightOK || left != right {
			return configEditProperty{}, errConfigEditSource
		}
		return configEditProperty{token: token, owner: expandedList, node: expandedOwner,
			field: selector.propertyName(), scalar: scalar}, nil
	}
	if !configEditScalarContextProven(document, baseline, owner, expandedOwner, scalar.semantic) {
		return configEditProperty{}, errConfigEditSource
	}
	if widgetKind == "custom-api" && len(selector.parts) == 0 && field == "body-type" {
		_, body := configEditMappingValue(expandedOwner, "body")
		_, redirects := configEditMappingValue(expandedOwner, "follow-redirects")
		// Approved requests persist redirect denial. Preserve the encoding
		// of a payload in these definitions unless the whole recipe is replaced.
		if body != nil && configEditScalarNode(redirects, false) {
			return configEditProperty{}, errConfigEditSource
		}
	}
	if widgetKind == "reddit" && len(selector.parts) == 1 && selector.parts[0].key == "proxy" && field == "timeout" &&
		!configEditRedditProxyMapping(document, baseline, beforeTree, path, owner, expandedOwner) {
		return configEditProperty{}, errConfigEditSource
	}
	if owner == nil || expandedOwner == nil {
		if property, ok := document.missingMapping(path, beforeTree, field, scalar); ok {
			return property, nil
		}
		return configEditProperty{}, errConfigEditSource
	}
	// A failed mapping lookup is not evidence of absence (e.g. a merge).
	if !directConfigEditorMapping(owner) || !directConfigEditorMapping(expandedOwner) {
		return configEditProperty{}, errConfigEditSource
	}
	_, raw := configEditMappingValue(owner, field)
	_, expanded := configEditMappingValue(expandedOwner, field)
	property := configEditProperty{owner: expandedOwner, node: expanded, field: field, scalar: scalar}
	if raw == nil && expanded == nil {
		// Defaults can contain substituted values. Only project an omitted
		// widget value when its explicit default inputs are absent.
		if widgetKind != "" && len(selector.parts) == 0 &&
			!configEditorDefaultProven(document.root, beforeTree, widgetKind, field, configEditTypedValue{scalar.kind, scalar.value}) {
			return configEditProperty{}, errConfigEditSource
		}
		// Initialized widgets can derive navigation URLs or icons from other
		// inputs (including private settings). An omitted value is editable as
		// an override, but its effective text is not safe to disclose here.
		if scalar.kind == "url" || scalar.kind == "icon" {
			property.scalar.value = nil
		}
		if len(path) > 0 && owner.Style == yaml.FlowStyle && len(owner.Content) == 0 &&
			sameInspectorYAMLNode(owner, expandedOwner) && configEditExistingNamedEntry(baseline.config, selector) {
			parent := configEditOwner(document.root, path[:len(path)-1])
			key, _ := configEditMappingValue(parent, path[len(path)-1].key)
			token, suffix, indent, ending, ok := document.emptyBlockCollection(key, owner)
			if !ok {
				return configEditProperty{}, errConfigEditSource
			}
			property.token, property.insertion, property.lineEnding = token, indent, ending
			property.namedMapTransition, property.insertPrefix = true, string(suffix)
			return property, nil
		}
		token, indent, ending, ok := document.mappingInsert(owner, expandedOwner)
		if !ok {
			token, indent, ending, ok = document.mappingInsertBefore(owner, expandedOwner)
		}
		if !ok {
			return configEditProperty{}, errConfigEditSource
		}
		property.token, property.insertion, property.lineEnding = token, indent, ending
		return property, nil
	}
	want := configEditTypedValue{scalar.kind, scalar.value}
	if !configEditScalarNode(raw, want) || !configEditScalarNode(expanded, want) {
		return configEditProperty{}, errConfigEditSource
	}
	token, err := document.explicitScalar(owner, field)
	if err != nil {
		return configEditProperty{}, err
	}
	left, leftOK := document.parsed.sourceLocation(raw.Line)
	right, rightOK := baseline.expanded.sourceLocation(expanded.Line)
	if !leftOK || !rightOK || left != right {
		return configEditProperty{}, errConfigEditSource
	}
	property.token = token
	if scalar.required {
		return property, nil
	}
	property.removal = document.mappingRemove(owner, field, token)
	if property.removal.occurrence == 0 && len(owner.Content) == 2 && len(expandedOwner.Content) == 2 {
		if len(path) > 0 && configEditExistingNamedEntry(baseline.config, selector) {
			parent := configEditOwner(document.root, path[:len(path)-1])
			key, _ := configEditMappingValue(parent, path[len(path)-1].key)
			whole, ok := document.namedSettingsEntryBounds(key, owner)
			first, err := document.token(owner.Content[0])
			if ok && err == nil && first.occurrence == token.occurrence && whole.occurrence == token.occurrence &&
				first.start >= whole.start && first.end < token.start && token.end < whole.end {
				source := document.parsed.inspector.editFiles[token.occurrence].contents
				// The round trip from a standalone empty mapping needs
				// an uncommented delimiter line.
				if len(bytes.TrimSpace(source[token.end:whole.end])) == 0 {
					property.removal = configEditToken{occurrence: token.occurrence, start: first.start, end: token.end}
					property.namedMapTransition = true
				}
			}
			return property, nil
		}
		// A scalar reset must not implicitly remove a named entry. Derive the
		// boundary from the same declared map semantics used for discovery.
		minimum := 0
		for i := 1; i < len(selector.parts); i++ {
			if _, _, ok := configEditNamedSettingsOwner(baseline.config, selector, selector.parts[:i]); ok {
				minimum = len(path) - len(selector.parts) + i + 1
			}
		}
		document.describeBranchReset(path, beforeTree, &property, minimum)
	}
	return property, nil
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
	if slices.ContainsFunc(operations, func(operation configEditOperation) bool { return operation.selector.stylesheetProfile() }) {
		operations = slices.Clone(operations)
		for i, operation := range operations {
			if !operation.selector.stylesheetProfile() {
				continue
			}
			if id, ok := operation.value.(string); ok && !slices.Contains(operation.selector.profileOptions, id) {
				return nil, errConfigEditOperations
			}
			value, allowed := configEditorStylesheetProfileValue(document, baseline.config, beforeTree, operation.value)
			if !allowed {
				return nil, errConfigEditOperations
			}
			operations[i].value = value
		}
	}
	if operations[0].selector.structure != "" {
		if len(operations) != 1 {
			return nil, errConfigEditOperations
		}
		if operations[0].selector.structure == configEditTemplate {
			return buildConfigEditTemplateCandidate(document, inputs, baseline, beforeTree, operations[0])
		}
		if operations[0].selector.scope == configEditRootFileScope {
			return buildConfigEditRootPageCandidate(document, inputs, baseline, beforeTree, operations[0])
		}
		if configEditIncludeAction(operations[0].selector.structure) {
			return buildConfigEditIncludeCandidate(document, inputs, baseline, beforeTree, operations[0])
		}
		return buildConfigEditSequenceCandidate(document, inputs, baseline, beforeTree, operations[0])
	}
	splices := make([]configEditSplice, 0, len(operations))
	edited := make(map[*yaml.Node]any, len(operations))
	mappings := make(configEditMappingChanges)
	seen := make(map[*yaml.Node]map[string]bool)
	type insertionGroup struct {
		property configEditProperty
		tree     configEditInsertedMapping
	}
	// Preserve the original order of insertion groups at a common offset.
	var groups []*insertionGroup
	grouped := make(map[*yaml.Node]map[string]*insertionGroup)
	changedLines := false
	for _, operation := range operations {
		property, err := describeConfigEdit(document, baseline, beforeTree, operation.selector)
		if err != nil {
			return nil, err
		}
		if operation.selector.dashboardCount(baseline.config) > 1 && !operation.selector.allowShared {
			return nil, errConfigEditOperations
		}
		fields := seen[property.owner]
		if fields == nil {
			fields = make(map[string]bool)
			seen[property.owner] = fields
		}
		identity := property.field
		if len(property.missing) != 0 {
			identity += "." + strings.Join(property.missing, ".")
		}
		if fields[identity] {
			return nil, errConfigEditOperations
		}
		fields[identity] = true
		if _, reset := operation.value.(configEditReset); reset {
			if property.namedMapTransition && property.node != nil {
				edited[property.owner] = configEditEmptyMapping{}
				splices = append(splices, configEditSplice{property.removal, "{}", true})
				continue
			}
			owner, field := property.owner, property.field
			if property.resetOwner != nil {
				owner, field = property.resetOwner, property.resetField
			}
			if property.removal.occurrence == 0 || !mappings.add(owner, field, operation.value) {
				return nil, errConfigEditOperations
			}
			splices = append(splices, configEditSplice{property.removal, "", true})
			continue
		}
		var style yaml.Style
		if property.node != nil {
			style = property.node.Style
		}
		text, valid := property.scalar.encode(operation.value, style)
		if !valid {
			return nil, errConfigEditOperations
		}
		if property.node == nil {
			if property.namedMapTransition {
				if _, exists := edited[property.owner]; exists {
					return nil, errConfigEditOperations
				}
				edited[property.owner] = configEditInsertedMapping{
					property.field: configEditInsertedScalar{configEditTypedValue{property.scalar.kind, operation.value}, text},
				}
				text = property.insertPrefix + property.insertion + configEditMappingKeyText(property.field) + ": " + text + property.lineEnding
				splices = append(splices, configEditSplice{property.token, text, true})
				changedLines = true
				continue
			}
			if len(property.missing) != 0 {
				byKey := grouped[property.owner]
				if byKey == nil {
					byKey = make(map[string]*insertionGroup)
					grouped[property.owner] = byKey
				}
				group := byKey[property.field]
				if group == nil {
					group = &insertionGroup{property: property, tree: make(configEditInsertedMapping)}
					if !mappings.add(property.owner, property.field, group.tree) {
						return nil, errConfigEditOperations
					}
					byKey[property.field] = group
					groups = append(groups, group)
				}
				if !group.tree.insert(property.missing, configEditInsertedScalar{configEditTypedValue{property.scalar.kind, operation.value}, text}) {
					return nil, errConfigEditOperations
				}
				continue
			}
			if !mappings.add(property.owner, property.field, configEditTypedValue{property.scalar.kind, operation.value}) {
				return nil, errConfigEditOperations
			}
			text = property.insertion + configEditMappingKeyText(property.field) + ": " + text + property.lineEnding
			splices = append(splices, configEditSplice{property.token, text, true})
			continue
		}
		edited[property.node] = configEditTypedValue{property.scalar.kind, operation.value}
		splices = append(splices, configEditSplice{property.token, text, !configEditEqual(property.scalar.value, operation.value)})
	}
	for _, group := range groups {
		property := group.property
		text := property.insertion + configEditMappingKeyText(property.field) + ":" + property.lineEnding + group.tree.text(property.insertion+"  ", property.lineEnding)
		splices = append(splices, configEditSplice{property.token, text, true})
	}
	changes, err := document.spliceChanges(splices)
	if err != nil {
		return nil, err
	}
	baselineDigest := configEditSemanticDigest(beforeTree)
	if len(changes) == 0 {
		return &configEditCandidate{inputs: inputs, target: document.parsed.inspector.editFiles[splices[0].token.occurrence], baseline: baselineDigest}, nil
	}
	candidate, err := inputs.compileChanges(changes, changedLines || len(mappings) != 0)
	if err != nil {
		return nil, err
	}
	afterTree, err := configEditSyntaxTree(candidate.expanded.Contents)
	if err != nil || !sameConfigEditSyntax(beforeTree, afterTree, edited, mappings) {
		return nil, errConfigEditValidation
	}
	for _, operation := range operations {
		if _, reset := operation.value.(configEditReset); reset {
			continue
		}
		_, _, value, ok := operation.selector.resolve(candidate.config)
		expected := operation.value
		if text, yes := expected.(string); yes {
			expected, _ = configEditorText(value.kind, text)
		}
		if !ok || !configEditEqual(value.value, expected) {
			return nil, errConfigEditValidation
		}
	}
	return newConfigEditCandidate(inputs, candidate, changes, baselineDigest), nil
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

func sameConfigEditSyntax(before, after *yaml.Node, edited map[*yaml.Node]any, mappings configEditMappingChanges) bool {
	if expected, ok := edited[before]; ok {
		return matchesConfigEditInsertedValue(after, expected)
	}
	if before.Kind != after.Kind || before.Style != after.Style || before.Tag != after.Tag ||
		before.Anchor != after.Anchor {
		return false
	}
	if fields := mappings[before]; len(fields) > 0 {
		return sameConfigEditMapping(before, after, edited, mappings, fields)
	}
	if before.Value != after.Value || len(before.Content) != len(after.Content) {
		return false
	}
	for i := range before.Content {
		if !sameConfigEditSyntax(before.Content[i], after.Content[i], edited, mappings) {
			return false
		}
	}
	return true
}
