package glance

import (
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type configEditorCreationField struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Default  any      `json:"default"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required,omitempty"`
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

func configEditCreationFields(owner reflect.Value) []configEditorCreationField {
	owner = reflect.Indirect(owner)
	if !owner.IsValid() {
		return nil
	}
	fields := configEditorFields()(owner.Type())
	var result []configEditorCreationField
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if name == "position" {
			continue // Footer placement is assigned by its container.
		}
		tags := owner.Type().FieldByIndex(fields[name].index).Tag
		if tags.Get("editor-create-url") == "true" && !fields[name].protected && fields[name].replacement == "" {
			result = append(result, configEditorCreationField{Name: name, Kind: "url", Required: tags.Get("editor-required") == "true"})
		} else if scalar, ok := readConfigEditorScalar(owner, name); ok {
			result = append(result, configEditorCreationField{Name: name, Kind: scalar.kind, Default: scalar.value,
				Options: scalar.options, Required: tags.Get("editor-required") == "true"})
		}
	}
	return result
}

func configEditCreationLines(owner reflect.Value, pairs []any) ([]string, bool) {
	owner = reflect.Indirect(owner)
	if !owner.IsValid() || len(pairs)%2 != 0 || len(pairs) > configEditMaxOperations*2 {
		return nil, false
	}
	seen := make(map[string]bool, len(pairs)/2)
	fields := configEditCreationFields(owner)
	lines := make([]string, 0, len(pairs)/2)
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
		scalar := configEditorScalar{kind: field.Kind, options: field.Options}
		encoded, ok := scalar.encode(pairs[i+1], 0)
		if field.Kind == "url" {
			encoded, ok = configEditCreationURL(pairs[i+1])
		}
		if !ok {
			return nil, false
		}
		seen[name] = true
		lines = append(lines, name+": "+encoded)
	}
	for _, field := range fields {
		if field.Required && !seen[field.Name] {
			return nil, false
		}
	}
	return lines, true
}

func configEditCreationURL(value any) (string, bool) {
	text, ok := value.(string)
	if !ok || len(text) > 160 || strings.ContainsAny(text, "\\<>\r\n\t") || strings.Contains(text, "${") {
		return "", false
	}
	parsed, err := url.Parse(text)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", false
	}
	return strconv.Quote(text), true
}

func configEditCollectionDestination(c *config, tree *yaml.Node, selector configEditSelector) ([]configEditStep, reflect.Value) {
	path, widget, _ := selector.widgetLocation(c)
	path = configEditWidgetSourcePath(widget, tree, path)
	if widget == nil || len(path) == 0 || len(selector.parts) == 0 {
		return nil, reflect.Value{}
	}
	list := reflect.Indirect(configEditorReflectOwner(reflect.ValueOf(widget), selector.parts))
	if !list.IsValid() || list.Kind() != reflect.Slice || list.Type().Elem().Kind() != reflect.Struct {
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
