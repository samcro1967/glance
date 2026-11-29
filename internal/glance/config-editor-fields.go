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
	case "theme", "widget-defaults", "branding", "decorations", "footer-micro-widgets":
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
	kind     string
	semantic string
	group    string
	help     string
	options  []string
	value    any
	required bool
}

// A type being discoverable does not establish that its value is safe to
// disclose or change. Identity and protected subtrees use separate policy.
func configEditorScalarField(owner reflect.Type, key string, field configPropertyField) string {
	if !configEditorFieldAllowed(key, field) || owner == reflect.TypeFor[page]() && key == "name" {
		return "" // The implicit page slug is an authorization identity.
	}
	t := configEditorValueType(field.typeOf)
	switch field.semantic {
	case "display-title":
		return "display-title"
	case "navigation-url", "monitor-site-link":
		return "url"
	case "search-shortcut-url", "market-link-template", "search-bang-template", "search-engine-template",
		"hacker-news-comments-template", "reddit-comments-template", "video-link-template", "docker-label-flag":
		return field.semantic
	case "timezone":
		return "timezone"
	case "cache-schedule":
		return "cron"
	case "decoration-icon":
		return "decoration-icon"
	case "theme-background-image", "branding-asset-image":
		return "asset-image"
	}
	switch t {
	case reflect.TypeFor[durationField]():
		return "duration"
	case reflect.TypeFor[hslColorField]():
		return "color"
	case reflect.TypeFor[customIconField]():
		return "icon"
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
		return "text"
	}
	return ""
}

// Only an explicit semantic declaration can open a protected key. Unknown
// declarations fail closed; explicit protection and aliases always win.
func configEditorFieldAllowed(key string, field configPropertyField) bool {
	if field.replacement != "" || field.protected {
		return false
	}
	if field.semantic != "" {
		typ := configEditorValueType(field.typeOf)
		switch field.semantic {
		case "display-title":
			return key == "title" && typ == reflect.TypeFor[string]()
		case "mountpoint-display-name":
			return key == "name" && typ == reflect.TypeFor[string]()
		case "hide-default-mountpoints":
			return key == "hide-mountpoints-by-default" && typ == reflect.TypeFor[bool]()
		case "existing-reddit-proxy":
			return key == "proxy" && typ == reflect.TypeFor[proxyOptionsField]()
		case "navigation-url", "timezone":
			return !configEditorHardProtectedKey(key) && typ == reflect.TypeFor[string]()
		case "monitor-site-link":
			return key == "url" && typ == reflect.TypeFor[string]()
		case "extension-presentation-fallback":
			return key == "fallback-content-type" && typ == reflect.TypeFor[string]() && slices.Equal(field.choices, []string{"presentation-v1"})
		case "search-shortcut-url":
			return key == "url" && typ == reflect.TypeFor[string]()
		case "market-link-template":
			return (key == "chart-link-template" || key == "symbol-link-template") && typ == reflect.TypeFor[string]()
		case "search-bang-template":
			return key == "url" && typ == reflect.TypeFor[string]()
		case "search-engine-template":
			return key == "search-engine" && typ == reflect.TypeFor[string]()
		case "hacker-news-comments-template", "reddit-comments-template":
			return key == "comments-url-template" && typ == reflect.TypeFor[string]()
		case "video-link-template":
			return key == "video-url-template" && typ == reflect.TypeFor[string]()
		case "browser-target":
			return key == "target" && typ == reflect.TypeFor[string]() && len(field.choices) != 0
		case "horoscope-provider":
			return key == "provider" && typ == reflect.TypeFor[string]() && slices.Equal(field.choices, []string{defaultHoroscopeProvider})
		case "docker-label-flag":
			return (key == "hide" || key == "same-tab") && typ == reflect.TypeFor[string]()
		case "cache-schedule":
			return key == "cache-cron" && typ == reflect.TypeFor[string]()
		case "decoration-icon":
			return (key == "footer-left-icon" || key == "footer-right-icon") && typ == reflect.TypeFor[string]()
		case "theme-background-image":
			return key == "background-image" && typ == reflect.TypeFor[string]()
		case "branding-asset-image":
			return (key == "logo-url" || key == "favicon-url" || key == "app-icon-url") && typ == reflect.TypeFor[string]()
		case "place-name":
			// The declared location is data for a fixed geocoding provider,
			// not a filesystem location or a configurable request destination.
			return key == "location" && typ == reflect.TypeFor[string]()
		case "display-flag":
			return (key == "hide-location" || key == "search") && typ == reflect.TypeFor[bool]()
		case "settings-container":
			// These are typed presentation properties, not HTTP headers or
			// widget lists. Child fields still use their own policy.
			return typ.Kind() == reflect.Struct && typ.PkgPath() == reflect.TypeFor[themeProperties]().PkgPath() &&
				(typ == reflect.TypeFor[themeHeaderProperties]() || typ == reflect.TypeFor[themeSurfaceProperties]() || typ == reflect.TypeFor[themeWidgetHeaderProperties]())
		case "focus-shortcut":
			return key == "focus-key" && typ == reflect.TypeFor[string]() && len(field.choices) != 0
		case "presentation-kind":
			return key == "type" && typ == reflect.TypeFor[string]() && len(field.choices) != 0
		case "named-settings":
			if configEditorNamedLeavesType(typ) != nil {
				return false
			}
			_, ok := configEditorNamedSettingsType(typ)
			return ok
		case "named-settings-leaves":
			return configEditorNamedLeavesType(typ) != nil
		default:
			return false
		}
	}
	return !configEditorProtectedKey(key)
}

// Structural removal may use the same literal-link policy, but not an
// expanded environment value, ambiguous scalar or unrelated server endpoint.
func configEditorLiteralNavigationField(key string, field configPropertyField, node *yaml.Node) bool {
	if !configEditorFieldAllowed(key, field) || !inspectorScalarCandidate(node) || node.Anchor != "" || node.ShortTag() != "!!str" {
		return false
	}
	switch field.semantic {
	case "navigation-url":
		return configEditorSafeNavigationURL(node.Value)
	case "search-shortcut-url":
		return configEditorSafeSearchShortcutURL(node.Value)
	case "market-link-template":
		return configEditorSafeMarketLinkTemplate(node.Value)
	case "search-bang-template", "search-engine-template", "hacker-news-comments-template", "reddit-comments-template", "video-link-template":
		_, ok := configEditorText(field.semantic, node.Value)
		return ok
	}
	return false
}

func configEditorProtectedKey(key string) bool {
	if configEditorHardProtectedKey(key) || key == "link" || key == "symbol-link" {
		return true
	}
	for _, part := range strings.Split(key, "-") {
		if part == "url" || part == "endpoint" {
			return true
		}
	}
	return false
}

// These keys cannot be opened by navigation metadata. Keep identity,
// credentials, executable configuration and other broad safety exclusions
// separate from the URL/link-name exclusion that semantic metadata replaces.
func configEditorHardProtectedKey(key string) bool {
	switch key {
	case "type", "slug", "widgets", "head-widgets", "bottom-widgets", "columns", "presets",
		"username", "id", "method", "provider", "query", "search", "server", "service",
		"target", "archive-url", "cache-cron", "storage", "follow-redirects", editorProviderPolicyKey:
		return true
	}
	for _, part := range strings.Split(key, "-") {
		switch part {
		case "secret", "secrets", "token", "tokens", "password", "passwords", "key", "keys", "credential", "credentials", "auth", "proxy", "file",
			"path", "host", "insecure", "command", "template", "html", "playwright",
			"validation", "browser", "cookie", "cookies", "location", "content", "script", "permissions",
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
	if key == "cache-cron" {
		key = "cache" // The canonical defaults treat either cache schedule as one capability.
	}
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
	return configEditorFields()(owner)[key].choices
}

// Named settings maps expose their configured keys through the canonical map
// type. The caller is reached only through explicitly permitted fields.
type configEditorNamedMap interface {
	configEditorNamedValues(func(string, reflect.Value) bool) bool
	configEditorNamedValue(string) reflect.Value
}

// An existing-only projection publishes individual typed leaves. Membership
// is owned by a different policy and is never writable through this adapter.
type configEditorNamedLeafMap interface {
	configEditorNamedMap
	configEditorNamedLeafType() reflect.Type
}

func configEditorNamedLeavesType(typ reflect.Type) reflect.Type {
	typ = configEditorNamedAdapterType(typ)
	if !reflect.PointerTo(typ).Implements(reflect.TypeFor[configEditorNamedLeafMap]()) {
		return nil
	}
	return reflect.New(typ).Interface().(configEditorNamedLeafMap).configEditorNamedLeafType()
}

func configEditorHasNamedSettings(field configPropertyField) bool {
	return field.semantic == "named-settings" || field.semantic == "named-settings-leaves"
}

func configEditorNamedSettingsKey(named configEditorNamedMap, name string) bool {
	if policy, ok := named.(interface{ configEditorNamedKey(string) bool }); ok {
		return policy.configEditorNamedKey(name)
	}
	return configEditorNamedKey(name)
}

func (om *orderedYAMLMap[K, V]) configEditorNamedValues(visit func(string, reflect.Value) bool) bool {
	if reflect.TypeFor[K]() != reflect.TypeFor[string]() || configEditorValueType(reflect.TypeFor[V]()).Kind() != reflect.Struct {
		return true
	}
	count := 0
	for key, value := range om.Items() {
		if count >= configInspectorMaxNodes {
			return false
		}
		count++
		name := any(key).(string)
		if !configEditorNamedKey(name) {
			continue
		}
		v := reflect.ValueOf(value)
		if !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
			continue
		}
		if !visit(name, v) {
			return false
		}
	}
	return true
}

func (om *orderedYAMLMap[K, V]) configEditorNamedValue(name string) reflect.Value {
	if reflect.TypeFor[K]() != reflect.TypeFor[string]() || !configEditorNamedKey(name) {
		return reflect.Value{}
	}
	value, ok := om.Get(any(name).(K))
	if !ok {
		return reflect.Value{}
	}
	v := reflect.ValueOf(value)
	if !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
		return reflect.Value{}
	}
	return v
}

// Only explicitly annotated fields can use this adapter. A named Go map
// may define a custom decoder, so it must explicitly supply the editor's
// reflected value type and entry interface. Arbitrary map values stay opaque.
func configEditorNamedSettingsType(typ reflect.Type) (reflect.Type, bool) {
	typ = configEditorValueType(typ)
	if item := configEditorNamedLeavesType(typ); item != nil {
		return item, item.Kind() == reflect.Struct
	}
	if typ.Kind() == reflect.Map && typ.PkgPath() == "" && typ.Key() == reflect.TypeFor[string]() && typ.Elem().Kind() == reflect.Struct {
		return typ.Elem(), true
	}
	if typ.Kind() == reflect.Struct || typ.Kind() == reflect.Map {
		if named, ok := reflect.New(typ).Interface().(configPropertyMap); ok && reflect.PointerTo(typ).Implements(reflect.TypeFor[configEditorNamedMap]()) {
			item := configEditorValueType(named.configPropertyValueType())
			return item, item.Kind() == reflect.Struct
		}
	}
	return nil, false
}

type configEditorPlainNamedMap struct{ value reflect.Value }

func (named configEditorPlainNamedMap) configEditorNamedValues(visit func(string, reflect.Value) bool) bool {
	keys := named.value.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	for _, key := range keys[:min(len(keys), configInspectorMaxNodes)] {
		if configEditorNamedKey(key.String()) && !visit(key.String(), named.value.MapIndex(key)) {
			return false
		}
	}
	return len(keys) <= configInspectorMaxNodes
}

func (named configEditorPlainNamedMap) configEditorNamedValue(name string) reflect.Value {
	if !configEditorNamedKey(name) {
		return reflect.Value{}
	}
	return named.value.MapIndex(reflect.ValueOf(name))
}

func configEditorNamedSettingsValue(value reflect.Value) (configEditorNamedMap, reflect.Type, bool) {
	if !value.IsValid() {
		return nil, nil, false
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			value = reflect.Zero(value.Type().Elem())
		} else {
			value = value.Elem()
		}
	}
	typ, ok := configEditorNamedSettingsType(value.Type())
	if !ok {
		return nil, nil, false
	}
	if adapter := configEditorNamedAdapterType(value.Type()); adapter != value.Type() {
		value = value.Convert(adapter)
	}
	if value.Kind() == reflect.Map && value.Type().PkgPath() == "" {
		return configEditorPlainNamedMap{value}, typ, true
	}
	named, ok := configEditorNamedOwner(value)
	return named, typ, ok
}

func configEditorNamedKey(name string) bool {
	if len(name) == 0 || len(name) > 64 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, ch := range name {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
			return false
		}
	}
	return true
}

func configEditorNamedOwner(owner reflect.Value) (configEditorNamedMap, bool) {
	if !owner.IsValid() || !owner.CanInterface() {
		return nil, false
	}
	if !reflect.PointerTo(owner.Type()).Implements(reflect.TypeFor[configEditorNamedMap]()) {
		return nil, false
	}
	copy := reflect.New(owner.Type())
	copy.Elem().Set(owner)
	return copy.Interface().(configEditorNamedMap), true
}

func configEditorStructValue(value reflect.Value) reflect.Value {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			value = reflect.Zero(value.Type().Elem())
		} else {
			value = value.Elem()
		}
	}
	if !value.IsValid() || value.Kind() != reflect.Struct {
		return reflect.Value{}
	}
	return value
}

func configEditorReadField(owner reflect.Value, index []int) reflect.Value {
	for _, step := range index {
		owner = configEditorStructValue(owner)
		if !owner.IsValid() {
			return reflect.Value{}
		}
		owner = owner.Field(step)
	}
	return owner
}

func visitConfigEditorScalars(owner reflect.Value, path []configEditStep, visit func([]configEditStep, string) bool, items ...func([]configEditStep, reflect.Type) bool) bool {
	for owner.IsValid() && owner.Kind() == reflect.Pointer {
		if owner.IsNil() && owner.Type().Elem().Kind() != reflect.Struct {
			return true
		}
		if owner.IsNil() {
			owner = reflect.Zero(owner.Type().Elem())
		} else {
			owner = owner.Elem()
		}
	}
	if !owner.IsValid() || len(path) >= configInspectorMaxDepth {
		return true
	}

	switch owner.Kind() {
	case reflect.Struct:
		fields := configEditorFields()(owner.Type())
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			field := fields[key]
			if !configEditorFieldAllowed(key, field) {
				continue
			}
			if configEditorScalarField(owner.Type(), key, field) != "" {
				if !visit(path, key) {
					return false
				}
				continue
			}
			value := configEditorReadField(owner, field.index)
			if configEditorHasNamedSettings(field) {
				named, item, ok := configEditorNamedSettingsValue(value)
				if !ok {
					continue
				}
				parts := append(slices.Clone(path), configEditStep{key: key})
				if field.semantic == "named-settings" && len(items) > 2 && !items[2](parts, item) {
					return false
				}
				labels, labeled := named.(interface{ configEditorNamedLabel(int) string })
				index := 0
				if !named.configEditorNamedValues(func(name string, entry reflect.Value) bool {
					step := configEditStep{key: name}
					if labeled {
						// The display identifier is separate from the proved
						// source key used to resolve this private entry.
						step.label = labels.configEditorNamedLabel(index)
						index++
					}
					return visitConfigEditorScalars(entry, append(slices.Clone(parts), step), visit, items...)
				}) {
					return false
				}
				continue
			}
			if value.IsValid() && configEditorValueType(value.Type()).Kind() == reflect.Slice && (field.semantic != "" || len(field.choices) != 0) {
				// Item codecs must not bypass a collection-level semantic policy.
				continue
			}
			if value.IsValid() && !visitConfigEditorScalars(value, append(slices.Clone(path), configEditStep{key: key}), visit, items...) {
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
		if owner.Type() == reflect.TypeFor[map[string]widgetDefaultValues]() {
			// Registered defaults are optional named mappings. Reflect a zero
			// owner for an absent key without materializing it in configuration.
			for _, key := range slices.Sorted(maps.Keys(widgetRegistry)) {
				value := owner.MapIndex(reflect.ValueOf(key))
				if !value.IsValid() {
					value = reflect.Zero(owner.Type().Elem())
				}
				if !visitConfigEditorScalars(value, append(slices.Clone(path), configEditStep{key: key}), visit, items...) {
					return false
				}
			}
			return true
		}

	}
	return true
}

func configEditorReflectOwner(owner reflect.Value, parts []configEditStep) reflect.Value {
	namedSettings := false
	for _, part := range parts {
		for owner.IsValid() && owner.Kind() == reflect.Pointer {
			if owner.IsNil() && owner.Type().Elem().Kind() != reflect.Struct {
				return reflect.Value{}
			}
			if owner.IsNil() {
				owner = reflect.Zero(owner.Type().Elem())
			} else {
				owner = owner.Elem()
			}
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
		if namedSettings {
			named, _, ok := configEditorNamedSettingsValue(owner)
			if !ok {
				return reflect.Value{}
			}
			owner = named.configEditorNamedValue(part.key)
			namedSettings = false
			continue
		}
		if owner.Type() == reflect.TypeFor[map[string]widgetDefaultValues]() {
			if _, supported := widgetRegistry[part.key]; !supported {
				return reflect.Value{}
			}
			value := owner.MapIndex(reflect.ValueOf(part.key))
			if !value.IsValid() {
				value = reflect.Zero(owner.Type().Elem())
			}
			owner = value
			continue
		}
		if owner.Kind() != reflect.Struct {
			return reflect.Value{}
		}
		field, found := configEditorFields()(owner.Type())[part.key]
		if !found || !configEditorFieldAllowed(part.key, field) {
			return reflect.Value{}
		}
		namedSettings = configEditorHasNamedSettings(field)
		owner = configEditorReadField(owner, field.index)
	}
	return owner
}

func readConfigEditorScalar(owner reflect.Value, key string) (configEditorScalar, bool) {
	owner = configEditorStructValue(owner)
	if !owner.IsValid() {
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
	if field.semantic == "monitor-site-link" {
		if owner.Type() != reflect.TypeFor[monitorSite]() || !owner.CanInterface() {
			return configEditorScalar{}, false
		}
		site := owner.Interface().(monitorSite)
		if site.SiteStatusRequest == nil || site.CheckURL == "" {
			return configEditorScalar{}, false
		}
	}
	value := configEditorReadField(owner, field.index)
	if !value.IsValid() {
		return configEditorScalar{}, false
	}
	for value.Kind() == reflect.Pointer && !value.IsNil() {
		value = value.Elem()
	}
	scalar := configEditorScalar{kind: kind, semantic: field.semantic, group: field.group, help: field.help, options: configEditorOptions(owner.Type(), key)}
	// Clearing either setting can expose mountpoint paths.
	scalar.required = field.semantic == "mountpoint-display-name" || field.semantic == "hide-default-mountpoints"
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return scalar, true
	}
	switch kind {
	case "display-title":
		scalar.value = value.String()
		return scalar, configEditorSafeDisplayTitle(value.String())
	case "duration":
		scalar.value = configEditorDurationText(time.Duration(value.Int()))
		return scalar, value.Int() >= 0
	case "color":
		scalar.value = configEditorColorText(value.FieldByName("H").Float(), value.FieldByName("S").Float(), value.FieldByName("L").Float())
		return scalar, true
	case "url":
		scalar.value = value.String()
		return scalar, configEditorSafeNavigationURL(value.String())
	case "search-shortcut-url", "market-link-template", "search-bang-template", "search-engine-template",
		"hacker-news-comments-template", "reddit-comments-template", "video-link-template":
		text := value.String()
		// Search initialize converts placeholders and named engines to
		// browser-ready links. Source proof needs the original YAML spelling.
		if owner.CanAddr() && owner.Addr().CanInterface() {
			if configured, ok := owner.Addr().Interface().(interface{ configEditorConfiguredString(string) (string, bool) }); ok {
				if original, available := configured.configEditorConfiguredString(key); available {
					text = original
				}
			}
		}
		scalar.value = text
		_, ok := configEditorText(kind, text)
		return scalar, ok
	case "timezone":
		scalar.value = value.String()
		return scalar, configEditorSafeTimezone(value.String())
	case "cron":
		scalar.value = value.String()
		return scalar, value.String() == "" || configEditorSafeCron(value.String())
	case "asset-image":
		scalar.value = value.String()
		return scalar, value.String() == "" || configEditorSafeAssetImage(value.String())
	case "decoration-icon":
		scalar.value = value.String()
		return scalar, configEditorSafeDecorationIcon(value.String())
	case "icon":
		text := value.FieldByName("configuredText").String()
		if !configEditorSafeIcon(text) {
			return configEditorScalar{}, false
		}
		decoded := newCustomIconField(text)
		if string(decoded.URL) != value.FieldByName("URL").String() || decoded.AutoInvert != value.FieldByName("AutoInvert").Bool() {
			return configEditorScalar{}, false
		}
		scalar.value = text
		return scalar, true
	}
	switch value.Kind() {
	case reflect.Bool:
		scalar.value = value.Bool()
	case reflect.String:
		text := value.String()
		if scalar.semantic == "extension-presentation-fallback" && text == "" {
			scalar.value = text
			return scalar, true
		}
		if len(scalar.options) > 0 {
			if text == "" {
				text = field.choiceDefault
				if text == "" {
					return scalar, true
				}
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

// Zone names are validated by the same standard-library decoder used by
// clocks. Allow IANA names, not arbitrary filesystem paths or expressions.
func configEditorSafeTimezone(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 160 {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
		for _, ch := range segment {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-' || ch == '+') {
				return false
			}
		}
	}
	_, err := time.LoadLocation(value)
	return err == nil
}

// Cache schedules are data, not executable cron commands. Bound the input
// and delegate the actual grammar (including descriptor policy) to Glance's
// canonical parser. No scheduler is started by a fresh widget base.
func configEditorSafeCron(text string) bool {
	if len(text) == 0 || len(text) > 160 {
		return false
	}
	for _, ch := range text {
		if !(ch >= '0' && ch <= '9' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || strings.ContainsRune(" */-,?@", ch)) {
			return false
		}
	}
	var base widgetBase
	return base.withCacheCron(text) == nil
}

func configEditorSafeAssetImage(text string) bool {
	return len(text) <= 160 && validateThemeBackgroundImage("background-image", text) == nil
}

func configEditorSafeDecorationIcon(text string) bool {
	return configEditorSafeIcon(text) && validateDecorationIcon(text) == nil
}

func configEditorSafeText(text string) bool {
	return configEditorSafeDisplayTitle(text) && !strings.ContainsRune(text, ':')
}

// A declared title is rendered as literal display text. Permit colons while
// retaining the generic text policy for interpolation, markup and paths.
func configEditorSafeDisplayTitle(text string) bool {
	return len(text) <= 160 && !strings.Contains(text, "${") && !strings.ContainsAny(text, "\x00/\\@=\r\n\t<>")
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
	switch kind {
	case "display-title":
		return value, configEditorSafeDisplayTitle(value)
	case "url":
		return value, configEditorSafeNavigationURL(value)
	case "search-shortcut-url":
		return value, configEditorSafeSearchShortcutURL(value)
	case "market-link-template":
		return value, configEditorSafeMarketLinkTemplate(value)
	case "search-bang-template":
		return value, configEditorSafeBrowserTemplate(value, "{QUERY}")
	case "search-engine-template":
		_, builtIn := searchEngines[value]
		return value, builtIn || configEditorSafeBrowserTemplate(value, "{QUERY}")
	case "hacker-news-comments-template":
		return value, configEditorSafeBrowserTemplate(value, "{POST-ID}")
	case "reddit-comments-template":
		return value, configEditorSafeBrowserTemplate(value, "{SUBREDDIT}", "{POST-ID}", "{POST-PATH}")
	case "video-link-template":
		return value, configEditorSafeBrowserTemplate(value, "{VIDEO-ID}")
	case "docker-label-flag":
		return value, value == "true" || value == "false"
	case "icon":
		return value, configEditorSafeIcon(value)
	case "timezone":
		return value, configEditorSafeTimezone(value)
	case "cron":
		return value, configEditorSafeCron(value)
	case "decoration-icon":
		return value, configEditorSafeDecorationIcon(value)
	case "asset-image":
		return value, configEditorSafeAssetImage(value)
	case "approved-stylesheet":
		return value, value == "" || configEditorSafeStylesheet(value)
	}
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
		return strconv.FormatBool(requested), s.kind == "boolean" && (s.semantic != "hide-default-mountpoints" || requested)
	case string:
		if s.required && requested == "" {
			return "", false
		}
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
			if s.kind == "docker-label-flag" {
				return requested, true
			}
			if len(s.options) > 0 {
				// Choice metadata is not a YAML escaping rule. Preserve the
				// old plain style only when it decodes to the exact string.
				var node yaml.Node
				if yaml.Unmarshal([]byte(requested), &node) == nil && len(node.Content) == 1 &&
					node.Content[0].Kind == yaml.ScalarNode && node.Content[0].ShortTag() == "!!str" &&
					node.Content[0].Value == requested {
					return requested, true
				}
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
