package glance

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	configEditMoveUp           = "move-up"
	configEditMoveDown         = "move-down"
	configEditDuplicate        = "duplicate-widget"
	configEditRemove           = "remove-widget"
	configEditAdd              = "add-widget-after"
	configEditAppendWidget     = "append-widget"
	configEditAppendCollection = "append-collection"
	configEditMoveColumn       = "move-to-column"
	configEditRemoveItem       = "remove-item"
	configEditDuplicateItem    = "duplicate-item"
	configEditAddItem          = "add-item-after"
	configEditPageUp           = "move-page-up"
	configEditPageDown         = "move-page-down"
)

type configEditSequencePlan struct {
	token           configEditToken
	post            []byte
	sequence        *yaml.Node
	items           []*yaml.Node
	expandEmptyList bool
	emptyList       bool
	insertOwner     *yaml.Node
	insertKey       string
	extra           []configEditSequencePlan
	scalar          string
}

func configEditWidgetSequence(tree *yaml.Node, path []configEditStep) *yaml.Node {
	node := configEditOwner(tree, path)
	if node == nil || node.Kind != yaml.SequenceNode || node.Anchor != "" || node.Style != 0 {
		return nil
	}
	return node
}

func (d *configEditDocument) widgetEntry(node *yaml.Node, reorder bool) (configEditToken, bool) {
	if !directConfigEditorMapping(node) || node.Style != 0 || node.HeadComment != "" || node.FootComment != "" {
		return configEditToken{}, false
	}
	_, kind := configEditMappingValue(node, "type")
	if !inspectorScalarCandidate(kind) {
		return configEditToken{}, false
	}
	var ordinary, micro map[string]configPropertyField
	if known, ok := widgetRegistry[kind.Value]; ok {
		ordinary = configEditorFields()(reflect.TypeOf(known.constructor()))
	}
	if known, ok := microWidgetRegistry[kind.Value]; ok {
		micro = configEditorFields()(reflect.TypeOf(known.constructor()))
	}
	if ordinary == nil && micro == nil {
		return configEditToken{}, false
	}
	return d.blockMappingEntry(node, reorder, func(key string) bool {
		return reorder || !ordinary[key].protected && !micro[key].protected && (key == "type" || !configEditorProtectedKey(key))
	})
}

func (d *configEditDocument) blockMappingEntry(node *yaml.Node, allowNested bool, allowKey func(string) bool) (configEditToken, bool) {
	if !directConfigEditorMapping(node) || len(node.Content) == 0 || node.Style != 0 {
		return configEditToken{}, false
	}
	return d.blockSequenceEntry(node, allowNested, allowKey)
}

// Collection layout edits work on ordinary slices discovered through the
// same Go/YAML field metadata as the settings form.
func (d *configEditDocument) collectionEntry(node *yaml.Node, item reflect.Type, reorder bool) (configEditToken, bool) {
	if node == nil || node.HeadComment != "" || node.FootComment != "" {
		return configEditToken{}, false
	}
	if node.Kind == yaml.MappingNode && item.Kind() == reflect.Struct {
		fields := configEditorFields()(item)
		return d.blockMappingEntry(node, reorder, func(key string) bool {
			field, known := fields[key]
			return reorder || known && !field.protected && !configEditorProtectedKey(key)
		})
	}
	if node.Kind != yaml.ScalarNode || item.Kind() != reflect.String || item.PkgPath() != "" ||
		node.ShortTag() != "!!str" || !configEditorSafeText(node.Value) {
		return configEditToken{}, false
	}
	token, err := d.token(node)
	if err != nil {
		return configEditToken{}, false
	}
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	start := d.parsed.editLines[node.Line-1].offset
	newline := bytes.IndexByte(source[token.end:], '\n')
	if newline < 0 || !bytes.Equal(bytes.TrimSpace(source[start:token.start]), []byte("-")) {
		return configEditToken{}, false
	}
	end := token.end + newline + 1
	tail := bytes.TrimSpace(source[token.end:end])
	if len(tail) > 0 && tail[0] != '#' {
		return configEditToken{}, false
	}
	return configEditToken{token.occurrence, start, end}, true
}

func planConfigEditSequence(document *configEditDocument, config *config, before *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	if configEditLayoutAction(selector.structure) || selector.scope == configEditDefinition {
		return planConfigEditLayout(document, config, before, selector, value)
	}
	if selector.structure == configEditAppendCollection {
		return planConfigEditCollectionAppend(document, config, before, selector, value)
	}
	if selector.structure == configEditAppendWidget {
		return planConfigEditWidgetAppend(document, config, before, selector, value)
	}
	if selector.structure == configEditMoveColumn {
		label, ok := value.(string)
		number, err := strconv.Atoi(strings.TrimPrefix(label, "Column "))
		if !ok || err != nil || number < 1 || label != configEditColumnLabel(number-1) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return planConfigEditColumnMove(document, config, before, selector, number-1, true)
	}
	if selector.scope == configEditorFooterScope && !selector.collection &&
		(selector.structure == configEditMoveUp || selector.structure == configEditMoveDown) {
		return planConfigEditFooterOrder(document, config, before, selector, value)
	}
	var path []configEditStep
	var tail int
	expectedLength := -1
	retainEntry := selector.structure == configEditMoveUp || selector.structure == configEditMoveDown || selector.structure == configEditAdd
	entryFor := func(node *yaml.Node) (configEditToken, bool) { return document.widgetEntry(node, retainEntry) }
	var collection reflect.Value
	if selector.dashboard != "" {
		// A dashboard orders page references independently of the page definitions.
		// Resolve the accepted slug here and require a unique literal list entry.
		pages, ok := config.Dashboards.Get(selector.dashboard)
		if !ok || selector.page < 0 || selector.page >= len(config.Pages) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		slug := config.Pages[selector.page].Slug
		tail = slices.Index(pages, slug)
		if tail < 0 || slices.Contains(pages[tail+1:], slug) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		expectedLength = len(pages)
		path = []configEditStep{{key: "dashboards"}, {key: selector.dashboard}}
		entryFor = func(node *yaml.Node) (configEditToken, bool) {
			return document.collectionEntry(node, reflect.TypeFor[string](), true)
		}
	} else {
		location, item, _ := selector.widgetLocation(config)
		location = configEditWidgetSourcePath(item, before, location)
		if item == nil || len(location) == 0 {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		widgetIndex := location[len(location)-1].index
		tail = widgetIndex
		path = location[:len(location)-1]
		if selector.collection {
			if len(selector.parts) < 2 || selector.parts[len(selector.parts)-1].key != "" {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			parts := selector.parts[:len(selector.parts)-1]
			collection = reflect.Indirect(configEditorReflectOwner(reflect.ValueOf(item), parts))
			tail = selector.parts[len(selector.parts)-1].index
			if !collection.IsValid() || collection.Kind() != reflect.Slice || tail < 0 || tail >= collection.Len() {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			path = append(append(path, configEditStep{index: widgetIndex}), parts...)
			entryFor = func(node *yaml.Node) (configEditToken, bool) {
				itemType := configEditorValueType(collection.Type().Elem())
				if selector.structure == configEditRemoveItem && itemType.Kind() == reflect.Struct {
					fields := configEditorFields()(itemType)
					return document.blockMappingEntry(node, false, func(key string) bool {
						field, known := fields[key]
						if !known || field.protected || field.replacement != "" {
							return false
						}
						if !configEditorProtectedKey(key) {
							return true
						}
						if itemType.FieldByIndex(field.index).Tag.Get("editor-create-url") == "true" {
							_, target := configEditMappingValue(node, key)
							if target != nil {
								_, allowed := configEditCreationURL(target.Value)
								return allowed
							}
						}
						return false
					})
				}
				return document.collectionEntry(node, itemType, selector.structure == configEditMoveUp || selector.structure == configEditMoveDown)
			}
			expectedLength = collection.Len()
		}
	}

	raw, expanded := configEditWidgetSequence(document.root, path), configEditWidgetSequence(before, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(expanded.Content) || tail < 0 || tail >= len(raw.Content) ||
		expectedLength >= 0 && len(raw.Content) != expectedLength {
		return configEditSequencePlan{}, errConfigEditSource
	}
	entry, ok := entryFor(raw.Content[tail])
	if !ok || !sameInspectorYAMLNode(raw.Content[tail], expanded.Content[tail]) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	source := document.parsed.inspector.editFiles[entry.occurrence].contents
	plan := configEditSequencePlan{token: entry, sequence: expanded}
	if value != nil {
		plan.items = append([]*yaml.Node(nil), expanded.Content...)
	}
	switch selector.structure {
	case configEditAddItem:
		if !selector.collection || collection.Type().Elem() != reflect.TypeFor[string]() {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		plan.token.start = entry.end
		if value != nil {
			text, ok := value.(string)
			if !ok || text == "" || !configEditorSafeText(text) {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			token, err := document.token(raw.Content[tail])
			if err != nil {
				return configEditSequencePlan{}, err
			}
			ending := "\n"
			if source[entry.end-2] == '\r' {
				ending = "\r\n"
			}
			plan.post = append(bytes.Clone(source[entry.start:token.start]), strconv.Quote(text)+ending...)
			node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: text}
			plan.items = slices.Insert(plan.items, tail+1, node)
		}
	case configEditAdd:
		plan.token.start = entry.end
		if value != nil {
			kind, ok := value.(string)
			if !ok || !slices.Contains(configEditWidgetTypes(config, selector), kind) {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			key := raw.Content[tail].Content[0]
			left, _ := document.token(key)
			prefix := source[entry.start:left.start]
			ending := "\n"
			if source[entry.end-2] == '\r' {
				ending = "\r\n"
			}
			plan.post = append(bytes.Clone(prefix), "type: "+kind+ending...)
			plan.items = slices.Insert(plan.items, tail+1, configEditNewWidgetNode(kind))
		}
	case configEditRemove, configEditRemoveItem:
		if len(raw.Content) == 1 {
			footerItem := selector.structure == configEditRemove && selector.scope == configEditorFooterScope && len(selector.widgets) == 1
			pageRegion := selector.structure == configEditRemove && selector.scope == "" && len(selector.widgets) == 1
			if !footerItem && !pageRegion && selector.structure != configEditRemoveItem {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			firstNode := raw.Content[tail]
			if firstNode.Kind == yaml.MappingNode {
				firstNode = firstNode.Content[0]
			}
			first, _ := document.token(firstNode)
			prefix := source[entry.start:first.start]
			ending := "\n"
			if source[entry.end-2] == '\r' {
				ending = "\r\n"
			}
			plan.emptyList = true
			plan.post = append(bytes.Clone(prefix[:bytes.IndexByte(prefix, '-')]), "[]"+ending...)
		}
		if value != nil {
			plan.items = append(plan.items[:tail], plan.items[tail+1:]...)
		}
	case configEditDuplicate, configEditDuplicateItem:
		if selector.structure == configEditDuplicate && selector.scope == configEditorFooterScope {
			_, items := selector.widgetRegion(config)
			position := configEditFooterPosition(config, items)
			if position == "" {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			_, rawPosition := configEditMappingValue(raw.Content[tail], "position")
			token, err := document.token(rawPosition)
			if err != nil || token.occurrence != entry.occurrence || token.start < entry.start || token.end > entry.end ||
				rawPosition.Style != 0 || rawPosition.ShortTag() != "!!int" {
				return configEditSequencePlan{}, errConfigEditSource
			}
			block := append(bytes.Clone(source[entry.start:token.start]), position...)
			block = append(block, source[token.end:entry.end]...)
			var errAppend error
			plan, errAppend = appendConfigEditSequenceEntry(entry, expanded, block)
			if errAppend == nil {
				last := len(plan.items) - 1
				plan.items = slices.Insert(plan.items[:last], tail+1, plan.items[last])
			}
			return plan, errAppend
		}
		plan.post = source[entry.start:entry.end]
		plan.token.start = entry.end
		if value != nil {
			plan.items = append(plan.items, nil)
			copy(plan.items[tail+1:], plan.items[tail:])
		}
	case configEditMoveUp, configEditMoveDown, configEditPageUp, configEditPageDown:
		neighbor := tail + 1
		if selector.structure == configEditMoveUp || selector.structure == configEditPageUp {
			neighbor = tail - 1
		}
		if neighbor < 0 || neighbor >= len(raw.Content) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		if !selector.collection && len(selector.widgets) > 1 {
			left, right := selector, selector
			right.widgets = slices.Clone(selector.widgets)
			right.widgets[len(right.widgets)-1] = neighbor
			_, a, _ := left.widgetLocation(config)
			_, b, _ := right.widgetLocation(config)
			if micro, ok := a.(microWidget); ok {
				other, ok := b.(microWidget)
				if !ok || micro.GetPosition() != other.GetPosition() ||
					!configEditWidgetSourceMatches(other, expanded.Content[neighbor]) {
					return configEditSequencePlan{}, errConfigEditOperations
				}
			}
		}
		other, ok := entryFor(raw.Content[neighbor])
		if !ok || entry.occurrence != other.occurrence || !sameInspectorYAMLNode(raw.Content[neighbor], expanded.Content[neighbor]) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		if other.start < entry.start {
			entry, other = other, entry
		}
		if entry.end != other.start {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.token.start, plan.token.end = entry.start, other.end
		if value != nil {
			plan.post = append(bytes.Clone(source[other.start:other.end]), source[entry.start:entry.end]...)
			plan.items[tail], plan.items[neighbor] = plan.items[neighbor], plan.items[tail]
		}
	default:
		return configEditSequencePlan{}, errConfigEditOperations
	}
	return plan, nil
}

func configEditNewWidgetNode(kind string) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "type"},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: kind},
	}}
}

func planConfigEditWidgetAppend(d *configEditDocument, c *config, before *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	path, list := selector.widgetRegion(c)
	if len(selector.widgets) != 0 {
		location, item, _ := selector.widgetLocation(c)
		container, ok := item.(widgetContainer)
		if !ok {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		path, list = append(location, configEditStep{key: "widgets"}), container.childWidgets()
	}
	if len(path) == 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	kind, ok := value.(string)
	var settings []any
	if fields, list := value.([]any); list && len(fields) > 0 {
		kind, ok = fields[0].(string)
		settings = fields[1:]
	}
	if value != nil && (!ok || !slices.Contains(configEditWidgetTypes(c, selector), kind)) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	var fields []string
	if value != nil {
		var valid bool
		fields, valid = configEditCreationLines(configEditWidgetOwner(kind, configEditMicroDestination(c, selector)), settings)
		if !valid {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	}
	if selector.scope == configEditorFooterScope {
		position := configEditFooterPosition(c, list)
		if position == "" {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		fields = append(fields, "position: "+position)
	}
	return d.planConfigEditListAppend(before, path, len(list), append([]string{"type: " + kind}, fields...),
		func(node *yaml.Node) (configEditToken, bool) { return d.widgetEntry(node, true) }, value != nil)
}

func (d *configEditDocument) planConfigEditListAppend(before *yaml.Node, path []configEditStep, length int, lines []string,
	bounds func(*yaml.Node) (configEditToken, bool), stage bool) (configEditSequencePlan, error) {
	parent, name := path[:len(path)-1], path[len(path)-1].key
	rawOwner, expandedOwner := configEditOwner(d.root, parent), configEditOwner(before, parent)
	key, raw := configEditMappingValue(rawOwner, name)
	_, expanded := configEditMappingValue(expandedOwner, name)
	omitted := raw == nil && expanded == nil && length == 0
	if !omitted && (raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || expanded.Kind != yaml.SequenceNode ||
		raw.Anchor != "" || len(raw.Content) != length || len(expanded.Content) != length) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	plan := configEditSequencePlan{sequence: expanded}
	var continuation, ending string
	insertIndex := length
	if omitted {
		token, indent, lineEnding, ok := d.mappingInsert(rawOwner, expandedOwner)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		ending, continuation = lineEnding, indent+"    "
		plan.token, plan.insertOwner, plan.insertKey = token, expandedOwner, name
		plan.sequence = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		plan.post = []byte(indent + name + ":" + ending + indent + "  - " + lines[0] + ending)
	} else if length == 0 {
		if !sameInspectorYAMLNode(raw, expanded) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		token, suffix, indent, lineEnding, ok := d.emptyBlockListEntry(key, raw)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		ending, continuation = lineEnding, indent+"  "
		plan.token, plan.expandEmptyList = token, true
		plan.post = append(bytes.Clone(suffix), indent+"- "+lines[0]+ending...)
	} else {
		if raw.Style != 0 || expanded.Style != 0 {
			return configEditSequencePlan{}, errConfigEditSource
		}
		item := raw.Content[length-1]
		anchor, ok := bounds(item)
		offset := anchor.end
		if !ok || !sameInspectorYAMLNode(item, expanded.Content[length-1]) {
			// A trailing item may contain a flow value, a substitution or
			// an include. A verified opening dash still gives us a safe
			// insertion point without copying or rewriting that item.
			item = raw.Content[0]
			anchor, ok = d.blockMappingStart(item)
			if !ok || !directConfigEditorMapping(expanded.Content[0]) ||
				len(expanded.Content[0].Content) == 0 ||
				!sameInspectorYAMLNode(item.Content[0], expanded.Content[0].Content[0]) {
				return configEditSequencePlan{}, errConfigEditSource
			}
			offset, insertIndex = anchor.start, 0
		}
		first, err := d.token(item.Content[0])
		if err != nil {
			return configEditSequencePlan{}, err
		}
		source := d.parsed.inspector.editFiles[anchor.occurrence].contents
		ending = "\n"
		if source[anchor.end-2] == '\r' {
			ending = "\r\n"
		}
		continuation = strings.Repeat(" ", first.start-anchor.start)
		plan.token = configEditToken{anchor.occurrence, offset, offset}
		plan.post = append(bytes.Clone(source[anchor.start:first.start]), lines[0]+ending...)
	}
	for _, field := range lines[1:] {
		plan.post = append(plan.post, continuation+field+ending...)
	}
	if stage {
		var node yaml.Node
		if yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &node) != nil || len(node.Content) != 1 {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		plan.items = slices.Insert(slices.Clone(plan.sequence.Content), insertIndex, node.Content[0])
	}
	return plan, nil
}

func configEditColumnLabel(index int) string {
	return "Column " + strconv.Itoa(index+1)
}

func configEditColumnMoveOptions(document *configEditDocument, c *config, before *yaml.Node, selector configEditSelector) ([]string, configEditToken) {
	var options []string
	var token configEditToken
	for column := range c.Pages[selector.page].Columns {
		plan, err := planConfigEditColumnMove(document, c, before, selector, column, false)
		if err == nil {
			token = plan.token
			options = append(options, configEditColumnLabel(column))
		}
	}
	return options, token
}

func planConfigEditColumnMove(d *configEditDocument, c *config, before *yaml.Node, selector configEditSelector, column int, stage bool) (configEditSequencePlan, error) {
	if selector.scope != "" || selector.region != "widgets" || len(selector.widgets) != 1 ||
		selector.page < 0 || selector.page >= len(c.Pages) || column == selector.column {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	columns := c.Pages[selector.page].Columns
	if column < 0 || column >= len(columns) || selector.column < 0 || selector.column >= len(columns) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	sourcePath, sourceWidget, _ := selector.widgetLocation(c)
	if sourceWidget == nil {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	sourceIndex := selector.widgets[0]
	sourcePath = sourcePath[:len(sourcePath)-1]
	raw, expanded := configEditWidgetSequence(d.root, sourcePath), configEditWidgetSequence(before, sourcePath)
	if raw == nil || expanded == nil || len(raw.Content) != len(columns[selector.column].Widgets) ||
		len(raw.Content) != len(expanded.Content) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	moving := raw.Content[sourceIndex]
	entry, ok := d.widgetEntry(moving, false)
	if !ok || !sameInspectorYAMLNode(moving, expanded.Content[sourceIndex]) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	first, err := d.token(moving.Content[0])
	if err != nil {
		return configEditSequencePlan{}, err
	}
	source := d.parsed.inspector.editFiles[entry.occurrence].contents
	lines := strings.Split(strings.TrimSuffix(string(source[first.start:entry.end]), "\n"), "\n")
	indent := strings.Repeat(" ", first.start-entry.start)
	for i, line := range lines {
		if i != 0 && !strings.HasPrefix(line, indent) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		lines[i] = strings.TrimSuffix(strings.TrimPrefix(line, indent), "\r")
	}
	destination := selector
	destination.column = column
	targetPath, list := destination.widgetRegion(c)
	insert, err := d.planConfigEditListAppend(before, targetPath, len(list), lines,
		func(node *yaml.Node) (configEditToken, bool) { return d.widgetEntry(node, true) }, stage)
	if err != nil || insert.token.occurrence != entry.occurrence || insert.token.start >= entry.start && insert.token.start <= entry.end {
		return configEditSequencePlan{}, errConfigEditSource
	}
	plan := configEditSequencePlan{token: entry, sequence: expanded,
		items: slices.Delete(slices.Clone(expanded.Content), sourceIndex, sourceIndex+1), extra: []configEditSequencePlan{insert}}
	if len(expanded.Content) == 1 {
		ending := "\n"
		if source[entry.end-2] == '\r' {
			ending = "\r\n"
		}
		prefix := source[entry.start:first.start]
		plan.emptyList = true
		plan.post = append(bytes.Clone(prefix[:bytes.IndexByte(prefix, '-')]), "[]"+ending...)
	}
	return plan, nil
}

func configEditMicroDestination(c *config, selector configEditSelector) bool {
	if selector.scope == configEditorFooterScope {
		return true
	}
	if selector.structure == configEditAppendWidget && len(selector.widgets) > 0 {
		_, destination, _ := selector.widgetLocation(c)
		if _, micro := destination.(*statusBarWidget); micro {
			return true
		}
	}
	if selector.structure != configEditAppendWidget && len(selector.widgets) > 1 {
		selector.widgets = selector.widgets[:len(selector.widgets)-1]
		_, parent, _ := selector.widgetLocation(c)
		if _, micro := parent.(*statusBarWidget); micro {
			return true
		}
	}
	return false
}

func configEditWidgetTypes(c *config, selector configEditSelector) []string {
	if configEditMicroDestination(c, selector) {
		return slices.Sorted(maps.Keys(microWidgetRegistry))
	}
	types := slices.Sorted(maps.Keys(widgetRegistry))
	direct := selector.structure == configEditAppendWidget && len(selector.widgets) == 0 ||
		selector.structure == configEditAdd && len(selector.widgets) == 1
	if !direct || (selector.region != "head-widgets" && selector.region != "bottom-widgets") {
		types = slices.DeleteFunc(types, func(kind string) bool { return kind == "status-bar" })
	}
	return types
}

func buildConfigEditSequenceCandidate(document *configEditDocument, inputs *frozenConfigEditInputs, baseline *compiledConfigEdit, before *yaml.Node, operation configEditOperation) (*configEditCandidate, error) {
	selector := operation.selector
	if operation.value == nil || !configEditLayoutAction(selector.structure) && selector.structure != configEditAdd && selector.structure != configEditAppendWidget &&
		selector.structure != configEditAddItem && selector.structure != configEditAppendCollection &&
		selector.structure != configEditMoveColumn && operation.value != true {
		return nil, errConfigEditOperations
	}
	if selector.dashboardCount(baseline.config) > 1 && !selector.allowShared {
		return nil, errConfigEditOperations
	}
	plan, err := planConfigEditSequence(document, baseline.config, before, selector, operation.value)
	if err != nil {
		return nil, err
	}
	source := document.parsed.inspector.editFiles[plan.token.occurrence]
	parts := append([]configEditSequencePlan{plan}, plan.extra...)
	slices.SortFunc(parts, func(a, b configEditSequencePlan) int { return a.token.start - b.token.start })
	post := make([]byte, 0, len(source.contents))
	cursor := 0
	changedLines := false
	for _, part := range parts {
		if part.token.occurrence != plan.token.occurrence || part.token.start < cursor {
			return nil, errConfigEditSource
		}
		post = append(post, source.contents[cursor:part.token.start]...)
		post = append(post, part.post...)
		cursor = part.token.end
		changedLines = changedLines || len(part.items) != len(part.sequence.Content)
	}
	post = append(post, source.contents[cursor:]...)
	compiled, err := inputs.compileWithLayout(source.path, post, changedLines)
	if err != nil {
		return nil, err
	}
	after, err := configEditSyntaxTree(compiled.expanded.Contents)
	digest := configEditSemanticDigest(before)
	for _, part := range parts {
		part.applySyntax()
	}
	if err != nil || !sameInspectorYAMLNode(before, after) {
		return nil, errConfigEditValidation
	}
	return &configEditCandidate{inputs: inputs, compiled: compiled, target: source, post: post, baseline: digest}, nil
}

func (plan configEditSequencePlan) applySyntax() {
	if plan.scalar != "" {
		plan.sequence.Value = plan.scalar
		return
	}
	plan.sequence.Content = plan.items
	if plan.expandEmptyList {
		plan.sequence.Style = 0
	}
	if plan.emptyList {
		plan.sequence.Style = yaml.FlowStyle
	}
	if plan.insertOwner != nil {
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: plan.insertKey}
		plan.insertOwner.Content = slices.Insert(plan.insertOwner.Content, 2, key, plan.sequence)
	}
}
