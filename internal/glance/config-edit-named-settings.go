package glance

import (
	"bytes"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Named settings require an explicit identity policy, not just a Go map
// with string keys. The typed entry and creation form are discovered from
// the existing scanner and ordered map; unknown map semantics stay read-only.
const configEditWidgetDefaultsCatalog = "widget-defaults"

func configEditWidgetDefaultsPath(selector configEditSelector, path []configEditStep) bool {
	return selector.scope == configEditorGlobalScope && len(path) == 2 &&
		path[0].key == "widget-defaults" && path[1].key == "types"
}

func configEditWidgetDefaultCreationFields(name string) []configEditorCreationField {
	if _, ok := widgetRegistry[name]; !ok {
		return nil
	}
	fields := configEditNamedSettingsFields(reflect.TypeFor[widgetDefaultValues]())
	fields = slices.DeleteFunc(fields, func(field configEditorCreationField) bool {
		return !configEditorDefaultFieldAllowed([]configEditStep{{key: "types"}, {key: name}}, field.Name)
	})
	return fields
}

func configEditWidgetDefaultChoices(c *config) []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(widgetRegistry)) {
		if _, exists := c.WidgetDefaults.Types[name]; !exists && len(configEditWidgetDefaultCreationFields(name)) != 0 {
			names = append(names, name)
		}
	}
	return names
}

type configEditWidgetDefaultsMap map[string]widgetDefaultValues

func (entries configEditWidgetDefaultsMap) configEditorNamedValues(visit func(string, reflect.Value) bool) bool {
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if !visit(name, reflect.ValueOf(entries[name])) {
			return false
		}
	}
	return true
}

func (entries configEditWidgetDefaultsMap) configEditorNamedValue(name string) reflect.Value {
	if value, ok := entries[name]; ok {
		return reflect.ValueOf(value)
	}
	return reflect.Value{}
}

func configEditNamedSettingsOwner(c *config, selector configEditSelector, path []configEditStep) (configEditorNamedMap, reflect.Type, bool) {
	if len(path) == 0 {
		return nil, nil, false
	}
	if configEditWidgetDefaultsPath(selector, path) {
		return configEditWidgetDefaultsMap(c.WidgetDefaults.Types), reflect.TypeFor[widgetDefaultValues](), true
	}
	var root reflect.Value
	if selector.scope == configEditorGlobalScope && selector.region == "" && len(selector.widgets) == 0 && configEditorGlobalProperty(path[0].key) {
		root = reflect.ValueOf(c)
	} else if selector.region != "" && len(selector.widgets) > 0 {
		_, item, _ := selector.widgetLocation(c)
		if item == nil {
			return nil, nil, false
		}
		root = reflect.ValueOf(item)
	} else {
		return nil, nil, false
	}
	owner := configEditorStructValue(configEditorReflectOwner(root, path[:len(path)-1]))
	if !owner.IsValid() {
		return nil, nil, false
	}
	key := path[len(path)-1].key
	field, ok := configEditorFields()(owner.Type())[key]
	if !ok || !configEditorHasNamedSettings(field) || !configEditorFieldAllowed(key, field) {
		return nil, nil, false
	}
	return configEditorNamedSettingsValue(configEditorReadField(owner, field.index))
}

func configEditExistingNamedEntry(c *config, selector configEditSelector) bool {
	if len(selector.parts) < 2 {
		return false
	}
	named, _, ok := configEditNamedSettingsOwner(c, selector, selector.parts[:len(selector.parts)-1])
	_, leavesOnly := named.(configEditorNamedLeafMap)
	return ok && leavesOnly
}

func configEditNamedSettingsName(selector configEditSelector, named configEditorNamedMap, name string) bool {
	if len(selector.parts) >= 2 && configEditWidgetDefaultsPath(selector, selector.parts[:2]) {
		_, ok := widgetRegistry[name]
		return ok
	}
	if !configEditorNamedSettingsKey(named, name) {
		return false
	}
	if selector.scope == configEditorGlobalScope && len(selector.parts) >= 2 && selector.parts[0].key == "theme" && selector.parts[1].key == "presets" {
		return name != "default" && name != builtInDarkThemeKey && name != builtInLightThemeKey
	}
	return true
}

func configEditNamedSettingsSelectors(c *config, selector configEditSelector, limit int) []configEditSelector {
	if limit <= 0 {
		return nil
	}
	named, _, ok := configEditNamedSettingsOwner(c, selector, selector.parts)
	if _, leavesOnly := named.(configEditorNamedLeafMap); !ok || leavesOnly {
		return nil
	}
	selector.property, selector.structure = configEditAddNamedEntry, configEditAddNamedEntry
	selectors := []configEditSelector{selector}
	named.configEditorNamedValues(func(key string, _ reflect.Value) bool {
		if len(selectors) >= limit {
			return false
		}
		if configEditNamedSettingsName(selector, named, key) {
			entry := selector
			entry.parts = append(slices.Clone(selector.parts), configEditStep{key: key})
			entry.property, entry.structure = configEditRemoveNamedEntry, configEditRemoveNamedEntry
			selectors = append(selectors, entry)
		}
		return true
	})
	return selectors
}

func configEditNamedSettingsCreationFields(c *config, selector configEditSelector) []configEditorCreationField {
	named, item, ok := configEditNamedSettingsOwner(c, selector, selector.parts)
	if _, leavesOnly := named.(configEditorNamedLeafMap); !ok || leavesOnly {
		return nil
	}
	children := configEditNamedSettingsFields(item)
	if len(children) == 0 {
		return nil
	}
	return configEditNamedEntryFields(children)
}

func configEditNamedEntryFields(children []configEditorCreationField) []configEditorCreationField {
	return []configEditorCreationField{{Name: "name", Kind: "text", Required: true}, {Name: "settings", Kind: "mapping", Required: true, NonEmpty: true, Children: children}}
}

func configEditNamedEntryValue(value any) (string, []any, bool) {
	pairs, ok := value.([]any)
	if !ok || len(pairs) != 4 || pairs[0] != "name" || pairs[2] != "settings" {
		return "", nil, false
	}
	name, nameOK := pairs[1].(string)
	settings, settingsOK := pairs[3].([]any)
	return name, settings, nameOK && settingsOK
}

// Keep preset forms within the block-map planner's reversible surface. An
// explicitly included nested mapping must contain a setting; otherwise it
// would create a flow mapping that neither leaf insertion nor removal proves.
func configEditNamedSettingsFields(item reflect.Type) []configEditorCreationField {
	fields := configEditCreationFields(reflect.New(item))
	var requireSettings func([]configEditorCreationField)
	requireSettings = func(fields []configEditorCreationField) {
		for i := range fields {
			if fields[i].Kind == "mapping" {
				fields[i].NonEmpty = true
				requireSettings(fields[i].Children)
			}
		}
	}
	requireSettings(fields)
	return fields
}

func planConfigEditNamedSettings(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	path := selector.parts
	minimum := 1
	if selector.scope != configEditorGlobalScope {
		location, item, _ := selector.widgetLocation(c)
		if item == nil || len(location) == 0 {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		location = configEditWidgetSourcePath(item, tree, location)
		if len(location) == 0 {
			return configEditSequencePlan{}, errConfigEditSource
		}
		minimum = len(location) + len(path) - 1
		path = append(slices.Clone(location), path...)
	}
	if selector.structure == configEditRemoveNamedEntry {
		if len(selector.parts) < 2 || value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		name := path[len(path)-1].key
		named, _, ok := configEditNamedSettingsOwner(c, selector, selector.parts[:len(selector.parts)-1])
		if _, leavesOnly := named.(configEditorNamedLeafMap); !ok || leavesOnly || !configEditNamedSettingsName(selector, named, name) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		owner := named.configEditorNamedValue(name)
		if !owner.IsValid() || !configEditNamedSettingsLiteral(owner, configEditOwner(d.root, path), 0) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan, err := d.planConfigEditNamedSettingsRemoval(tree, path, minimum)
		if err == nil {
			return plan, nil
		}
		return d.planConfigEditLastNamedEntryRemoval(tree, path)
	}
	named, item, ok := configEditNamedSettingsOwner(c, selector, selector.parts)
	if _, leavesOnly := named.(configEditorNamedLeafMap); !ok || leavesOnly || selector.structure != configEditAddNamedEntry {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	name := "editor-new-preset"
	defaults := configEditWidgetDefaultsPath(selector, selector.parts)
	var lines []string
	if value != nil {
		pairs, ok := value.([]any)
		if defaults {
			if !ok || len(pairs) < 3 || !validConfigEditCreationValue(pairs) {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			name, ok = pairs[0].(string)
			if !ok || named.configEditorNamedValue(name).IsValid() {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			lines, ok = configEditCreationMappingLines(configEditWidgetDefaultCreationFields(name), pairs[1:], 0)
			if !ok || len(lines) == 0 {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			return d.planConfigEditNamedSettingsInsertion(tree, path, name, lines, true)
		}
		if !ok || len(pairs) != 5 || pairs[0] != "item" || !validConfigEditCreationValue(pairs) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		var settings []any
		name, settings, ok = configEditNamedEntryValue(pairs[1:])
		if !ok || !configEditNamedSettingsName(selector, named, name) || named.configEditorNamedValue(name).IsValid() {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		lines, ok = configEditCreationMappingLines(configEditNamedSettingsFields(item), settings, 0)
		if !ok || len(lines) == 0 {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	}
	return d.planConfigEditNamedSettingsInsertion(tree, path, name, lines, value != nil)
}

// If removing the final definition would consume an enclosing key or comment
// without proof of ownership, preserve the mapping as an explicit empty map.
func (d *configEditDocument) planConfigEditLastNamedEntryRemoval(tree *yaml.Node, path []configEditStep) (configEditSequencePlan, error) {
	parent, name := path[:len(path)-1], path[len(path)-1].key
	raw, expanded := configEditOwner(d.root, parent), configEditOwner(tree, parent)
	if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) || raw.Style != 0 || len(raw.Content) != 2 || !sameInspectorYAMLNode(raw, expanded) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	key, value := configEditMappingValue(raw, name)
	token, ok := d.namedSettingsEntryBounds(key, value)
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	first, err := d.token(key)
	if err != nil || first.occurrence != token.occurrence || first.start < token.start {
		return configEditSequencePlan{}, errConfigEditSource
	}
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	ending := "\n"
	if bytes.HasSuffix(source[token.start:token.end], []byte("\r\n")) {
		ending = "\r\n"
	}
	return configEditSequencePlan{token: token, sequence: expanded, emptyCollection: true,
		post: append(bytes.Clone(source[token.start:first.start]), "{}"+ending...)}, nil
}

// Insert a new typed mapping entry at a verified block boundary. The same
// missing-parent proof used by scalar editing establishes absent ancestors.
// An empty flow map can become a block map after its delimiters are proven.
// Nonempty flow maps remain restricted.
func (d *configEditDocument) planConfigEditNamedSettingsInsertion(tree *yaml.Node, path []configEditStep, name string, lines []string, stage bool) (configEditSequencePlan, error) {
	raw, expanded := configEditOwner(d.root, path), configEditOwner(tree, path)
	keys := []string{name}
	if raw == nil && expanded == nil {
		property, ok := d.missingMapping(path, tree, name, configEditorScalar{})
		if !ok || len(property.missing) > len(path) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		keys = append([]string{property.field}, property.missing...)
		parent := path[:len(path)-len(property.missing)]
		raw, expanded = configEditOwner(d.root, parent), property.owner
	}
	if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) || len(raw.Content) != len(expanded.Content) || len(raw.Content) >= 2*configInspectorMaxNodes {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if stage {
		a, _ := configEditMappingValue(raw, keys[0])
		b, _ := configEditMappingValue(expanded, keys[0])
		if a != nil || b != nil {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	}
	plan := configEditSequencePlan{sequence: expanded}
	var indent, ending string
	var ok bool
	index := 0
	if len(path) > 0 && raw.Style == yaml.FlowStyle && sameInspectorYAMLNode(raw, expanded) {
		parent, name := path[:len(path)-1], path[len(path)-1].key
		rawOwner, expandedOwner := configEditOwner(d.root, parent), configEditOwner(tree, parent)
		key, _ := configEditMappingValue(rawOwner, name)
		other, _ := configEditMappingValue(expandedOwner, name)
		if key == nil || other == nil || !sameInspectorYAMLNode(key, other) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.token, plan.post, indent, ending, ok = d.emptyBlockCollection(key, raw)
		plan.expandEmptyCollection = true
		// The suffix aliases the original file. Appending must not alter it.
		plan.post = bytes.Clone(plan.post)
	} else {
		plan.token, indent, ending, ok = d.mappingInsert(raw, expanded)
		if ok {
			index = 2
		} else {
			plan.token, indent, ending, ok = d.mappingInsertBefore(raw, expanded)
		}
	}
	if !ok || index > len(expanded.Content) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if !stage {
		return plan, nil
	}
	var entry []string
	depth := ""
	for _, key := range keys {
		entry = append(entry, depth+configEditMappingKeyText(key)+":")
		depth += "  "
	}
	for _, line := range lines {
		entry = append(entry, depth+line)
	}
	var parsed yaml.Node
	if yaml.Unmarshal([]byte(strings.Join(entry, "\n")), &parsed) != nil || len(parsed.Content) != 1 || !directConfigEditorMapping(parsed.Content[0]) || len(parsed.Content[0].Content) != 2 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	plan.items = slices.Insert(slices.Clone(expanded.Content), index, parsed.Content[0].Content...)
	for _, line := range entry {
		plan.post = append(plan.post, indent+line+ending...)
	}
	return plan, nil
}

// The entire removed definition must be ordinary typed settings. Protected,
// unknown, substituted or commented settings cannot be silently deleted.
func configEditNamedSettingsLiteral(owner reflect.Value, node *yaml.Node, depth int) bool {
	owner = configEditorStructValue(owner)
	if !owner.IsValid() || !directConfigEditorMapping(node) || node.Style != 0 || len(node.Content) == 0 || depth > configEditCreationDepth || node.HeadComment != "" || node.LineComment != "" || node.FootComment != "" {
		return false
	}
	fields := configEditorFields()(owner.Type())
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		field, known := fields[key.Value]
		if !known || !configEditorFieldAllowed(key.Value, field) || key.HeadComment != "" || key.LineComment != "" || key.FootComment != "" || value.HeadComment != "" || value.LineComment != "" || value.FootComment != "" {
			return false
		}
		if scalar, ok := readConfigEditorScalar(owner, key.Value); ok {
			if !configEditScalarNode(value, configEditTypedValue{scalar.kind, scalar.value}) {
				return false
			}
		} else if field.semantic == "named-settings" {
			named, _, ok := configEditorNamedSettingsValue(configEditorReadField(owner, field.index))
			if !ok || !directConfigEditorMapping(value) || value.Style != 0 || len(value.Content) == 0 {
				return false
			}
			for j := 0; j < len(value.Content); j += 2 {
				k, v := value.Content[j], value.Content[j+1]
				if !configEditorNamedSettingsKey(named, k.Value) || k.HeadComment != "" || k.LineComment != "" || k.FootComment != "" || !configEditNamedSettingsLiteral(named.configEditorNamedValue(k.Value), v, depth+1) {
					return false
				}
			}
		} else if !configEditNamedSettingsLiteral(configEditorReadField(owner, field.index), value, depth+1) {
			return false
		}
	}
	return true
}

// Prove a complete, comment-free physical mapping entry before removal.
// As with sequence entries, every intervening source line must belong to
// one occurrence and the exact slice must parse to just the selected entry.
func (d *configEditDocument) namedSettingsEntryBounds(key, value *yaml.Node) (configEditToken, bool) {
	if key == nil || value == nil || key.HeadComment != "" || key.LineComment != "" || key.FootComment != "" || value.HeadComment != "" || value.LineComment != "" || value.FootComment != "" {
		return configEditToken{}, false
	}
	first, err := d.token(key)
	if err != nil {
		return configEditToken{}, false
	}
	last, ok := d.lastStructuralToken(value, true, func(string) bool { return true }, 0)
	if !ok || last.Line <= key.Line || last.Line > len(d.lines) {
		return configEditToken{}, false
	}
	source := d.parsed.inspector.editFiles[first.occurrence].contents
	start := d.parsed.editLines[key.Line-1].offset
	if len(bytes.TrimSpace(source[start:first.start])) != 0 {
		return configEditToken{}, false
	}
	end := start
	for index := key.Line - 1; index < last.Line; index++ {
		line, edit := d.lines[index], d.parsed.editLines[index]
		if int(d.parsed.inspectorOccurrences[index]) != first.occurrence || edit.offset != end || edit.indent > len(line) || len(bytes.TrimSpace(line)) == 0 || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			return configEditToken{}, false
		}
		next := end + len(line) - edit.indent
		if next >= len(source) || !bytes.Equal(source[end:next], line[edit.indent:]) {
			return configEditToken{}, false
		}
		if source[next] == '\r' {
			next++
		}
		if next >= len(source) || source[next] != '\n' {
			return configEditToken{}, false
		}
		end = next + 1
	}
	var parsed yaml.Node
	if yaml.Unmarshal(source[start:end], &parsed) != nil || len(parsed.Content) != 1 || !directConfigEditorMapping(parsed.Content[0]) || len(parsed.Content[0].Content) != 2 || !sameInspectorYAMLNode(parsed.Content[0].Content[0], key) || !sameInspectorYAMLNode(parsed.Content[0].Content[1], value) {
		return configEditToken{}, false
	}
	return configEditToken{first.occurrence, start, end}, true
}

// Removing the last named entry explicitly removes now-empty ordinary
// parent mappings as well. Never collapse a parent that contains siblings
// or whose complete physical extent or comments cannot be established.
func (d *configEditDocument) planConfigEditNamedSettingsRemoval(tree *yaml.Node, path []configEditStep, minimum int) (configEditSequencePlan, error) {
	for len(path) > 0 {
		parent, name := path[:len(path)-1], path[len(path)-1].key
		raw, expanded := configEditOwner(d.root, parent), configEditOwner(tree, parent)
		if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) || raw.Style != 0 || expanded.Style != 0 || len(raw.Content) != len(expanded.Content) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		key, value := configEditMappingValue(raw, name)
		other, compiled := configEditMappingValue(expanded, name)
		if key == nil || value == nil || other == nil || compiled == nil || !sameInspectorYAMLNode(key, other) || !sameInspectorYAMLNode(value, compiled) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		if len(raw.Content) == 2 {
			// Climbing is permitted only through the one explicitly named
			// settings path, not through another independently named entry.
			if len(path) <= minimum || key.HeadComment != "" || key.LineComment != "" || key.FootComment != "" || value.HeadComment != "" || value.LineComment != "" || value.FootComment != "" {
				return configEditSequencePlan{}, errConfigEditSource
			}
			path = parent
			continue
		}
		token, ok := d.namedSettingsEntryBounds(key, value)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		index := slices.Index(expanded.Content, other)
		if index < 0 || index%2 != 0 || index+1 >= len(expanded.Content) || expanded.Content[index+1] != compiled {
			return configEditSequencePlan{}, errConfigEditSource
		}
		return configEditSequencePlan{token: token, sequence: expanded, items: slices.Delete(slices.Clone(expanded.Content), index, index+2)}, nil
	}
	return configEditSequencePlan{}, errConfigEditSource
}
