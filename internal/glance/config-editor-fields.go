package glance

import (
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	configEditorColumnScope = "column"
	configEditorGlobalScope = "global"
	configEditorFooterScope = "footer"
)

func configEditorGlobalProperty(key string) bool {
	switch key {
	case "theme", "widget-defaults", "branding":
		return true
	}
	return false
}

// The property scanner owns the mapping between Go types and YAML keys.
// The editor adds presentation and write policy to that mapping.
var configEditorFields = sync.OnceValue(configEditorFieldLookup)

func configEditorFieldLookup() func(reflect.Type) map[string]configPropertyField {
	scanner := configPropertyScanner{fields: make(map[reflect.Type]map[string]configPropertyField)}
	// Populate the private cache on first use. Lookup must
	// remain read-only when capabilities for different processes are built.
	var populate func(reflect.Type)
	populate = func(t reflect.Type) {
		t = configEditorValueType(t)
		switch t.Kind() {
		case reflect.Map, reflect.Array, reflect.Slice:
			populate(t.Elem())
		case reflect.Struct:
			if _, known := scanner.fields[t]; known {
				return
			}
			if ordered, ok := reflect.New(t).Interface().(configPropertyMap); ok {
				populate(ordered.configPropertyValueType())
				return
			}
			for _, field := range scanner.structFields(t) {
				populate(field.typeOf)
			}
		}
	}
	populate(reflect.TypeFor[config]())
	for _, widget := range widgetRegistry {
		populate(reflect.TypeOf(widget.constructor()))
	}
	for _, widget := range microWidgetRegistry {
		populate(reflect.TypeOf(widget.constructor()))
	}
	return func(t reflect.Type) map[string]configPropertyField {
		t = configEditorValueType(t)
		if fields, known := scanner.fields[t]; known {
			return fields
		}
		if t.Kind() != reflect.Struct {
			return nil
		}
		// A custom configuration container can supply a type that does not
		// occur in the registered roots. Inspect without mutating the cache.
		local := configPropertyScanner{fields: make(map[reflect.Type]map[string]configPropertyField)}
		return local.structFields(t)
	}
}

func configEditorValueType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

type configEditorScalar struct {
	kind    string
	group   string
	help    string
	options []string
	value   any
}

// A type being discoverable does not establish that its value is safe to
// disclose or change. Identity and protected subtrees use separate policy.
func configEditorScalarField(owner reflect.Type, key string, field configPropertyField) string {
	if field.replacement != "" || field.protected || configEditorProtectedKey(key) {
		return ""
	}
	t := configEditorValueType(field.typeOf)
	switch t {
	case reflect.TypeFor[durationField]():
		return "duration"
	case reflect.TypeFor[hslColorField]():
		return "color"
	}
	if t.PkgPath() != "" {
		return "" // Named configuration types may define a different YAML grammar.
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "decimal"
	case reflect.String:
		if owner == reflect.TypeFor[page]() && key == "name" {
			return "" // The implicit page slug is an authorization identity.
		}
		return "text"
	}
	return ""
}

func configEditorProtectedKey(key string) bool {
	switch key {
	case "type", "slug", "widgets", "head-widgets", "bottom-widgets", "columns", "presets",
		"username", "id", "method", "provider", "link", "query", "search", "server", "service",
		"target", "symbol-link", "archive-url", "cache-cron", "storage":
		return true
	}
	for _, part := range strings.Split(key, "-") {
		switch part {
		case "secret", "token", "password", "key", "credential", "credentials", "auth", "proxy", "file",
			"url", "endpoint", "path", "host", "insecure", "command", "template", "html", "playwright",
			"validation", "browser", "cookie", "location", "content", "script", "permissions",
			"user", "id", "account", "tls", "cert", "certificate":
			return true
		case "header", "headers":
			if key != "hide-header" && key != "show-mobile-header" && key != "hide-compact-header" {
				return true
			}
		}
	}
	return false
}

// Default values share the same capability names as their YAML properties.
func configEditorDefaultFieldAllowed(parts []configEditStep, key string) bool {
	capability := widgetCapability(key)
	if len(parts) == 1 && parts[0].key == "global" {
		return widgetDefaultAllowedGlobally(capability)
	}
	if len(parts) == 2 && parts[0].key == "types" {
		return widgetSupportsCapability(parts[1].key, capability, widgetCapabilityScopeType)
	}
	return false
}

func configEditorOptions(owner reflect.Type, key string) []string {
	switch owner {
	case reflect.TypeFor[page]():
		if key == "width" || key == "desktop-navigation-width" {
			return configEditPageWidths[:]
		}
	case reflect.TypeFor[clockWidget]():
		if key == "hour-format" {
			return []string{"12h", "24h"}
		}
	}
	return nil
}

func visitConfigEditorScalars(owner reflect.Value, path []configEditStep, visit func([]configEditStep, string) bool, items ...func([]configEditStep, reflect.Type) bool) bool {
	for owner.IsValid() && owner.Kind() == reflect.Pointer {
		owner = owner.Elem()
	}
	if !owner.IsValid() || len(path) >= configInspectorMaxDepth {
		return true
	}
	switch owner.Kind() {
	case reflect.Struct:
		fields := configEditorFields()(owner.Type())
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			field := fields[key]
			if configEditorProtectedKey(key) || field.replacement != "" || field.protected {
				continue
			}
			if configEditorScalarField(owner.Type(), key, field) != "" {
				if !visit(path, key) {
					return false
				}
				continue
			}
			value, err := owner.FieldByIndexErr(field.index)
			if err == nil && !visitConfigEditorScalars(value, append(slices.Clone(path), configEditStep{key: key}), visit, items...) {
				return false
			}
		}
	case reflect.Array, reflect.Slice:
		if owner.Kind() == reflect.Slice && len(items) > 1 && !items[1](path, owner.Type().Elem()) {
			return false
		}
		for i := 0; i < min(owner.Len(), configInspectorMaxNodes); i++ {
			child := append(slices.Clone(path), configEditStep{index: i})
			if owner.Kind() == reflect.Slice && len(items) > 0 && !items[0](child, owner.Type().Elem()) {
				return false
			}
			if !visitConfigEditorScalars(owner.Index(i), child, visit, items...) {
				return false
			}
		}
	case reflect.Map:
		if owner.Type().Key() == reflect.TypeFor[string]() && owner.Type().Elem().Kind() == reflect.Struct {
			keys := owner.MapKeys()
			slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
			for _, entry := range keys[:min(len(keys), configInspectorMaxNodes)] {
				key := entry.String()
				// Map paths are data. Do not project arbitrary key names.
				if _, supported := widgetRegistry[key]; !supported {
					continue
				}
				if !visitConfigEditorScalars(owner.MapIndex(entry), append(slices.Clone(path), configEditStep{key: key}), visit, items...) {
					return false
				}
			}
		}
	}
	return true
}

func configEditorReflectOwner(owner reflect.Value, parts []configEditStep) reflect.Value {
	for _, part := range parts {
		for owner.IsValid() && owner.Kind() == reflect.Pointer {
			owner = owner.Elem()
		}
		if !owner.IsValid() {
			return reflect.Value{}
		}
		if part.key == "" {
			if (owner.Kind() != reflect.Array && owner.Kind() != reflect.Slice) || part.index < 0 || part.index >= owner.Len() {
				return reflect.Value{}
			}
			owner = owner.Index(part.index)
			continue
		}
		if owner.Kind() == reflect.Map && owner.Type().Key() == reflect.TypeFor[string]() && owner.Type().Elem().Kind() == reflect.Struct {
			if _, supported := widgetRegistry[part.key]; !supported {
				return reflect.Value{}
			}
			owner = owner.MapIndex(reflect.ValueOf(part.key))
			continue
		}
		if owner.Kind() != reflect.Struct || configEditorProtectedKey(part.key) {
			return reflect.Value{}
		}
		field, found := configEditorFields()(owner.Type())[part.key]
		if !found || field.replacement != "" || field.protected {
			return reflect.Value{}
		}
		next, err := owner.FieldByIndexErr(field.index)
		if err != nil {
			return reflect.Value{}
		}
		owner = next
	}
	return owner
}

func readConfigEditorScalar(owner reflect.Value, key string) (configEditorScalar, bool) {
	owner = reflect.Indirect(owner)
	if !owner.IsValid() || owner.Kind() != reflect.Struct {
		return configEditorScalar{}, false
	}
	field, ok := configEditorFields()(owner.Type())[key]
	if !ok {
		return configEditorScalar{}, false
	}
	kind := configEditorScalarField(owner.Type(), key, field)
	if kind == "" {
		return configEditorScalar{}, false
	}
	value, err := owner.FieldByIndexErr(field.index)
	if err != nil {
		return configEditorScalar{}, false
	}
	for value.Kind() == reflect.Pointer && !value.IsNil() {
		value = value.Elem()
	}
	scalar := configEditorScalar{kind: kind, group: field.group, help: field.help, options: configEditorOptions(owner.Type(), key)}
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return scalar, true
	}
	switch kind {
	case "duration":
		scalar.value = configEditorDurationText(time.Duration(value.Int()))
		return scalar, value.Int() >= 0
	case "color":
		scalar.value = configEditorColorText(value.FieldByName("H").Float(), value.FieldByName("S").Float(), value.FieldByName("L").Float())
		return scalar, true
	}
	switch value.Kind() {
	case reflect.Bool:
		scalar.value = value.Bool()
	case reflect.String:
		text := value.String()
		if len(scalar.options) > 0 {
			if text == "" {
				text = scalar.options[0]
			}
			if !slices.Contains(scalar.options, text) {
				return configEditorScalar{}, false
			}
		} else if !configEditorSafeText(text) {
			return configEditorScalar{}, false
		}
		scalar.value = text
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		scalar.value = json.Number(strconv.FormatInt(value.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		scalar.value = json.Number(strconv.FormatUint(value.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		if math.IsNaN(value.Float()) || math.IsInf(value.Float(), 0) {
			return configEditorScalar{}, false
		}
		scalar.value = json.Number(strconv.FormatFloat(value.Float(), 'g', -1, value.Type().Bits()))
	default:
		return configEditorScalar{}, false
	}
	if number, ok := scalar.value.(json.Number); ok {
		n, err := number.Float64()
		if err != nil || math.Abs(n) > 1<<53-1 {
			return configEditorScalar{}, false
		}
	}
	return scalar, true
}

func configEditorSafeText(text string) bool {
	return len(text) <= 160 && !strings.Contains(text, "${") && !strings.ContainsAny(text, "\x00/\\@=:\r\n\t<>")
}

func configEditorDurationText(duration time.Duration) string {
	for _, unit := range []struct {
		length time.Duration
		suffix string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}} {
		if duration > 0 && duration%unit.length == 0 {
			return strconv.FormatInt(int64(duration/unit.length), 10) + unit.suffix
		}
	}
	return "0s"
}

func configEditorColorText(h, s, l float64) string {
	return strconv.FormatFloat(h, 'f', -1, 64) + " " +
		strconv.FormatFloat(s, 'f', -1, 64) + " " + strconv.FormatFloat(l, 'f', -1, 64)
}

func configEditorText(kind, value string) (string, bool) {
	if !configEditorSafeText(value) {
		return "", false
	}
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	switch kind {
	case "text":
		return value, true
	case "duration":
		var duration durationField
		err := node.Decode(&duration)
		return configEditorDurationText(time.Duration(duration)), err == nil
	case "color":
		var color hslColorField
		err := node.Decode(&color)
		return configEditorColorText(color.H, color.S, color.L), err == nil
	default:
		return "", false
	}
}

func (s configEditorScalar) encode(value any, style yaml.Style) (string, bool) {
	switch requested := value.(type) {
	case bool:
		return strconv.FormatBool(requested), s.kind == "boolean"
	case string:
		if _, valid := configEditorText(s.kind, requested); !valid {
			return "", false
		}
		if len(s.options) > 0 && !slices.Contains(s.options, requested) {
			return "", false
		}
		switch style {
		case yaml.SingleQuotedStyle:
			return "'" + strings.ReplaceAll(requested, "'", "''") + "'", true
		case yaml.DoubleQuotedStyle:
			encoded, err := json.Marshal(requested)
			return string(encoded), err == nil
		case 0:
			if len(s.options) > 0 {
				return requested, true
			}
			encoded, err := json.Marshal(requested)
			return string(encoded), err == nil
		}
	case json.Number:
		if s.kind == "integer" {
			n, err := requested.Int64()
			return strconv.FormatInt(n, 10), err == nil && n >= -(1<<53-1) && n <= 1<<53-1
		}
		if s.kind == "decimal" {
			n, err := requested.Float64()
			text := strconv.FormatFloat(n, 'g', -1, 64)
			if !strings.ContainsAny(text, ".eE") {
				text += ".0"
			}
			return text, err == nil && !math.IsNaN(n) && math.Abs(n) <= 1<<53-1
		}
	}
	return "", false
}
