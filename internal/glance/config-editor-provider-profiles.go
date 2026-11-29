package glance

import (
	"errors"
	"maps"
	"slices"
)

// Profiles are operator-owned request configurations. The editor receives
// the identifier only. The planner reads the literal source separately so
// variables are never copied from their expanded runtime representation.
type configEditorProviderProfile struct {
	Type     string         `yaml:"type"`
	Micro    bool           `yaml:"micro"`
	Disabled bool           `yaml:"disabled"`
	Settings map[string]any `yaml:"settings"`
}

func validateConfigEditorProviderProfiles(profiles map[string]configEditorProviderProfile, restrictedTemplates bool) error {
	if len(profiles) > 32 {
		return errors.New("provider-profiles accepts at most 32 entries")
	}
	for name, profile := range profiles {
		if !configEditorNamedKey(name) || !configEditorProviderProfileType(profile.Type) {
			return errors.New("provider-profiles requires bounded identifiers and supported provider types")
		}
		owner := configEditorStructValue(configEditWidgetOwner(profile.Type, profile.Micro))
		if !owner.IsValid() || len(profile.Settings) == 0 {
			return errors.New("provider-profiles requires a registered destination type and settings")
		}
		fields := configEditorFields()(owner.Type())
		var templateFields []string
		if value, found := profile.Settings["editor-template-json-fields"]; found {
			list, ok := value.([]any)
			if !ok || len(list) > 32 {
				return errors.New("provider-profiles requires a bounded template disclosure list")
			}
			for _, item := range list {
				field, ok := item.(string)
				if !ok || !configEditTemplateJSONPath.MatchString(field) {
					return errors.New("provider-profiles requires literal JSON field paths")
				}
				templateFields = append(templateFields, field)
			}
		}
		for key, value := range profile.Settings {
			field, found := fields[key]
			if !found || field.replacement != "" || key == "type" || key == "position" || key == "widgets" || key == editorProviderPolicyKey {
				return errors.New("provider-profiles contains an unsupported setting")
			}
			if key == "allow-potentially-dangerous-html" && value != false {
				return errors.New("provider-profiles does not enable unsafe extension HTML")
			}
			if key == "template" || key == "expanded-template" {
				text, ok := value.(string)
				if !ok || !restrictedTemplates || !validConfigEditTemplate(text, true, templateFields) {
					return errors.New("provider-profiles templates require the existing restricted-template policy")
				}
			}
		}
	}
	return nil
}

func configEditorProviderProfileType(kind string) bool {
	switch kind {
	case "arr", "calendar", "change-detection", "custom-api", "dilbert", "dns-stats", "docker", "docker-containers",
		"environment", "extension", "ics-events", "latest-media", "lobsters", "markdown", "media-history", "monitor", "now-playing",
		"prometheus", "reddit", "releases", "repository", "rss", "seerr", "server-stats", "torrenting":
		return true
	default:
		return false
	}
}

func configEditProviderProfileSelectors(c *config, selectors []configEditSelector) []configEditSelector {
	var result []configEditSelector
	editor := c.Server.ConfigInspector.Editor
	profiles := editor.ProviderProfiles
	ids := slices.Sorted(maps.Keys(profiles))
	for _, selector := range selectors {
		if selector.structure != configEditAppendWidget && selector.structure != configEditRemove {
			continue
		}
		kinds := configEditWidgetTypes(c, selector)
		micro := configEditMicroDestination(c, selector)
		replace := selector.structure == configEditRemove
		var removable bool
		if replace {
			_, item, _ := selector.widgetLocation(c)
			if item == nil {
				continue
			}
			kinds = []string{item.GetType()}
			_, micro = item.(microWidget)
			base, _ := widgetBaseOf(item)
			removable = configEditorProviderProfileType(item.GetType()) &&
				(editor.AllowLegacyProviderRemoval || base != nil && base.EditorProviderPolicy == editorProviderIsolatedPolicy)
		}
		var options []string
		for _, id := range ids {
			profile := profiles[id]
			if !profile.Disabled && profile.Micro == micro && slices.Contains(kinds, profile.Type) {
				options = append(options, id)
			}
		}
		if len(options) != 0 {
			selector.privilege = configEditorProfilePrivilege
			selector.profileOptions = options
			if replace {
				selector.structure, selector.property = configEditProviderProfileReplace, configEditProviderProfileReplace
				result = append(result, selector)
			} else {
				selector.structure, selector.property = configEditProviderProfileAppend, configEditProviderProfileAppend
				result = append(result, selector)
			}
		}
		if replace && (removable || len(options) > 0) {
			selector.privilege = configEditorProfilePrivilege
			selector.profileOptions = options
			selector.structure, selector.property = configEditProviderProfileRemove, configEditProviderProfileRemove
			result = append(result, selector)
		}
	}
	return result
}
