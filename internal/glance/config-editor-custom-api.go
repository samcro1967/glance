package glance

import (
	"maps"
	"reflect"
	"slices"
)

type configEditorCustomAPISubrequest struct {
	Timeout *durationField `yaml:"timeout"`
}

func (*customAPISubrequests) configEditorNamedLeafType() reflect.Type {
	return reflect.TypeFor[configEditorCustomAPISubrequest]()
}

func (requests *customAPISubrequests) configEditorNamedValues(visit func(string, reflect.Value) bool) bool {
	keys := slices.Sorted(maps.Keys(*requests))
	for _, key := range keys[:min(len(keys), configInspectorMaxNodes)] {
		value := requests.configEditorNamedValue(key)
		if value.IsValid() && !visit(key, value) {
			return false
		}
	}
	return len(keys) <= configInspectorMaxNodes
}

func (requests *customAPISubrequests) configEditorNamedValue(key string) reflect.Value {
	request := (*requests)[key]
	if request == nil || !configEditorNamedKey(key) {
		return reflect.Value{}
	}
	// Omitted overrides are writable, but their inherited value may have
	// come from operator-owned configuration or a substituted default.
	subrequest := configEditorCustomAPISubrequest{}
	if request.configuredFields["timeout"] {
		timeout := request.Timeout
		subrequest.Timeout = &timeout
	}
	return reflect.ValueOf(subrequest)
}
