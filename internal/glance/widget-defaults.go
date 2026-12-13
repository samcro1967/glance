package glance

import (
	"fmt"
	"strings"
)

// widgetDefaultsConfig represents user-configured defaults. Pointer fields
// preserve the distinction between an omitted value and an explicit zero,
// false, or empty value.
type widgetDefaultsConfig struct {
	Global widgetDefaultValues            `yaml:"global"`
	Types  map[string]widgetDefaultValues `yaml:"types"`
}

type widgetDefaultValues struct {
	Title             *string            `yaml:"title"`
	Icon              *customIconField   `yaml:"icon"`
	TitleURL          *string            `yaml:"title-url" editor-semantic:"navigation-url"`
	HideHeader        *bool              `yaml:"hide-header"`
	CSSClass          *string            `yaml:"css-class"`
	Cache             *durationField     `yaml:"cache"`
	CacheCron         *string            `yaml:"cache-cron" editor-semantic:"cache-schedule"`
	NewTab            *bool              `yaml:"new-tab"`
	Limit             *int               `yaml:"limit"`
	CollapseAfter     *int               `yaml:"collapse-after"`
	CollapseAfterRows *int               `yaml:"collapse-after-rows"`
	Timeout           *durationField     `yaml:"timeout"`
	AllowInsecure     *bool              `yaml:"allow-insecure"`
	Headers           map[string]string  `yaml:"headers"`
	BasicAuth         *basicAuthDefaults `yaml:"basic-auth"`
	Proxy             *proxyOptionsField `yaml:"proxy"`
}

type basicAuthDefaults struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

func (d widgetDefaultValues) configuredCapabilities() []widgetCapability {
	var capabilities []widgetCapability

	if d.Title != nil {
		capabilities = append(capabilities, widgetCapabilityTitle)
	}
	if d.Icon != nil {
		capabilities = append(capabilities, widgetCapabilityIcon)
	}
	if d.TitleURL != nil {
		capabilities = append(capabilities, widgetCapabilityTitleURL)
	}
	if d.HideHeader != nil {
		capabilities = append(capabilities, widgetCapabilityHideHeader)
	}
	if d.CSSClass != nil {
		capabilities = append(capabilities, widgetCapabilityCSSClass)
	}
	if d.Cache != nil || d.CacheCron != nil {
		capabilities = append(capabilities, widgetCapabilityCache)
	}
	if d.NewTab != nil {
		capabilities = append(capabilities, widgetCapabilityNewTab)
	}
	if d.Limit != nil {
		capabilities = append(capabilities, widgetCapabilityLimit)
	}
	if d.CollapseAfter != nil {
		capabilities = append(capabilities, widgetCapabilityCollapseAfter)
	}
	if d.CollapseAfterRows != nil {
		capabilities = append(capabilities, widgetCapabilityCollapseAfterRows)
	}
	if d.Timeout != nil {
		capabilities = append(capabilities, widgetCapabilityTimeout)
	}
	if d.AllowInsecure != nil {
		capabilities = append(capabilities, widgetCapabilityAllowInsecure)
	}
	if d.Headers != nil {
		capabilities = append(capabilities, widgetCapabilityHeaders)
	}
	if d.BasicAuth != nil {
		capabilities = append(capabilities, widgetCapabilityBasicAuth)
	}
	if d.Proxy != nil {
		capabilities = append(capabilities, widgetCapabilityProxy)
	}

	return capabilities
}

func validateWidgetDefaultCacheSchedule(path string, values widgetDefaultValues) error {
	if values.Cache != nil && values.CacheCron != nil {
		return fmt.Errorf("%s cannot configure both cache and cache-cron", path)
	}

	if values.CacheCron != nil {
		var base widgetBase
		if err := base.withCacheCron(*values.CacheCron); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}

	return nil
}

func widgetDefaultAllowedGlobally(capability widgetCapability) bool {
	for widgetType := range widgetRegistry {
		if widgetSupportsCapability(widgetType, capability, widgetCapabilityScopeGlobal) {
			return true
		}
	}
	return false
}

func validateWidgetDefaults(defaults widgetDefaultsConfig) error {
	if err := validateWidgetDefaultCacheSchedule("widget-defaults.global", defaults.Global); err != nil {
		return err
	}

	for _, capability := range defaults.Global.configuredCapabilities() {
		if !widgetDefaultAllowedGlobally(capability) {
			return fmt.Errorf("widget-defaults.global.%s is not globally configurable", capability)
		}
	}

	for widgetType, values := range defaults.Types {
		if err := validateWidgetDefaultCacheSchedule("widget-defaults.types."+widgetType, values); err != nil {
			return err
		}

		if _, ok := widgetRegistry[widgetType]; !ok {
			return fmt.Errorf("widget-defaults.types contains unknown widget type %q", widgetType)
		}

		for _, capability := range values.configuredCapabilities() {
			if !widgetSupportsCapability(widgetType, capability, widgetCapabilityScopeType) {
				return fmt.Errorf(
					"widget-defaults.types.%s.%s is not supported by widget type %q",
					widgetType,
					capability,
					widgetType,
				)
			}
		}
	}

	return nil
}

type widgetLimitSetter interface {
	setDefaultLimit(int)
}

type widgetCollapseAfterSetter interface {
	setDefaultCollapseAfter(int)
}

type widgetCollapseAfterRowsSetter interface {
	setDefaultCollapseAfterRows(int)
}

type widgetTimeoutSetter interface {
	setDefaultTimeout(durationField)
}

type widgetAllowInsecureSetter interface {
	setDefaultAllowInsecure(bool)
}

type widgetHeadersSetter interface {
	setDefaultHeaders(map[string]string)
}

type widgetBasicAuthSetter interface {
	setDefaultBasicAuth(basicAuthDefaults)
}

type widgetProxySetter interface {
	setDefaultProxy(proxyOptionsField) error
}

type widgetNewTabSetter interface {
	setDefaultNewTab(bool)
}

func resolveWidgetDefaultValues(widgetType string, defaults widgetDefaultsConfig) widgetDefaultValues {
	resolved := builtinWidgetDefaults[widgetType]
	resolved = overlayWidgetDefaultValues(resolved, defaults.Global)

	if typeDefaults, ok := defaults.Types[widgetType]; ok {
		resolved = overlayWidgetDefaultValues(resolved, typeDefaults)
	}

	return resolved
}

func resolveWidgetInstanceDefaults(candidate widget, base *widgetBase, defaults widgetDefaultsConfig) widgetDefaultValues {
	kind := widgetDefaultsType(candidate)
	resolved := resolveWidgetDefaultValues(kind, defaults)
	if base.EditorProviderPolicy == editorProviderIsolatedPolicy {
		// Request transport, volume and cadence belong to the copied recipe.
		// A presentation default can still apply to that widget.
		builtin := builtinWidgetDefaults[kind]
		resolved.Headers, resolved.BasicAuth = builtin.Headers, builtin.BasicAuth
		resolved.AllowInsecure, resolved.Proxy = builtin.AllowInsecure, builtin.Proxy
		resolved.Timeout, resolved.Limit = builtin.Timeout, builtin.Limit
		resolved.Cache, resolved.CacheCron = builtin.Cache, builtin.CacheCron
	}
	return resolved
}

func overlayWidgetDefaultValues(base, override widgetDefaultValues) widgetDefaultValues {
	if override.Title != nil {
		base.Title = override.Title
	}
	if override.Icon != nil {
		base.Icon = override.Icon
	}
	if override.TitleURL != nil {
		base.TitleURL = override.TitleURL
	}
	if override.HideHeader != nil {
		base.HideHeader = override.HideHeader
	}
	if override.CSSClass != nil {
		base.CSSClass = override.CSSClass
	}
	if override.Cache != nil {
		base.Cache = override.Cache
		base.CacheCron = nil
	}
	if override.CacheCron != nil {
		base.CacheCron = override.CacheCron
		base.Cache = nil
	}
	if override.NewTab != nil {
		base.NewTab = override.NewTab
	}
	if override.Limit != nil {
		base.Limit = override.Limit
	}
	if override.CollapseAfter != nil {
		base.CollapseAfter = override.CollapseAfter
	}
	if override.CollapseAfterRows != nil {
		base.CollapseAfterRows = override.CollapseAfterRows
	}
	if override.Timeout != nil {
		base.Timeout = override.Timeout
	}
	if override.AllowInsecure != nil {
		base.AllowInsecure = override.AllowInsecure
	}
	if override.Headers != nil {
		base.Headers = mergeStringMaps(base.Headers, override.Headers)
	}
	if override.BasicAuth != nil {
		base.BasicAuth = override.BasicAuth
	}
	if override.Proxy != nil {
		base.Proxy = override.Proxy
	}
	return base
}

func mergeStringMaps(base, override map[string]string) map[string]string {
	if base == nil && override == nil {
		return nil
	}

	merged := make(map[string]string, len(base)+len(override))
	overriddenNames := make(map[string]struct{}, len(override))
	for key, value := range override {
		merged[key] = value
		overriddenNames[strings.ToLower(key)] = struct{}{}
	}
	for key, value := range base {
		if _, exists := merged[key]; exists {
			continue
		}
		name := strings.ToLower(key)
		// Monitor validates conflicting case variants of a Host override before
		// using the request, so retain both spellings for that check.
		if _, exists := overriddenNames[name]; exists && name != "host" {
			continue
		}
		merged[key] = value
	}

	return merged
}

func applyWidgetCapabilityDefaults(candidate widget, defaults widgetDefaultsConfig) error {
	base, ok := widgetBaseOf(candidate)
	if !ok {
		return nil
	}

	resolved := resolveWidgetInstanceDefaults(candidate, base, defaults)

	if base.configuredFields["cache"] && base.configuredFields["cache-cron"] {
		return fmt.Errorf("cache and cache-cron cannot both be configured on the same widget")
	}

	if base.configuredFields["cache"] {
		base.CustomCacheCron = ""
	} else {
		cronExpression := base.CustomCacheCron
		if !base.configuredFields["cache-cron"] && resolved.CacheCron != nil {
			cronExpression = *resolved.CacheCron
		}

		if base.configuredFields["cache-cron"] || resolved.CacheCron != nil {
			base.CustomCacheDuration = 0
			base.CustomCacheCron = cronExpression
			if err := base.withCacheCron(cronExpression); err != nil {
				return err
			}
		}
	}

	if resolved.NewTab != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityNewTab, widgetCapabilityScopeType) &&
		!base.configuredFields["new-tab"] {
		if setter, ok := candidate.(widgetNewTabSetter); ok {
			setter.setDefaultNewTab(*resolved.NewTab)
		}
	}

	if resolved.Limit != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityLimit, widgetCapabilityScopeType) &&
		!base.configuredFields["limit"] {
		if setter, ok := candidate.(widgetLimitSetter); ok {
			setter.setDefaultLimit(*resolved.Limit)
		}
	}

	if resolved.CollapseAfter != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityCollapseAfter, widgetCapabilityScopeType) &&
		!base.configuredFields["collapse-after"] {
		if setter, ok := candidate.(widgetCollapseAfterSetter); ok {
			setter.setDefaultCollapseAfter(*resolved.CollapseAfter)
		}
	}

	if resolved.CollapseAfterRows != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityCollapseAfterRows, widgetCapabilityScopeType) &&
		!base.configuredFields["collapse-after-rows"] {
		if setter, ok := candidate.(widgetCollapseAfterRowsSetter); ok {
			setter.setDefaultCollapseAfterRows(*resolved.CollapseAfterRows)
		}
	}

	if resolved.Timeout != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityTimeout, widgetCapabilityScopeType) &&
		(!base.configuredFields["timeout"] || widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityTimeout, widgetCapabilityScopeChild)) {
		if setter, ok := candidate.(widgetTimeoutSetter); ok {
			setter.setDefaultTimeout(*resolved.Timeout)
		}
	}

	if resolved.AllowInsecure != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityAllowInsecure, widgetCapabilityScopeType) &&
		!base.configuredFields["allow-insecure"] {
		if setter, ok := candidate.(widgetAllowInsecureSetter); ok {
			setter.setDefaultAllowInsecure(*resolved.AllowInsecure)
		}
	}

	if resolved.Headers != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityHeaders, widgetCapabilityScopeType) {
		if setter, ok := candidate.(widgetHeadersSetter); ok {
			setter.setDefaultHeaders(resolved.Headers)
		}
	}

	if resolved.BasicAuth != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityBasicAuth, widgetCapabilityScopeType) {
		if setter, ok := candidate.(widgetBasicAuthSetter); ok {
			setter.setDefaultBasicAuth(*resolved.BasicAuth)
		}
	}

	if resolved.Proxy != nil &&
		widgetSupportsCapability(widgetDefaultsType(candidate), widgetCapabilityProxy, widgetCapabilityScopeType) &&
		!base.configuredFields["proxy"] {
		if setter, ok := candidate.(widgetProxySetter); ok {
			if err := setter.setDefaultProxy(*resolved.Proxy); err != nil {
				return err
			}
		}
	}

	return nil
}

func applyWidgetBaseDefaults(candidate widget, defaults widgetDefaultsConfig) {
	base, ok := widgetBaseOf(candidate)
	if !ok {
		return
	}

	resolved := resolveWidgetInstanceDefaults(candidate, base, defaults)

	if resolved.Title != nil && !base.configuredFields["title"] {
		base.Title = *resolved.Title
	}
	if resolved.Icon != nil && !base.configuredFields["icon"] {
		base.Icon = *resolved.Icon
	}
	if resolved.TitleURL != nil && !base.configuredFields["title-url"] {
		base.TitleURL = *resolved.TitleURL
	}
	if resolved.HideHeader != nil && !base.configuredFields["hide-header"] {
		base.HideHeader = *resolved.HideHeader
	}
	if resolved.CSSClass != nil && !base.configuredFields["css-class"] {
		base.CSSClass = *resolved.CSSClass
	}
	if !base.configuredFields["cache"] && !base.configuredFields["cache-cron"] {
		if resolved.Cache != nil {
			base.CustomCacheDuration = *resolved.Cache
			base.CustomCacheCron = ""
		}
		if resolved.CacheCron != nil {
			base.CustomCacheDuration = 0
			base.CustomCacheCron = *resolved.CacheCron
		}
	}
}

func widgetBaseOf(candidate widget) (*widgetBase, bool) {
	type widgetBaseProvider interface {
		getWidgetBase() *widgetBase
	}

	provider, ok := candidate.(widgetBaseProvider)
	if !ok {
		return nil, false
	}

	return provider.getWidgetBase(), true
}

func applyWidgetDefaultsTree(
	candidate widget,
	defaults widgetDefaultsConfig,
) (widgetDefaultsLogSummary, error) {
	summary := widgetDefaultsLogSummary{widgets: 1}

	for _, field := range widgetDefaultOverrideFields(candidate, defaults) {
		summary.overrides = append(summary.overrides, widgetDefaultOverrideLog{
			widgetType: candidate.GetType(),
			field:      field,
		})
	}

	applyWidgetBaseDefaults(candidate, defaults)

	if err := applyWidgetCapabilityDefaults(candidate, defaults); err != nil {
		return widgetDefaultsLogSummary{}, formatWidgetInitError(err, candidate)
	}

	container, ok := candidate.(widgetContainer)
	if !ok {
		return summary, nil
	}

	children := container.childWidgets()
	for i := range children {
		child := children[i]
		if _, invalid := child.(*invalidConfiguredWidget); invalid {
			continue
		}
		if _, invalid := child.(*invalidConfiguredMicroWidget); invalid {
			continue
		}
		if _, micro := child.(microWidget); micro {
			descriptor := microWidgetRegistry[child.GetType()]
			if !descriptor.applyWidgetDefaults {
				continue
			}
		}

		childSummary, err := applyWidgetDefaultsTree(child, defaults)
		if err != nil {
			generatedLine := 0
			if base, ok := widgetBaseOf(child); ok {
				generatedLine = base.configLine
			}
			children[i] = newInvalidConfiguredWidget(
				child,
				child.GetType(),
				generatedLine,
				err,
			)
			continue
		}
		summary.add(childSummary)
	}

	return summary, nil
}
