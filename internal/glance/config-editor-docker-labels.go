package glance

import (
	"maps"
	"reflect"
	"regexp"
	"slices"
)

// The runtime accepts an open map of literal label overrides. The editor
// projects only the known display labels. The YAML decoder and Docker
// request code continue to receive the complete map.
type dockerContainerLabelOverrides map[string]map[string]string

type configEditorDockerLabels struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Category    string `yaml:"category"`
	Hide        string `yaml:"hide" editor-semantic:"docker-label-flag" config-choices:"true,false"`
	SameTab     string `yaml:"same-tab" editor-semantic:"docker-label-flag" config-choices:"true,false"`
	URL         string `yaml:"url" editor-semantic:"navigation-url"`
}

func (*dockerContainerLabelOverrides) configPropertyValueType() reflect.Type {
	return reflect.TypeFor[configEditorDockerLabels]()
}

// Container names with dots cannot be represented as one inspector setting
// segment. Leave those keys available in the canonical YAML map.
var configEditorDockerContainerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (*dockerContainerLabelOverrides) configEditorNamedKey(name string) bool {
	return configEditorDockerContainerName.MatchString(name)
}

func (entries *dockerContainerLabelOverrides) configEditorNamedValues(visit func(string, reflect.Value) bool) bool {
	keys := slices.Sorted(maps.Keys(*entries))
	for _, key := range keys[:min(len(keys), configInspectorMaxNodes)] {
		value := entries.configEditorNamedValue(key)
		if value.IsValid() && !visit(key, value) {
			return false
		}
	}
	return len(keys) <= configInspectorMaxNodes
}

func (entries *dockerContainerLabelOverrides) configEditorNamedValue(name string) reflect.Value {
	labels, ok := (*entries)[name]
	if !ok || !entries.configEditorNamedKey(name) {
		return reflect.Value{}
	}
	return reflect.ValueOf(configEditorDockerLabels{
		Name: labels["name"], Description: labels["description"], Category: labels["category"],
		Hide: labels["hide"], SameTab: labels["same-tab"], URL: labels["url"],
	})
}
