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
	configEditResetCollection  = "reset-collection"
	configEditAddNamedEntry    = "add-named-entry"
	configEditRemoveNamedEntry = "remove-named-entry"
	configEditRemovePageTheme  = "remove-page-theme"
	configEditMoveColumn       = "move-to-column"
	configEditDuplicateTo      = "duplicate-widget-to"
	configEditRemoveItem       = "remove-item"
	configEditDuplicateItem    = "duplicate-item"
	configEditAddItem          = "add-item-after"
	configEditPageUp           = "move-page-up"
	configEditPageDown         = "move-page-down"
)

type configEditSequencePlan struct {
	token                 configEditToken
	post                  []byte
	sequence              *yaml.Node
	items                 []*yaml.Node
	expandEmptyCollection bool
	emptyCollection       bool
	insertOwner           *yaml.Node
	insertKey             string
	insertKeyIndex        int
	insertedNode          *yaml.Node
	changedLines          bool
	reordersIncludes      bool
	removesIncludes       bool
	extra                 []configEditSequencePlan
	scalar                string
	listIndex             int
}

func configEditWidgetSequence(tree *yaml.Node, path []configEditStep) *yaml.Node {
	node := configEditOwner(tree, path)
	if node == nil || node.Kind != yaml.SequenceNode || node.Anchor != "" || node.Style != 0 {
		return nil
	}
	return node
}

func (d *configEditDocument) widgetEntry(node *yaml.Node, reorder, remove bool) (configEditToken, bool) {
	if node == nil || node.Style != 0 || node.HeadComment != "" || node.FootComment != "" {
		return configEditToken{}, false
	}
	keys, ok := configEditWidgetEntryKeys(node, reorder, remove)
	if !ok {
		return configEditToken{}, false
	}
	return d.blockMappingEntry(node, reorder, keys)
}

// Keep the existing field policy independent of the physical span proof.
// Detaching an include must not grant access to otherwise protected widgets.
func configEditWidgetEntryKeys(node *yaml.Node, reorder, remove bool) (func(string) bool, bool) {
	if !directConfigEditorMapping(node) {
		return nil, false
	}
	_, kind := configEditMappingValue(node, "type")
	if !inspectorScalarCandidate(kind) {
		return nil, false
	}
	var ordinary, micro map[string]configPropertyField
	if known, ok := widgetRegistry[kind.Value]; ok {
		ordinary = configEditorFields()(reflect.TypeOf(known.constructor()))
	}
	if known, ok := microWidgetRegistry[kind.Value]; ok {
		micro = configEditorFields()(reflect.TypeOf(known.constructor()))
	}
	if ordinary == nil && micro == nil {
		return nil, false
	}
	return func(key string) bool {
		if reorder || !ordinary[key].protected && !micro[key].protected && (key == "type" || !configEditorProtectedKey(key)) {
			return true
		}
		// Removal of a literal browser link is reversible without opening the
		// broader copy policy. Both possible registry owners must agree; a
		// colliding ordinary/micro type cannot open an unrelated URL field.
		if !remove {
			return false
		}
		_, target := configEditMappingValue(node, key)
		if target != nil && target.ShortTag() == "!!str" &&
			(kind.Value == "html" && key == "source" || kind.Value == "custom-api" && (key == "template" || key == "expanded-template")) &&
			validConfigEditTemplate(target.Value, kind.Value == "custom-api", nil) {
			return true
		}
		allowed := func(fields map[string]configPropertyField) bool {
			if fields == nil {
				return true
			}
			field, known := fields[key]
			return known && configEditorLiteralNavigationField(key, field, target)
		}
		return allowed(ordinary) && allowed(micro)
	}, true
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
	return d.scalarCollectionEntry(node, item)
}

// Bound only the scalar's physical line. Callers that move or remove entries
// must reject ambiguous attached comments before using this helper.
func (d *configEditDocument) scalarCollectionEntry(node *yaml.Node, item reflect.Type) (configEditToken, bool) {
	if !configEditLiteralScalarItem(node, item) {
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
	if selector.structure == configEditRemovePageTheme {
		if selector.page < 0 || selector.page >= len(config.Pages) || value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		path := []configEditStep{{key: "pages"}, {index: selector.page}, {key: "theme"}}
		if !configEditNamedSettingsLiteral(reflect.ValueOf(config.Pages[selector.page].Theme), configEditOwner(document.root, path), 0) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		return document.planConfigEditNamedSettingsRemoval(before, path, len(path))
	}
	if selector.region != "" && !configEditProviderProfileAction(selector.structure) &&
		!configEditWidgetTransferAction(selector.structure) && !configEditMountpointAction(selector.structure) {
		_, item, _ := selector.widgetLocation(config)
		reorder := len(selector.parts) == 0 && !selector.collection &&
			(selector.structure == configEditMoveUp || selector.structure == configEditMoveDown)
		if configEditIsolatedProvider(item) && !reorder {
			return configEditSequencePlan{}, errConfigEditSource
		}
	}
	if selector.structure == configEditAddNamedEntry || selector.structure == configEditRemoveNamedEntry {
		return planConfigEditNamedSettings(document, config, before, selector, value)
	}
	if configEditMountpointAction(selector.structure) {
		return planConfigEditMountpoint(document, config, before, selector, value)
	}
	if configEditLayoutAction(selector.structure) || selector.scope == configEditDefinition {
		return planConfigEditLayout(document, config, before, selector, value)
	}
	if selector.structure == configEditUngroup {
		return planConfigEditUngroup(document, config, before, selector, value)
	}
	if selector.structure == configEditResetCollection {
		return planConfigEditScalarListReset(document, config, before, selector, value)
	}
	if selector.structure == configEditAppendCollection {
		return planConfigEditCollectionAppend(document, config, before, selector, value)
	}
	if selector.structure == configEditAppendWidget {
		return planConfigEditWidgetAppend(document, config, before, selector, value)
	}
	if configEditProviderProfileAction(selector.structure) {
		return planConfigEditProviderProfile(document, config, before, selector, value)
	}
	if configEditWidgetTransferAction(selector.structure) {
		label, ok := value.(string)
		if ok && (selector.widgetTransferOptions == nil || slices.Contains(selector.widgetTransferOptions, label)) {
			count, targetName, beginning, valid := configEditWidgetRangeChoice(selector.structure, label)
			if !valid {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			for _, target := range configEditScopedWidgetTransferTargets(config, selector.page) {
				if target.label == targetName {
					return planConfigEditWidgetRangeTransfer(document, config, before, selector, target, count, beginning)
				}
			}
		}
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if !selector.collection && (selector.structure == configEditMoveUp || selector.structure == configEditMoveDown) {
		if selector.scope == configEditorFooterScope {
			return planConfigEditFooterOrder(document, config, before, selector, value)
		}
		if len(selector.widgets) > 1 {
			_, item, _ := selector.widgetLocation(config)
			if _, micro := item.(microWidget); micro {
				return planConfigEditNestedMicroOrder(document, config, before, selector, value)
			}
		}
	}
	var path []configEditStep
	var tail int
	expectedLength := -1
	retainEntry := selector.structure == configEditMoveUp || selector.structure == configEditMoveDown || selector.structure == configEditAdd
	entryFor := func(node *yaml.Node) (configEditToken, bool) {
		return document.widgetEntry(node, retainEntry, selector.structure == configEditRemove)
	}
	var collection reflect.Value
	var removalAllowed func(*yaml.Node) bool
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
			// A complete included membership can move by its parent reference,
			// even if the included file has comments or is shared. Otherwise
			// prove the literal scalar's physical line without moving comments
			// attached by the YAML parser to neighboring entries.
			if configEditLiteralScalarItem(node, reflect.TypeFor[string]()) {
				if token, ok := document.removalReference(node, yaml.SequenceNode, []*yaml.Node{node}); ok {
					return token, true
				}
			}
			return document.scalarCollectionEntry(node, reflect.TypeFor[string]())
		}
	} else if selector.collection {
		if len(selector.parts) < 2 || selector.parts[len(selector.parts)-1].key != "" {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		parent := selector
		parent.parts = selector.parts[:len(selector.parts)-1]
		path, collection = configEditCollectionDestination(config, before, parent)
		tail = selector.parts[len(selector.parts)-1].index
		if len(path) == 0 || !collection.IsValid() || collection.Kind() != reflect.Slice || tail < 0 || tail >= collection.Len() {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		entryFor = func(node *yaml.Node) (configEditToken, bool) {
			itemType := configEditorValueType(collection.Type().Elem())
			if selector.structure == configEditRemoveItem && itemType.Kind() == reflect.Struct {
				if configEditCreationLiteral(node, configEditCreationFields(reflect.New(itemType)), 0, false) {
					return document.blockMappingEntry(node, true, func(string) bool { return true })
				}
				return document.blockMappingEntry(node, false, configEditCollectionRemovalKeys(node, itemType))
			}
			return document.collectionEntry(node, itemType, selector.structure == configEditMoveUp || selector.structure == configEditMoveDown)
		}
		expectedLength = collection.Len()
		if selector.structure == configEditRemoveItem {
			itemType := configEditorValueType(collection.Type().Elem())
			removalAllowed = func(node *yaml.Node) bool {
				if itemType.Kind() != reflect.Struct {
					return configEditRemovalScalarItem(node, itemType)
				}
				if configEditCreationLiteral(node, configEditCreationFields(reflect.New(itemType)), 0, false) {
					return document.removalLiteral(node, true, configEditAllRemovalKeys, false, 0)
				}
				return document.removalLiteral(node, false, configEditCollectionRemovalKeys(node, itemType), false, 0)
			}
		}
	} else {
		location, item, _ := selector.widgetLocation(config)
		location = configEditWidgetSourcePath(item, before, location)
		if item == nil || len(location) == 0 {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		if selector.structure == configEditRemove {
			removalAllowed = func(node *yaml.Node) bool {
				if keys, ok := configEditWidgetEntryKeys(node, false, true); ok && document.removalLiteral(node, false, keys, false, 0) {
					return true
				}
				return configEditCreationLiteralWidget(node, item.GetType(), configEditMicroDestination(config, selector), 0,
					selector.scope == configEditorFooterScope, config.Server.ConfigInspector.Editor.RestrictedTemplates) &&
					document.removalLiteral(node, true, configEditAllRemovalKeys, false, 0)
			}
		}
		if (selector.structure == configEditRemove || selector.structure == configEditDuplicate) && !selector.collection {
			original := entryFor
			entryFor = func(node *yaml.Node) (configEditToken, bool) {
				if token, ok := original(node); ok {
					return token, true
				}
				restrictedTemplates := selector.structure == configEditRemove && config.Server.ConfigInspector.Editor.RestrictedTemplates
				if configEditCreationLiteralWidget(node, item.GetType(), configEditMicroDestination(config, selector), 0,
					selector.scope == configEditorFooterScope, restrictedTemplates) {
					return document.blockMappingEntry(node, true, func(string) bool { return true })
				}
				return configEditToken{}, false
			}
		}
		widgetIndex := location[len(location)-1].index
		tail = widgetIndex
		path = location[:len(location)-1]
	}

	if selector.collection && selector.structure == configEditRemoveItem {
		if _, scalar := configEditScalarItemField(collection.Type().Elem()); scalar {
			if raw := configEditOwner(document.root, path); raw != nil && raw.Style == yaml.FlowStyle {
				return document.planConfigEditScalarFlowList(before, path, collection.Type().Elem(), expectedLength, tail, "", value != nil)
			}
		}
	}
	reorder := selector.structure == configEditMoveUp || selector.structure == configEditMoveDown ||
		selector.structure == configEditPageUp || selector.structure == configEditPageDown
	neighbor := tail + 1
	if selector.structure == configEditMoveUp || selector.structure == configEditPageUp {
		neighbor = tail - 1
	}
	if reorder && (selector.dashboard != "" || selector.collection) {
		if raw := configEditOwner(document.root, path); raw != nil && raw.Style == yaml.FlowStyle {
			item := reflect.TypeFor[string]()
			if selector.collection {
				item = collection.Type().Elem()
			}
			return document.planConfigEditScalarFlowReorder(before, path, item, expectedLength, tail, neighbor)
		}
	}
	raw, expanded := configEditWidgetSequence(document.root, path), configEditWidgetSequence(before, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(expanded.Content) || tail < 0 || tail >= len(raw.Content) ||
		expectedLength >= 0 && len(raw.Content) != expectedLength {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if reorder {
		if neighbor < 0 || neighbor >= len(raw.Content) || value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		if selector.dashboard != "" {
			return document.swapLayoutEntriesWithCommentGaps(raw, expanded, tail, neighbor, entryFor, true)
		}
		return document.swapLayoutEntries(raw, expanded, tail, neighbor, entryFor)
	}
	if selector.structure == configEditRemove || selector.structure == configEditRemoveItem {
		footerItem := selector.structure == configEditRemove && selector.scope == configEditorFooterScope && len(selector.widgets) == 1
		pageRegion := selector.structure == configEditRemove && selector.scope == "" && len(selector.widgets) == 1
		if value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return document.planSequenceRemoval(path, raw, expanded, tail, entryFor, removalAllowed,
			footerItem || pageRegion || selector.structure == configEditRemoveItem, false)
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
			lines, ok := configEditWidgetCreation(config, selector, value)
			if !ok {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			key := raw.Content[tail].Content[0]
			left, err := document.token(key)
			if err != nil {
				return configEditSequencePlan{}, err
			}
			prefix := source[entry.start:left.start]
			ending := "\n"
			if source[entry.end-2] == '\r' {
				ending = "\r\n"
			}
			plan.post = append(bytes.Clone(prefix), lines[0]+ending...)
			continuation := strings.Repeat(" ", len(prefix))
			for _, line := range lines[1:] {
				plan.post = append(plan.post, continuation+line+ending...)
			}
			var node yaml.Node
			if yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &node) != nil || len(node.Content) != 1 {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			plan.items = slices.Insert(plan.items, tail+1, node.Content[0])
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

	default:
		return configEditSequencePlan{}, errConfigEditOperations
	}
	return plan, nil
}

// Both insertion destinations accept the same registry-backed creation form.
// A legacy scalar type name is the empty form, not a bypass of required inputs.
func configEditWidgetCreation(c *config, selector configEditSelector, value any) ([]string, bool) {
	kind, ok := value.(string)
	var settings []any
	if fields, list := value.([]any); list && len(fields) > 0 {
		kind, ok = fields[0].(string)
		settings = fields[1:]
	}
	if !ok || !slices.Contains(configEditWidgetTypes(c, selector), kind) {
		return nil, false
	}
	if !validConfigEditCreationValue(settings) {
		return nil, false
	}
	micro := configEditMicroDestination(c, selector)
	restrictedTemplates := c.Server.ConfigInspector.Editor.RestrictedTemplates
	fields, ok := configEditCreationLinesWithPolicy(configEditCreationWidgetFields(kind, micro, restrictedTemplates), settings, 0, restrictedTemplates)
	if !ok {
		return nil, false
	}
	if selector.scope == configEditorFooterScope {
		_, list := selector.widgetRegion(c)
		position := configEditFooterPosition(c, list)
		if position == "" {
			return nil, false
		}
		fields = append(fields, "position: "+position)
	}
	return append([]string{"type: " + configEditMappingKeyText(kind)}, fields...), true
}

func configEditWidgetAppendLocation(c *config, selector configEditSelector) ([]configEditStep, widgets) {
	path, list := selector.widgetRegion(c)
	if len(selector.widgets) != 0 {
		location, item, _ := selector.widgetLocation(c)
		container, ok := item.(widgetContainer)
		if !ok {
			return nil, nil
		}
		path, list = append(location, configEditStep{key: "widgets"}), container.childWidgets()
	}
	return path, list
}

func planConfigEditWidgetAppend(d *configEditDocument, c *config, before *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	path, list := configEditWidgetAppendLocation(c, selector)
	if len(path) == 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	lines := []string{"type: clock"}
	if value != nil {
		var ok bool
		lines, ok = configEditWidgetCreation(c, selector, value)
		if !ok {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	} else if selector.scope == configEditorFooterScope && configEditFooterPosition(c, list) == "" {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	return d.planConfigEditListAppend(before, path, len(list), lines,
		func(node *yaml.Node) (configEditToken, bool) { return d.widgetEntry(node, true, false) }, value != nil)
}

func (d *configEditDocument) planConfigEditListAppend(before *yaml.Node, path []configEditStep, length int, lines []string,
	bounds func(*yaml.Node) (configEditToken, bool), stage bool) (configEditSequencePlan, error) {
	return d.planConfigEditListAppendMany(before, path, length, [][]string{lines}, bounds, stage, false)
}

func (d *configEditDocument) planConfigEditListAppendMany(before *yaml.Node, path []configEditStep, length int, entries [][]string,
	bounds func(*yaml.Node) (configEditToken, bool), stage, beginning bool) (configEditSequencePlan, error) {
	parent, name := path[:len(path)-1], path[len(path)-1].key
	rawOwner, expandedOwner := configEditOwner(d.root, parent), configEditOwner(before, parent)
	key, raw := configEditMappingValue(rawOwner, name)
	_, expanded := configEditMappingValue(expandedOwner, name)
	omitted := raw == nil && expanded == nil && length == 0
	if !directConfigEditorMapping(rawOwner) || !directConfigEditorMapping(expandedOwner) || rawOwner.Style != 0 || expandedOwner.Style != 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if !omitted && (raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || expanded.Kind != yaml.SequenceNode ||
		raw.Anchor != "" || len(raw.Content) != length || len(expanded.Content) != length) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	plan := configEditSequencePlan{sequence: expanded}
	var prefix, continuation, ending string
	insertIndex := length
	if omitted {
		token, indent, lineEnding, ok := d.mappingInsert(rawOwner, expandedOwner)
		plan.insertKeyIndex = 2
		if !ok {
			token, indent, lineEnding, ok = d.mappingInsertBefore(rawOwner, expandedOwner)
			plan.insertKeyIndex = 0
		}
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		ending, continuation = lineEnding, indent+"    "
		prefix = indent + "  - "
		plan.token, plan.insertOwner, plan.insertKey = token, expandedOwner, name
		plan.sequence = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		plan.post = []byte(indent + configEditMappingKeyText(name) + ":" + ending)
	} else if length == 0 {
		if !sameInspectorYAMLNode(raw, expanded) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		token, suffix, indent, lineEnding, ok := d.emptyBlockCollection(key, raw)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		ending, continuation = lineEnding, indent+"  "
		prefix = indent + "- "
		plan.token, plan.expandEmptyCollection = token, true
		plan.post = bytes.Clone(suffix)
	} else {
		if raw.Style != 0 || expanded.Style != 0 {
			return configEditSequencePlan{}, errConfigEditSource
		}
		item := raw.Content[length-1]
		anchor, ok := bounds(item)
		offset := anchor.end
		if beginning || !ok || !sameInspectorYAMLNode(item, expanded.Content[length-1]) {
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
		firstNode := item
		if item.Kind == yaml.MappingNode {
			firstNode = item.Content[0]
		}
		first, err := d.token(firstNode)
		if err != nil {
			return configEditSequencePlan{}, err
		}
		source := d.parsed.inspector.editFiles[anchor.occurrence].contents
		ending = "\n"
		if source[anchor.end-2] == '\r' {
			ending = "\r\n"
		}
		prefix = string(source[anchor.start:first.start])
		continuation = strings.Repeat(" ", len(prefix))
		plan.token = configEditToken{anchor.occurrence, offset, offset}
	}
	var items []*yaml.Node
	for _, lines := range entries {
		if len(lines) == 0 {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		plan.post = append(plan.post, prefix+lines[0]+ending...)
		for _, field := range lines[1:] {
			plan.post = append(plan.post, continuation+field+ending...)
		}
		if stage {
			var node yaml.Node
			if yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &node) != nil || len(node.Content) != 1 {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			items = append(items, node.Content[0])
		}
	}
	if stage && len(items) != 0 {
		plan.insertedNode = items[0]
		plan.items = slices.Insert(slices.Clone(plan.sequence.Content), insertIndex, items...)
	}
	plan.listIndex = insertIndex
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
	parent := selector
	if selector.structure == configEditAdd && len(parent.widgets) > 0 {
		parent.widgets = parent.widgets[:len(parent.widgets)-1]
	}
	if len(parent.widgets) > 0 {
		_, item, _ := parent.widgetLocation(c)
		if item == nil {
			return nil
		}
		_, types := configEditNestedWidgetCatalog(configEditorValueType(reflect.TypeOf(item)), reflect.TypeFor[widgets]())
		return types
	}
	types := slices.Sorted(maps.Keys(widgetRegistry))
	if selector.region != "head-widgets" && selector.region != "bottom-widgets" {
		types = slices.DeleteFunc(types, func(kind string) bool { return kind == "status-bar" })
	}
	return types
}

// The optional envelope uses the same typed creation value as inline creation.
func configEditCreationIncludeAction(action string) bool {
	return action == configEditAdd || action == configEditAppendWidget || action == configEditCreatePage
}

func configEditCreationIncludeValue(value any) (filename string, creation any, err error) {
	form, ok := value.([]any)
	if !ok || len(form) == 0 || form[0] != "new-include" {
		return "", value, nil
	}
	if len(form) != 3 {
		return "", nil, errConfigEditOperations
	}
	filename, ok = form[1].(string)
	if !ok || !configEditIncludeFilename.MatchString(filename) {
		return "", nil, errConfigEditOperations
	}
	return filename, form[2], nil
}

func buildConfigEditSequenceCandidate(document *configEditDocument, inputs *frozenConfigEditInputs, baseline *compiledConfigEdit, before *yaml.Node, operation configEditOperation) (*configEditCandidate, error) {
	selector := operation.selector
	filename, value, err := configEditCreationIncludeValue(operation.value)
	if err != nil || filename != "" && !configEditCreationIncludeAction(selector.structure) {
		return nil, errConfigEditOperations
	}
	operation.value = value
	if operation.value == nil || !configEditLayoutAction(selector.structure) && selector.structure != configEditAdd && selector.structure != configEditAppendWidget &&
		selector.structure != configEditAddItem && selector.structure != configEditAppendCollection && selector.structure != configEditAddNamedEntry &&
		!configEditProviderProfileAction(selector.structure) && !configEditWidgetTransferAction(selector.structure) &&
		!configEditMountpointAction(selector.structure) && operation.value != true {
		return nil, errConfigEditOperations
	}
	if selector.dashboardCount(baseline.config) > 1 && !selector.allowShared {
		return nil, errConfigEditOperations
	}
	plan, err := planConfigEditSequence(document, baseline.config, before, selector, operation.value)
	if err != nil {
		return nil, err
	}
	var creation *configEditChange
	if filename != "" {
		var fragment []byte
		plan.post, fragment, err = configEditExtractCreatedEntry(plan.post, filename)
		if err != nil {
			return nil, err
		}
		source := document.parsed.inspector.editFiles[plan.token.occurrence]
		creation, err = configEditCreateIncludeFile(inputs, baseline.config, source.path, filename, fragment)
		if err != nil {
			return nil, err
		}
	}
	parts := append([]configEditSequencePlan{plan}, plan.extra...)
	slices.SortStableFunc(parts, func(a, b configEditSequencePlan) int {
		if a.token.occurrence != b.token.occurrence {
			return a.token.occurrence - b.token.occurrence
		}
		return a.token.start - b.token.start
	})
	splices := make([]configEditSplice, 0, len(parts))
	changedLines, reorderedIncludes, removedIncludes := false, false, false
	for _, part := range parts {
		splices = append(splices, configEditSplice{part.token, string(part.post), true})
		changedLines = changedLines || part.changedLines || len(part.items) != len(part.sequence.Content)
		reorderedIncludes = reorderedIncludes || part.reordersIncludes
		removedIncludes = removedIncludes || part.removesIncludes
	}
	changes, err := document.spliceChanges(splices)
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, errConfigEditOperations
	}
	if creation != nil {
		if len(changes) != 1 {
			return nil, errConfigEditSource
		}
		changes = append([]configEditChange{*creation}, changes...)
	}
	compiled, err := inputs.compileSourceGraph(changes, changedLines, creation != nil || reorderedIncludes || removedIncludes)
	if err != nil {
		return nil, err
	}
	if reorderedIncludes && !configEditSameIncludeEdges(inputs.original, compiled.source) ||
		removedIncludes && !document.verifyRemovedIncludeEdges(compiled.source, parts) {
		return nil, errConfigEditSource
	}
	after, err := configEditSyntaxTree(compiled.expanded.Contents)
	digest := configEditSemanticDigest(before)
	for _, part := range parts {
		part.applySyntax()
	}
	if err != nil || !sameInspectorYAMLNode(before, after) {
		return nil, errConfigEditValidation
	}
	if reorderedIncludes || removedIncludes {
		// An include graph change uses the existing journaled graph transaction,
		// even when its only write is the common include parent.
		return &configEditCandidate{inputs: inputs, compiled: compiled, changes: changes, baseline: digest, graphEdit: true}, nil
	}
	candidate := newConfigEditCandidate(inputs, compiled, changes, digest)
	candidate.graphEdit = creation != nil
	return candidate, nil
}

func (plan configEditSequencePlan) applySyntax() {
	if plan.scalar != "" {
		plan.sequence.Value = plan.scalar
		return
	}
	plan.sequence.Content = plan.items
	if plan.expandEmptyCollection {
		plan.sequence.Style = 0
	}
	if plan.emptyCollection {
		plan.sequence.Style = yaml.FlowStyle
	}
	if plan.insertOwner != nil {
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: plan.insertKey}
		if configEditMappingKeyText(plan.insertKey) != plan.insertKey {
			key.Style = yaml.DoubleQuotedStyle
		}
		plan.insertOwner.Content = slices.Insert(plan.insertOwner.Content, plan.insertKeyIndex, key, plan.sequence)
	}
}
