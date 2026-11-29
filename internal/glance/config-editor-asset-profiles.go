package glance

import (
	"errors"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const configEditorStylesheetProperty = "custom-css-file"

type configEditorAssetProfile struct {
	Stylesheet string `yaml:"stylesheet"`
}

// Stylesheets can execute browser CSS on the dashboard origin. The operator
// authorizes exact served assets, and an editor can only select their labels.
func configEditorSafeStylesheet(value string) bool {
	asset, ok := strings.CutPrefix(value, "/assets/")
	if !ok || len(value) > 160 || path.Ext(asset) != ".css" {
		return false
	}
	for _, component := range strings.Split(asset, "/") {
		if !configEditorIconAssetPart.MatchString(component) {
			return false
		}
	}
	return true
}

func validateConfigEditorAssetProfiles(profiles map[string]configEditorAssetProfile) error {
	if len(profiles) > 64 {
		return errors.New("editor asset-profiles exceeds the allowed count")
	}
	paths := make(map[string]bool, len(profiles))
	for name, profile := range profiles {
		if !configEditorNamedKey(name) || !configEditorSafeStylesheet(profile.Stylesheet) || paths[profile.Stylesheet] {
			return errors.New("editor asset-profiles requires unique labels and local stylesheet assets")
		}
		paths[profile.Stylesheet] = true
	}
	return nil
}

func configEditorStylesheetSelectors(c *config, scope configEditorScope) []configEditSelector {
	if !scope.profiles || c.Server.AssetsPath == "" || len(c.Server.ConfigInspector.Editor.AssetProfiles) == 0 {
		return nil
	}
	base := configEditSelector{
		property: configEditorStylesheetProperty, parts: []configEditStep{{key: "theme"}},
		privilege: configEditorProfilePrivilege,
	}
	var selectors []configEditSelector
	if scope.includesGlobal() {
		global := base
		global.scope = configEditorGlobalScope
		selectors = append(selectors, global)
		for name := range c.Theme.Presets.Items() {
			preset := global
			preset.parts = []configEditStep{{key: "theme"}, {key: "presets"}, {key: name}}
			if configEditNamedSettingsName(preset, nil, name) {
				selectors = append(selectors, preset)
			}
		}
	}
	for index := range c.Pages {
		if scope.includesPage(index) {
			page := base
			page.page = index
			selectors = append(selectors, page)
		}
	}
	return selectors
}

func (selector configEditSelector) stylesheetProfile() bool {
	return selector.privilege == configEditorProfilePrivilege && selector.property == configEditorStylesheetProperty
}

func (selector configEditSelector) resolveStylesheetProfile(c *config) ([]configEditStep, string, configEditorScalar, bool) {
	if c.Server.AssetsPath == "" || len(c.Server.ConfigInspector.Editor.AssetProfiles) == 0 ||
		selector.region != "" || len(selector.widgets) != 0 || len(selector.parts) == 0 || selector.parts[0].key != "theme" {
		return nil, "", configEditorScalar{}, false
	}
	path := selector.parts
	var value string
	switch {
	case selector.scope == configEditorGlobalScope && len(path) == 1:
		value = c.Theme.CustomCSSFile
	case selector.scope == configEditorGlobalScope && len(path) == 3 && path[1].key == "presets" &&
		configEditNamedSettingsName(selector, nil, path[2].key):
		preset, exists := c.Theme.Presets.Get(path[2].key)
		if !exists || preset == nil {
			return nil, "", configEditorScalar{}, false
		}
		value = preset.CustomCSSFile
	case selector.scope == "" && len(path) == 1 && selector.page >= 0 && selector.page < len(c.Pages):
		path = []configEditStep{{key: "pages"}, {index: selector.page}, {key: "theme"}}
		value = c.Pages[selector.page].Theme.CustomCSSFile
	default:
		return nil, "", configEditorScalar{}, false
	}
	return path, configEditorStylesheetProperty, configEditorScalar{kind: "approved-stylesheet", value: value}, true
}

func configEditorLiteralStylesheetProfile(document *configEditDocument, c *config, tree *yaml.Node, label string) (configEditorAssetProfile, bool) {
	profile, ok := c.Server.ConfigInspector.Editor.AssetProfiles[label]
	if !ok || !configEditorSafeStylesheet(profile.Stylesheet) {
		return configEditorAssetProfile{}, false
	}
	path := []configEditStep{{key: "server"}, {key: "config-inspector"}, {key: "editor"}, {key: "asset-profiles"}}
	rawKey, rawProfile := configEditMappingValue(configEditOwner(document.root, path), label)
	expandedKey, expandedProfile := configEditMappingValue(configEditOwner(tree, path), label)
	if !configEditScalarNode(rawKey, label) || !configEditScalarNode(expandedKey, label) || rawProfile == nil ||
		expandedProfile == nil || !sameInspectorYAMLNode(rawProfile, expandedProfile) {
		return configEditorAssetProfile{}, false
	}
	_, stylesheet := configEditMappingValue(rawProfile, "stylesheet")
	return profile, configEditScalarNode(stylesheet, profile.Stylesheet)
}

func configEditorStylesheetProfileValue(document *configEditDocument, c *config, tree *yaml.Node, value any) (any, bool) {
	if _, ok := value.(configEditReset); ok {
		return value, true
	}
	name, ok := value.(string)
	if !ok {
		return nil, false
	}
	profile, ok := configEditorLiteralStylesheetProfile(document, c, tree, name)
	if !ok {
		return nil, false
	}
	root, err := os.OpenRoot(c.Server.AssetsPath)
	if err != nil {
		return nil, false
	}
	defer func() { _ = root.Close() }()
	return profile.Stylesheet, configEditorStylesheetExists(root, profile.Stylesheet)
}

func configEditorStylesheetExists(root *os.Root, value string) bool {
	name, allowed := strings.CutPrefix(value, "/assets/")
	if !allowed {
		return false
	}
	info, err := root.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

func configEditorAvailableStylesheetProfiles(document *configEditDocument, c *config, tree *yaml.Node) []string {
	root, err := os.OpenRoot(c.Server.AssetsPath)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	profiles := c.Server.ConfigInspector.Editor.AssetProfiles
	return slices.DeleteFunc(slices.Sorted(maps.Keys(profiles)), func(label string) bool {
		profile, ok := configEditorLiteralStylesheetProfile(document, c, tree, label)
		return !ok || !configEditorStylesheetExists(root, profile.Stylesheet)
	})
}

func configEditorStylesheetProfileField(c *config, field *configEditorField, options []string) {
	profiles := c.Server.ConfigInspector.Editor.AssetProfiles
	field.Options = options
	selected, _ := field.Value.(string)
	field.Kind, field.Value = "profile-choice", ""
	for _, name := range field.Options {
		if profiles[name].Stylesheet == selected {
			field.Value = name
			break
		}
	}
	field.Help = "Choose an operator-approved stylesheet."
}
