package glance

import (
	"maps"
	"reflect"
	"slices"
	"strconv"

	"github.com/samcro1967/glance/pkg/sysinfo"
)

// Mountpoint keys identify filesystems. Keep YAML and the collector's map
// intact and project only the display setting, including for remote agents.
type configEditorMountpointMap map[string]sysinfo.MointpointRequest

type configEditorMountpointDisplay struct {
	Name string `yaml:"name" editor-semantic:"mountpoint-display-name" editor-help:"Change the display name without clearing it or changing the mountpoint path."`
}

func configEditorNamedAdapterType(typ reflect.Type) reflect.Type {
	if typ == reflect.TypeFor[map[string]sysinfo.MointpointRequest]() {
		return reflect.TypeFor[configEditorMountpointMap]()
	}
	return typ
}

func (*configEditorMountpointMap) configEditorNamedLeafType() reflect.Type {
	return reflect.TypeFor[configEditorMountpointDisplay]()
}

func (*configEditorMountpointMap) configEditorNamedLabel(index int) string {
	return "mountpoint-" + strconv.Itoa(index+1)
}

func (entries *configEditorMountpointMap) configEditorNamedValues(visit func(string, reflect.Value) bool) bool {
	keys := slices.Sorted(maps.Keys(*entries))
	for _, key := range keys[:min(len(keys), configInspectorMaxNodes)] {
		value := entries.configEditorNamedValue(key)
		if value.IsValid() && !visit(key, value) {
			return false
		}
	}
	return len(keys) <= configInspectorMaxNodes
}

func (entries *configEditorMountpointMap) configEditorNamedValue(key string) reflect.Value {
	entry, exists := (*entries)[key]
	if !exists || key == "" || key == entry.Name {
		return reflect.Value{}
	}
	return reflect.ValueOf(configEditorMountpointDisplay{Name: entry.Name})
}
