package glance

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	glanceDocs "github.com/samcro1967/glance/docs"
	"gopkg.in/yaml.v3"
)

type configInspectorProperty struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Exposure    string `json:"exposure"`
	Replacement string `json:"replacement,omitempty"`
}

type configInspectorType struct {
	Type        string                    `json:"type"`
	Kind        string                    `json:"kind"`
	Description string                    `json:"description,omitempty"`
	Properties  []configInspectorProperty `json:"properties"`
}

var inspectorDescriptionLink = regexp.MustCompile(`\[([^\]\n]+)\]\([^\n)]+\)`)

func widgetDocumentationName(name string) string {
	if documentation := widgetRegistry[name].documentation; documentation != "" {
		return documentation
	}
	return name
}

func inspectorWidgetDescription(name string) string {
	data, err := glanceDocs.Files.ReadFile("widgets/" + name + ".md")
	if err != nil {
		return ""
	}
	for paragraph := range strings.SplitSeq(string(data), "\n\n") {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" || strings.HasPrefix(paragraph, "# ") || strings.HasPrefix(paragraph, "[Widgets]") {
			continue
		}
		if strings.HasPrefix(paragraph, "#") || strings.HasPrefix(paragraph, "```") || strings.HasPrefix(paragraph, "<") {
			return ""
		}
		paragraph = inspectorDescriptionLink.ReplaceAllString(paragraph, "$1")
		paragraph = strings.Join(strings.Fields(strings.ReplaceAll(paragraph, "`", "")), " ")
		if text := []rune(paragraph); len(text) > 220 {
			return strings.TrimSpace(string(text[:219])) + "…"
		}
		return paragraph
	}
	return ""
}

type configInspectorField struct {
	Name      string                   `json:"name"`
	State     string                   `json:"state"`
	Value     *string                  `json:"value,omitempty"`
	Effective *string                  `json:"effective,omitempty"`
	Origin    string                   `json:"origin,omitempty"`
	Source    *configInspectorLocation `json:"source,omitempty"`
}

var configInspectorWidgetFields = map[string]string{
	"title": "label", "hide-header": "boolean", "limit": "integer", "position": "integer",
	"collapse-after": "integer", "collapse-after-rows": "integer", "max-columns": "integer",
	"mode": "status-mode", "speed": "status-speed", "new-tab": "boolean",
}

var configInspectorPageFields = map[string]string{
	"name": "label", "width": "page-width", "desktop-navigation-width": "page-width",
	"show-mobile-header": "boolean", "hide-desktop-navigation": "boolean", "propagate-degraded-status": "boolean", "center-vertically": "boolean",
}

func inspectorWidgetFieldKind(widgetType, name string) string {
	if widgetType == "rss" && (name == "include" || name == "exclude") {
		return "rss-filter-list"
	}
	if (name == "mode" || name == "speed") && widgetType != "status-bar" {
		return ""
	}
	return configInspectorWidgetFields[name]
}

var configInspectorSchema = sync.OnceValue(func() []configInspectorType {
	scanner := configPropertyScanner{fields: make(map[reflect.Type]map[string]configPropertyField)}
	schema := make([]configInspectorType, 0, len(widgetRegistry)+len(microWidgetRegistry))
	appendType := func(name, kind string, widgetType reflect.Type) {
		documentation := name
		if kind == "widget" {
			documentation = widgetDocumentationName(name)
		}
		descriptor := configInspectorType{Type: name, Kind: kind, Description: inspectorWidgetDescription(documentation)}
		fields := scanner.structFields(widgetType.Elem())
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			field := fields[key]
			exposure := "opaque"
			if inspectorWidgetFieldKind(name, key) != "" {
				exposure = "allowlisted"
			}
			t := field.typeOf
			for t.Kind() == reflect.Pointer {
				t = t.Elem()
			}
			descriptor.Properties = append(descriptor.Properties, configInspectorProperty{
				Name: key, Kind: t.Kind().String(), Exposure: exposure, Replacement: field.replacement,
			})
		}
		schema = append(schema, descriptor)
	}
	for _, name := range slices.Sorted(maps.Keys(widgetRegistry)) {
		appendType(name, "widget", reflect.TypeOf(widgetRegistry[name].constructor()))
	}
	for _, name := range slices.Sorted(maps.Keys(microWidgetRegistry)) {
		appendType(name, "micro", reflect.TypeOf(microWidgetRegistry[name].constructor()))
	}
	return schema
})

func (b *configInspectorBuilder) configuredField(name, kind string, key, node *yaml.Node) configInspectorField {
	field := configInspectorField{Name: name, State: "redacted", Source: b.location(node)}
	if kind == "rss-filter-list" {
		if !b.safeScalar(key) || node == nil || node.Kind != yaml.SequenceNode || node.Anchor != "" || len(node.Content) > 100 {
			return field
		}
		values := make([]string, 0, len(node.Content))
		for _, entry := range node.Content {
			if !b.safeScalar(entry) || entry.ShortTag() != "!!str" || validateRSSFilterRules([]string{entry.Value}, nil) != nil || strings.Contains(entry.Value, "${") {
				return field
			}
			values = append(values, entry.Value)
		}
		encoded, err := json.Marshal(values)
		if err == nil {
			value := string(encoded)
			field.State, field.Value = "configured", &value
		}
		return field
	}
	if !b.safeScalar(key) || !b.safeScalar(node) {
		return field
	}
	value := node.Value
	valid := false
	switch kind {
	case "label":
		valid = node.Tag == "!!str" && (value == "" || inspectorLabel(node, "") != "")
	case "boolean":
		var decoded bool
		valid = node.Tag == "!!bool" && node.Decode(&decoded) == nil
		value = strconv.FormatBool(decoded)
	case "integer":
		var decoded int
		valid = node.Tag == "!!int" && node.Decode(&decoded) == nil
		value = strconv.Itoa(decoded)
	case "page-width":
		valid = value == "" || value == "default" || value == "slim" || value == "wide"
	case "status-mode":
		valid = value == "" || value == "ticker" || value == "wrap"
	case "status-speed":
		valid = value == "" || value == "slow" || value == "normal" || value == "fast"
	}
	if valid {
		field.State, field.Value = "configured", &value
	}
	return field
}

func (b *configInspectorBuilder) configuredFields(node *yaml.Node, allowed map[string]string) []configInspectorField {
	var fields []configInspectorField
	for _, name := range slices.Sorted(maps.Keys(allowed)) {
		if key, value := inspectorKeyValue(node, name); value != nil {
			fields = append(fields, b.configuredField(name, allowed[name], key, value))
		}
	}
	return fields
}

func (b *configInspectorBuilder) widgetFields(node *yaml.Node, item widget, name, kind string) []configInspectorField {
	var fields []configInspectorField
	scopes := widgetDefaultsType(item)
	base, hasBase := widgetBaseOf(item)
	usesDefaults := kind != "micro" || microWidgetRegistry[name].applyWidgetDefaults
	var resolved widgetDefaultValues
	if hasBase && usesDefaults {
		resolved = resolveWidgetInstanceDefaults(item, base, b.config.WidgetDefaults)
	}
	if name == "rss" {
		if _, feeds := inspectorKeyValue(node, "feeds"); feeds != nil && feeds.Kind == yaml.SequenceNode {
			for index, feed := range feeds.Content {
				if feed.Kind != yaml.MappingNode {
					continue
				}
				for _, filter := range []string{"include", "exclude"} {
					if key, value := inspectorKeyValue(feed, filter); value != nil {
						fields = append(fields, b.configuredField(fmt.Sprintf("feeds[%d].%s", index+1, filter), "rss-filter-list", key, value))
					}
				}
			}
		}
	}
	for _, descriptor := range configInspectorSchema() {
		if descriptor.Type != name || descriptor.Kind != kind {
			continue
		}
		for _, property := range descriptor.Properties {
			key := property.Name
			if key == "type" || key == "widgets" {
				continue
			}
			fieldKind := inspectorWidgetFieldKind(name, key)
			if rawKey, value := inspectorKeyValue(node, key); value != nil {
				field := b.configuredField(key, fieldKind, rawKey, value)
				inspectorClockEffectiveHeader(&field, name, kind, base)
				fields = append(fields, field)
				continue
			}
			if !hasBase || base.configuredFields[key] || inspectorValue(node, "<<") != nil {
				if hasBase && base.configuredFields[key] {
					fields = append(fields, configInspectorField{Name: key, State: "source ambiguous"})
				}
				continue
			}
			if usesDefaults && (key == "title" || key == "hide-header" || (key == "limit" && widgetSupportsCapability(scopes, widgetCapabilityLimit, widgetCapabilityScopeInstance))) {
				if field, ok := b.inheritedWidgetField(scopes, key, fieldKind, resolved); ok {
					// Never project a runtime title that differs from its proven default.
					if key == "title" && field.Value != nil && base.Title != *field.Value {
						field.Value = nil
						field.State = "source ambiguous"
					}
					inspectorClockEffectiveHeader(&field, name, kind, base)
					fields = append(fields, field)
				}
			}
		}
		break
	}
	return fields
}

func inspectorClockEffectiveHeader(field *configInspectorField, widgetType, kind string, base *widgetBase) {
	// Confirm the effective flag only when it agrees with the proven value.
	// A difference can depend on runtime structure without proven ownership.
	if widgetType == "clock" && kind == "widget" && field.Name == "hide-header" && field.Value != nil && base != nil {
		value := strconv.FormatBool(base.HideHeader)
		if value == *field.Value {
			field.Effective = &value
		}
	}
}

// Identify the winning layer using the same pointers returned by the
// existing defaults resolver. A raw scalar must independently match it
// before it is displayed, so substituted defaults never reach the browser.
func (b *configInspectorBuilder) inheritedWidgetField(widgetType, key, kind string, resolved widgetDefaultValues) (configInspectorField, bool) {
	defaults := b.config.WidgetDefaults
	typeValues := defaults.Types[widgetType]
	winning := func(values widgetDefaultValues) bool {
		if key == "title" {
			return resolved.Title != nil && resolved.Title == values.Title
		}
		if key == "hide-header" {
			return resolved.HideHeader != nil && resolved.HideHeader == values.HideHeader
		}
		return resolved.Limit != nil && resolved.Limit == values.Limit
	}
	var origin string
	var mapping *yaml.Node
	switch {
	case winning(typeValues):
		origin = "Widget type default"
		typeKey, values := inspectorKeyValue(inspectorValue(b.defaults, "types"), widgetType)
		if b.safeScalar(typeKey) {
			mapping = values
		}
	case winning(defaults.Global):
		origin = "Global widget default"
		mapping = inspectorValue(b.defaults, "global")
	case winning(builtinWidgetDefaults[widgetType]):
		return configInspectorField{Name: key, State: "inherited", Value: inspectorDefaultValue(resolved, key), Origin: "Built-in widget default"}, true
	default:
		return configInspectorField{}, false
	}
	rawKey, value := inspectorKeyValue(mapping, key)
	field := b.configuredField(key, kind, rawKey, value)
	expected := inspectorDefaultValue(resolved, key)
	if field.Value == nil || *field.Value != *expected {
		return configInspectorField{Name: key, State: "source ambiguous", Origin: origin}, true
	}
	field.State, field.Origin = "inherited", origin
	return field, true
}

func inspectorDefaultValue(values widgetDefaultValues, key string) *string {
	var value string
	if key == "title" {
		value = *values.Title
	} else if key == "hide-header" {
		value = strconv.FormatBool(*values.HideHeader)
	} else {
		value = strconv.Itoa(*values.Limit)
	}
	return &value
}

func (b *configInspectorBuilder) defaultSections() *configInspectorNode {
	root := b.section("Widget defaults", b.defaults)
	global := inspectorValue(b.defaults, "global")
	globalSection := b.section("Global defaults", global)
	globalSection.Fields = b.configuredFields(global, configInspectorWidgetFields)
	root.Children = append(root.Children, globalSection)
	types := inspectorValue(b.defaults, "types")
	if types == nil || types.Kind != yaml.MappingNode {
		return root
	}
	for i := 0; i+1 < len(types.Content); i += 2 {
		if b.failure.Code != "" {
			break
		}
		if b.remaining == 0 {
			b.failure = configInspectorFailure{"projection-entries", configInspectorMaxNodes + 1, configInspectorMaxNodes}
			break
		}
		b.remaining--
		key, node := types.Content[i], types.Content[i+1]
		section := b.section(fmt.Sprintf("Widget type defaults %d", i/2+1), node)
		if b.safeScalar(key) {
			if _, known := widgetRegistry[key.Value]; known {
				section.Label = key.Value + " defaults"
				section.SettingPrefix = "widget-defaults.types." + key.Value + "."
				section.Fields = b.configuredFields(node, configInspectorWidgetFields)
			}
		}
		root.Children = append(root.Children, section)
	}
	return root
}
