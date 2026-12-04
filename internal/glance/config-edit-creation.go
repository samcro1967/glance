package glance

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Bound the creation tree independently of the number of edit operations.
// The HTTP body limit also applies to every nested form.
const (
	configEditCreationDepth = 4
	configEditCreationItems = 16
	configEditCreationNodes = 256
)

type configEditorCreationField struct {
	Name       string                      `json:"name"`
	Kind       string                      `json:"kind"`
	Default    any                         `json:"default"`
	Catalog    string                      `json:"catalog,omitempty"`
	Options    []string                    `json:"options,omitempty"`
	Required   bool                        `json:"required,omitempty"`
	NonEmpty   bool                        `json:"nonEmpty,omitempty"`
	Children   []configEditorCreationField `json:"children,omitempty"`
	Reason     string                      `json:"reason,omitempty"`
	namedOwner configEditorNamedMap
}

func configEditWidgetOwner(kind string, micro bool) reflect.Value {
	if micro {
		if descriptor, found := microWidgetRegistry[kind]; found {
			return reflect.ValueOf(descriptor.constructor())
		}
	} else if descriptor, found := widgetRegistry[kind]; found {
		return reflect.ValueOf(descriptor.constructor())
	}
	return reflect.Value{}
}

// Registry-backed collection fields use references to catalog entries, not a
// recursively expanded schema. This keeps metadata bounded even for containers
// that can themselves contain containers.
func configEditNestedWidgetCatalog(owner, collection reflect.Type) (string, []string) {
	if collection == reflect.TypeFor[microWidgets]() {
		return "micro", slices.Sorted(maps.Keys(microWidgetRegistry))
	}
	if collection != reflect.TypeFor[widgets]() {
		return "", nil
	}
	types := slices.Sorted(maps.Keys(widgetRegistry))
	return "widget", slices.DeleteFunc(types, func(kind string) bool {
		if kind == "status-bar" {
			return true
		}
		switch owner {
		case reflect.TypeFor[groupWidget]():
			return kind == "split-column"
		case reflect.TypeFor[stackWidget]():
			return kind == "split-column" || kind == "group" || kind == "stack"
		}
		return false
	})
}

// Catalog expansion visits each registered type at most once. Nested form
// references can be followed lazily by the UI, without recursive JSON trees.
func configEditAddCreationCatalog(catalog map[string][]configEditorCreationField, kind, name string, restrictedTemplates bool) {
	if kind == configEditWidgetDefaultsCatalog {
		catalog[kind+":"+name] = configEditWidgetDefaultCreationFields(name)
		return
	}
	key := kind + ":" + name
	if _, known := catalog[key]; known {
		return
	}
	fields := configEditCreationWidgetFields(name, kind == "micro", restrictedTemplates)
	catalog[key] = fields
	var visit func([]configEditorCreationField)
	visit = func(fields []configEditorCreationField) {
		for _, field := range fields {
			if field.Catalog != "" {
				for _, child := range field.Options {
					configEditAddCreationCatalog(catalog, field.Catalog, child, restrictedTemplates)
				}
			}
			visit(field.Children)
		}
	}
	visit(fields)
}

func configEditCreationWidgetFields(name string, micro, restrictedTemplates bool) []configEditorCreationField {
	fields := configEditCreationFields(configEditWidgetOwner(name, micro))
	if !restrictedTemplates || micro {
		return fields
	}
	switch name {
	case "html":
		fields = append(fields, configEditorCreationField{Name: "source", Kind: "restricted-template"})
	case "custom-api":
		for i := range fields {
			if fields[i].Name == "template" {
				fields[i].Kind = "restricted-template"
				fields[i].Reason = ""
			}
		}
		fields = append(fields, configEditorCreationField{Name: "expanded-template", Kind: "restricted-template"})
	}
	return fields
}

// Ordinary scalar elements use the same codecs as ordinary scalar fields.
// Named decoders, pointers and semantic annotations on collections are not
// inferred: their element grammar may differ from the underlying Go kind.
func configEditScalarItemField(typ reflect.Type) (configEditorCreationField, bool) {
	if typ.PkgPath() != "" || typ.Kind() == reflect.Pointer {
		return configEditorCreationField{}, false
	}
	kind := configEditorScalarField(typ, "value", configPropertyField{typeOf: typ})
	if kind == "" {
		return configEditorCreationField{}, false
	}
	return configEditorCreationField{Name: "value", Kind: kind, Required: true}, true
}

func configEditCreationFields(owner reflect.Value) []configEditorCreationField {
	return configEditCreationFieldsAt(owner, 0, make(map[reflect.Type]bool))
}

// Use the same reflected field policy for a new item as for an existing one.
// Structs and slices of structs are forms, not free-form YAML. A nil pointer
// is inspected using a zero value; no defaults are written by discovery.
func configEditCreationFieldsAt(owner reflect.Value, depth int, active map[reflect.Type]bool) []configEditorCreationField {
	owner = configEditorStructValue(owner)
	if !owner.IsValid() || depth > configEditCreationDepth || active[owner.Type()] {
		return nil
	}
	active[owner.Type()] = true
	defer delete(active, owner.Type())
	fields := configEditorFields()(owner.Type())
	var result []configEditorCreationField
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if name == "position" {
			continue
		} // Footer placement belongs to the destination.
		field := fields[name]
		if field.semantic == "existing-reddit-proxy" {
			continue // Creating a proxy mapping would override the inherited route.
		}
		if depth < configEditCreationDepth && !field.protected && field.replacement == "" {
			if catalog, types := configEditNestedWidgetCatalog(owner.Type(), configEditorValueType(field.typeOf)); catalog != "" {
				result = append(result, configEditorCreationField{Name: name, Kind: "widget-list", Catalog: catalog, Options: types, Required: field.required})
				continue
			}
		}
		if scalar, ok := readConfigEditorScalar(owner, name); ok {
			result = append(result, configEditorCreationField{Name: name, Kind: scalar.kind, Default: scalar.value,
				Options: scalar.options, Required: field.required})
			continue
		}
		if depth < configEditCreationDepth && configEditorFieldAllowed(name, field) && configEditorScalarField(owner.Type(), name, field) == "" {
			typ := configEditorValueType(field.typeOf)
			if field.semantic == "named-settings" && depth+1 < configEditCreationDepth {
				named, item, ok := configEditorNamedSettingsValue(reflect.Zero(typ))
				if ok {
					children := configEditCreationFieldsAt(reflect.New(item), depth+2, active)
					if len(children) != 0 {
						result = append(result, configEditorCreationField{Name: name, Kind: "named-list", Required: field.required, Children: configEditNamedEntryFields(children), namedOwner: named})
						continue
					}
				}
			}
			var children []configEditorCreationField
			kind := "mapping"
			if typ.Kind() == reflect.Slice {
				if item, ok := configEditScalarItemField(typ.Elem()); ok && field.semantic == "" && len(field.choices) == 0 {
					result = append(result, configEditorCreationField{Name: name, Kind: "scalar-list", Required: field.required, Children: []configEditorCreationField{item}})
					continue
				}
			}
			if typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Struct {
				typ, kind = typ.Elem(), "collection"
				children = configEditCreationFieldsAt(reflect.New(typ), depth+1, active)
			} else if typ.Kind() == reflect.Struct {
				if _, customMap := reflect.New(typ).Interface().(configPropertyMap); !customMap {
					children = configEditCreationFieldsAt(configEditorReadField(owner, field.index), depth+1, active)
				}
			}
			if len(children) != 0 {
				result = append(result, configEditorCreationField{Name: name, Kind: kind, Required: field.required, Children: children})
				continue
			}
		}
		// A required property with no representable input must not masquerade as
		// an optional setting or an empty form. The server rejects it too.
		if field.required {
			reason := "The editor has no control for this required value."
			if !configEditorFieldAllowed(name, field) {
				reason = "This required setting is managed by the configuration operator."
			} else if field.semantic == "monitor-site-link" {
				reason = "A new Monitor site needs an operator-approved request target."
			}
			result = append(result, configEditorCreationField{Name: name, Kind: "unavailable", Required: true, Reason: reason})
		}
	}
	return result
}

func configEditCreationLines(owner reflect.Value, pairs []any) ([]string, bool) {
	if !configEditorStructValue(owner).IsValid() || !validConfigEditCreationValue(pairs) {
		return nil, false
	}
	return configEditCreationMappingLines(configEditCreationFields(owner), pairs, 0)
}

// The wire format remains name/value pairs. A mapping value is another list
// of pairs; a collection value is a list of item pair lists. No arbitrary
// JSON objects or user-supplied YAML keys/indentation are accepted.
func validConfigEditCreationValue(value any) bool {
	nodes := 0
	var walk func(any, int) bool
	walk = func(value any, depth int) bool {
		nodes++
		if nodes > configEditCreationNodes || depth > 2*configEditCreationDepth+2 {
			return false
		}
		switch v := value.(type) {
		case []any:
			if len(v) > 1+configEditMaxOperations*2 {
				return false
			}
			for _, child := range v {
				if !walk(child, depth+1) {
					return false
				}
			}
			return true
		case bool, string, json.Number:
			return true
		default:
			return false
		}
	}
	return walk(value, 0)
}

func configEditCreationMappingLines(fields []configEditorCreationField, pairs []any, depth int) ([]string, bool) {
	return configEditCreationLinesWithPolicy(fields, pairs, depth, false)
}

func configEditCreationLinesWithPolicy(fields []configEditorCreationField, pairs []any, depth int, restrictedTemplates bool) ([]string, bool) {
	if depth > configEditCreationDepth || len(pairs)%2 != 0 || len(pairs) > configEditMaxOperations*2 {
		return nil, false
	}
	seen := make(map[string]bool, len(pairs)/2)
	var lines []string
	for i := 0; i < len(pairs); i += 2 {
		name, ok := pairs[i].(string)
		if !ok || name == "position" || seen[name] {
			return nil, false
		}
		index := slices.IndexFunc(fields, func(field configEditorCreationField) bool { return field.Name == name })
		if index < 0 {
			return nil, false
		}
		field := fields[index]
		seen[name] = true
		switch field.Kind {
		case "restricted-template":
			value, ok := pairs[i+1].(string)
			if !restrictedTemplates || !ok || !validConfigEditTemplate(value, name != "source", nil) {
				return nil, false
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return nil, false
			}
			lines = append(lines, name+": "+string(encoded))
		case "widget-list":
			values, ok := pairs[i+1].([]any)
			if !ok || depth >= configEditCreationDepth || len(values) > configEditCreationItems || field.Required && len(values) == 0 {
				return nil, false
			}
			if len(values) == 0 {
				lines = append(lines, name+": []")
				continue
			}
			lines = append(lines, name+":")
			for _, value := range values {
				item, ok := value.([]any)
				if !ok || len(item) == 0 {
					return nil, false
				}
				kind, ok := item[0].(string)
				if !ok || !slices.Contains(field.Options, kind) {
					return nil, false
				}
				owner := configEditWidgetOwner(kind, field.Catalog == "micro")
				if !owner.IsValid() {
					return nil, false
				}
				children, ok := configEditCreationLinesWithPolicy(configEditCreationWidgetFields(kind, field.Catalog == "micro", restrictedTemplates), item[1:], depth+1, restrictedTemplates)
				if !ok {
					return nil, false
				}
				lines = append(lines, "  - type: "+configEditMappingKeyText(kind))
				for _, child := range children {
					lines = append(lines, "    "+child)
				}
			}
		case "scalar-list":
			values, ok := pairs[i+1].([]any)
			if !ok || len(field.Children) != 1 || len(values) > configEditCreationItems || field.Required && len(values) == 0 {
				return nil, false
			}
			if len(values) == 0 {
				lines = append(lines, name+": []")
				continue
			}
			lines = append(lines, name+":")
			item := configEditorScalar{kind: field.Children[0].Kind, required: true}
			for _, value := range values {
				encoded, ok := item.encode(value, 0)
				if !ok {
					return nil, false
				}
				lines = append(lines, "  - "+encoded)
			}
		case "named-list":
			items, ok := pairs[i+1].([]any)
			if !ok || depth+1 >= configEditCreationDepth || len(items) == 0 || len(items) > configEditCreationItems {
				return nil, false
			}
			entryNames := make(map[string]bool, len(items))
			lines = append(lines, name+":")
			for _, item := range items {
				entryName, settings, ok := configEditNamedEntryValue(item)
				if !ok || entryNames[entryName] || !configEditorNamedSettingsKey(field.namedOwner, entryName) {
					return nil, false
				}
				children, ok := configEditCreationLinesWithPolicy(field.Children[1].Children, settings, depth+2, restrictedTemplates)
				if !ok || len(children) == 0 {
					return nil, false
				}
				entryNames[entryName] = true
				lines = append(lines, "  "+configEditMappingKeyText(entryName)+":")
				for _, child := range children {
					lines = append(lines, "    "+child)
				}
			}
		case "mapping", "collection":
			values, ok := pairs[i+1].([]any)
			if !ok {
				return nil, false
			}
			if field.Kind == "mapping" {
				children, ok := configEditCreationLinesWithPolicy(field.Children, values, depth+1, restrictedTemplates)
				if !ok || field.NonEmpty && len(children) == 0 {
					return nil, false
				}
				if len(children) == 0 {
					lines = append(lines, name+": {}")
					continue
				}
				lines = append(lines, name+":")
				for _, child := range children {
					lines = append(lines, "  "+child)
				}
			} else {
				if len(values) > configEditCreationItems || field.Required && len(values) == 0 {
					return nil, false
				}
				if len(values) == 0 {
					lines = append(lines, name+": []")
					continue
				}
				lines = append(lines, name+":")
				for _, item := range values {
					itemPairs, ok := item.([]any)
					if !ok {
						return nil, false
					}
					children, ok := configEditCreationLinesWithPolicy(field.Children, itemPairs, depth+1, restrictedTemplates)
					if !ok {
						return nil, false
					}
					if len(children) == 0 {
						lines = append(lines, "  - {}")
						continue
					}
					lines = append(lines, "  - "+children[0])
					for _, child := range children[1:] {
						lines = append(lines, "    "+child)
					}
				}
			}
		default:
			scalar := configEditorScalar{kind: field.Kind, options: field.Options, required: field.Required}
			encoded, ok := scalar.encode(pairs[i+1], 0)
			if !ok {
				return nil, false
			}
			lines = append(lines, name+": "+encoded)
		}
	}
	for _, field := range fields {
		if field.Required && (!seen[field.Name] || field.Kind == "unavailable") {
			return nil, false
		}
	}
	return lines, true
}

// A nested definition can be removed only if every node is an ordinary
// literal representable by the typed creation form. Source geometry and
// raw/expanded equality are still required by the sequence planner.
func configEditCreationLiteral(node *yaml.Node, fields []configEditorCreationField, depth int, restrictedTemplates bool) bool {
	if depth > configEditCreationDepth || !directConfigEditorMapping(node) || node.Style != 0 || !configEditCreationUnadorned(node) {
		return false
	}
	seen := make(map[string]bool)
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		index := slices.IndexFunc(fields, func(f configEditorCreationField) bool { return f.Name == key.Value })
		if index < 0 || seen[key.Value] || !configEditCreationUnadorned(key) || !configEditCreationUnadorned(value) {
			return false
		}
		seen[key.Value] = true
		field := fields[index]
		switch field.Kind {
		case "mapping":
			if !configEditCreationLiteral(value, field.Children, depth+1, restrictedTemplates) {
				return false
			}
		case "named-list":
			if !directConfigEditorMapping(value) || value.Style != 0 || len(value.Content) == 0 || len(value.Content) > 2*configEditCreationItems {
				return false
			}
			for j := 0; j < len(value.Content); j += 2 {
				entry, settings := value.Content[j], value.Content[j+1]
				if !configEditCreationUnadorned(entry) || !configEditorNamedSettingsKey(field.namedOwner, entry.Value) ||
					len(settings.Content) == 0 || !configEditCreationLiteral(settings, field.Children[1].Children, depth+2, restrictedTemplates) {
					return false
				}
			}
		case "collection", "scalar-list", "widget-list":
			if value.Kind != yaml.SequenceNode || value.Style != 0 || len(value.Content) > configEditCreationItems || len(value.Content) == 0 {
				return false
			}
			for _, item := range value.Content {
				switch field.Kind {
				case "collection":
					if !configEditCreationLiteral(item, field.Children, depth+1, restrictedTemplates) {
						return false
					}
				case "scalar-list":
					if len(field.Children) != 1 || !configEditCreationLiteralScalar(item, field.Children[0]) {
						return false
					}
				case "widget-list":
					_, kind := configEditMappingValue(item, "type")
					if kind == nil || !slices.Contains(field.Options, kind.Value) || !configEditCreationLiteralWidget(item, kind.Value, field.Catalog == "micro", depth+1, false, restrictedTemplates) {
						return false
					}
				}
			}
		case "restricted-template":
			if !restrictedTemplates || value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" ||
				value.Style & ^(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle) != 0 ||
				!validConfigEditTemplate(value.Value, field.Name != "source", nil) {
				return false
			}
		default:
			if !configEditCreationLiteralScalar(value, field) {
				return false
			}
		}
	}
	for _, field := range fields {
		if field.Required && (!seen[field.Name] || field.Kind == "unavailable") {
			return false
		}
	}
	return true
}

func configEditCreationUnadorned(node *yaml.Node) bool {
	return node != nil && node.Anchor == "" && node.HeadComment == "" && node.LineComment == "" && node.FootComment == "" && node.Style&yaml.TaggedStyle == 0
}

func configEditCreationLiteralScalar(node *yaml.Node, field configEditorCreationField) bool {
	if !configEditCreationUnadorned(node) || node.Kind != yaml.ScalarNode || node.Style & ^(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle) != 0 {
		return false
	}
	var value any
	switch node.ShortTag() {
	case "!!str":
		value = node.Value
	case "!!bool":
		var b bool
		if node.Decode(&b) != nil {
			return false
		}
		value = b
		if field.Kind == "docker-label-flag" {
			value = strconv.FormatBool(b)
		}
	case "!!int":
		var n int64
		if node.Decode(&n) != nil {
			return false
		}
		value = json.Number(strconv.FormatInt(n, 10))
	case "!!float":
		var n float64
		if node.Decode(&n) != nil {
			return false
		}
		value = json.Number(strconv.FormatFloat(n, 'g', -1, 64))
	default:
		return false
	}
	_, ok := (configEditorScalar{kind: field.Kind, options: field.Options, required: field.Required}).encode(value, 0)
	return ok
}

func configEditCreationLiteralWidget(node *yaml.Node, kind string, micro bool, depth int, footer, restrictedTemplates bool) bool {
	if !directConfigEditorMapping(node) || !configEditCreationUnadorned(node) {
		return false
	}
	owner := configEditWidgetOwner(kind, micro)
	if !owner.IsValid() {
		return false
	}
	fields := configEditCreationWidgetFields(kind, micro, restrictedTemplates)
	// Position belongs to the footer destination, not to a user creation
	// form. Prove the generated placement when removing a nested entry.
	// The canonical footer decoder independently checks uniqueness and max-per-side.
	if footer {
		_, position := configEditMappingValue(node, "position")
		var n int
		if !micro || position == nil || position.ShortTag() != "!!int" || position.Decode(&n) != nil || n < 1 || n > maxFooterMicroWidgetsPerSide {
			return false
		}
		fields = append(fields, configEditorCreationField{Name: "position", Kind: "integer", Required: true})
	}
	fields = append(fields, configEditorCreationField{Name: "type", Kind: "text", Options: []string{kind}, Required: true})
	return configEditCreationLiteral(node, fields, depth, restrictedTemplates)
}

func configEditCollectionDestination(c *config, tree *yaml.Node, selector configEditSelector) ([]configEditStep, reflect.Value) {
	if len(selector.parts) == 0 {
		return nil, reflect.Value{}
	}
	var path []configEditStep
	var owner reflect.Value
	if selector.scope == configEditorGlobalScope {
		// Decorations are ordinary presentation settings. Other global
		// collections (security, identity, defaults and widget placement)
		// keep their dedicated operations and policies.
		if selector.parts[0].key != "decorations" {
			return nil, reflect.Value{}
		}
		owner = reflect.ValueOf(c)
	} else {
		location, widget, _ := selector.widgetLocation(c)
		path = configEditWidgetSourcePath(widget, tree, location)
		if widget == nil || len(path) == 0 {
			return nil, reflect.Value{}
		}
		owner = reflect.ValueOf(widget)
	}
	list := reflect.Indirect(configEditorReflectOwner(owner, selector.parts))
	if !list.IsValid() || list.Kind() != reflect.Slice {
		return nil, reflect.Value{}
	}
	if _, scalar := configEditScalarItemField(list.Type().Elem()); !scalar && configEditorValueType(list.Type().Elem()).Kind() != reflect.Struct {
		return nil, reflect.Value{}
	}
	return append(path, selector.parts...), list
}

func planConfigEditCollectionAppend(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	path, list := configEditCollectionDestination(c, tree, selector)
	if path == nil {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	var lines []string
	if item, scalar := configEditScalarItemField(list.Type().Elem()); scalar {
		// The form uses the same name/value envelope as a mapping item,
		// but the inserted YAML node is a scalar, never a fabricated map.
		lines = []string{`"placeholder"`}
		if value != nil {
			values, ok := value.([]any)
			if !ok || len(values) != 3 || values[0] != "item" || values[1] != item.Name {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			encoded, ok := (configEditorScalar{kind: item.Kind, required: true}).encode(values[2], 0)
			if !ok {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			lines = []string{encoded}
		}
		if raw := configEditOwner(d.root, path); raw != nil && raw.Style == yaml.FlowStyle {
			return d.planConfigEditScalarFlowList(tree, path, list.Type().Elem(), list.Len(), -1, lines[0], value != nil)
		}
		return d.planConfigEditListAppend(tree, path, list.Len(), lines, func(node *yaml.Node) (configEditToken, bool) {
			return d.collectionEntry(node, list.Type().Elem(), true)
		}, value != nil)
	}
	// Existing pointer-to-struct entries retain their established item
	// operations; creation still requires the supported concrete struct shape.
	if list.Type().Elem().Kind() != reflect.Struct {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if value != nil {
		values, valid := value.([]any)
		if !valid || len(values) < 3 || values[0] != "item" {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		lines, valid = configEditCreationLines(reflect.New(list.Type().Elem()), values[1:])
		if !valid {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	} else {
		lines = []string{"placeholder: value"}
	}
	return d.planConfigEditListAppend(tree, path, list.Len(), lines, func(node *yaml.Node) (configEditToken, bool) {
		return d.collectionEntry(node, list.Type().Elem(), true)
	}, value != nil)
}
