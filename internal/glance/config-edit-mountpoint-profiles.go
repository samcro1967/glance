package glance

import (
	"bytes"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	configEditMountpointAdd    = "add-approved-mountpoint"
	configEditMountpointRekey  = "change-approved-mountpoint"
	configEditMountpointRemove = "remove-approved-mountpoint"
	configEditMountpointHide   = "hide-approved-mountpoint"
	configEditMountpointShow   = "show-approved-mountpoint"
)

type configEditorMountpointProfile struct {
	Path     string `yaml:"path"`
	AgentURL string `yaml:"agent-url"`
}

func validateConfigEditorMountpointProfiles(profiles map[string]configEditorMountpointProfile) error {
	if len(profiles) > 32 {
		return errors.New("too many editor mountpoint profiles")
	}
	seen := make(map[configEditorMountpointProfile]bool)
	for name, profile := range profiles {
		if !configEditorNamedKey(name) || !filepath.IsAbs(profile.Path) || filepath.Clean(profile.Path) != profile.Path ||
			len(profile.Path) > 1024 || strings.Contains(profile.Path, "${") || strings.ContainsAny(profile.Path, "\x00\r\n") || seen[profile] {
			return errors.New("invalid or duplicate editor mountpoint profile")
		}
		seen[profile] = true
		if profile.AgentURL != "" {
			if _, err := validateExtensionEndpointURL(profile.AgentURL); err != nil || strings.ContainsAny(profile.AgentURL, "?#\\") ||
				strings.Contains(profile.AgentURL, "${") || strings.HasSuffix(profile.AgentURL, "/") || len(profile.AgentURL) > 256 {
				return errors.New("invalid editor mountpoint agent URL")
			}
		}
	}
	return nil
}

func configEditMountpointAction(action string) bool {
	switch action {
	case configEditMountpointAdd, configEditMountpointRekey, configEditMountpointRemove, configEditMountpointHide, configEditMountpointShow:
		return true
	}
	return false
}

func (profile configEditorMountpointProfile) matches(server serverStatsRequest) bool {
	if profile.AgentURL == "" {
		return server.Type == "local"
	}
	return server.Type != "local" && server.URL == profile.AgentURL
}

func configEditMountpointServer(item widget, parts []configEditStep) (serverStatsRequest, bool) {
	if item == nil || len(parts) < 3 || len(parts) > 4 || parts[0].key != "servers" ||
		parts[1].key != "" || parts[2].key != "mountpoints" {
		return serverStatsRequest{}, false
	}
	owner := configEditorStructValue(configEditorReflectOwner(reflect.ValueOf(item), parts[:2]))
	if !owner.IsValid() || owner.Type() != reflect.TypeFor[serverStatsRequest]() || !owner.CanInterface() {
		return serverStatsRequest{}, false
	}
	return owner.Interface().(serverStatsRequest), true
}

func configEditMountpointChoices(profiles map[string]configEditorMountpointProfile, server serverStatsRequest) []string {
	var choices []string
	for _, name := range slices.Sorted(maps.Keys(profiles)) {
		profile := profiles[name]
		if !profile.matches(server) {
			continue
		}
		if server.SystemInfoRequest != nil {
			if _, configured := server.Mountpoints[profile.Path]; configured {
				continue
			}
		}
		choices = append(choices, name)
	}
	return choices
}

func configEditMountpointSelectors(profiles map[string]configEditorMountpointProfile, source configEditSelector, item widget, limit int) []configEditSelector {
	if limit <= 0 || len(profiles) == 0 {
		return nil
	}
	var servers []serverStatsRequest
	switch widget := item.(type) {
	case *serverStatsWidget:
		servers = widget.Servers
	case *microServerStats:
		servers = widget.Servers
	default:
		return nil
	}
	var result []configEditSelector
	source.privilege = configEditorProfilePrivilege
	for i, server := range servers {
		parent := []configEditStep{{key: "servers"}, {index: i}, {key: "mountpoints"}}
		add := func(parts []configEditStep, action string) {
			if len(result) < limit {
				base := source
				base.parts, base.structure, base.property = parts, action, action
				result = append(result, base)
			}
		}
		choices := configEditMountpointChoices(profiles, server)
		if len(choices) > 0 {
			add(parent, configEditMountpointAdd)
		}
		if server.SystemInfoRequest == nil {
			continue
		}
		for _, alias := range slices.Sorted(maps.Keys(profiles)) {
			profile := profiles[alias]
			current, exists := server.Mountpoints[profile.Path]
			if !exists || !profile.matches(server) {
				continue
			}
			parts := append(slices.Clone(parent), configEditStep{key: profile.Path, label: alias})
			if len(choices) > 0 {
				add(parts, configEditMountpointRekey)
			}
			add(parts, configEditMountpointRemove)
			hidden := server.HideMountpointsByDefault
			if current.Hide != nil {
				hidden = *current.Hide
			}
			if hidden {
				add(parts, configEditMountpointShow)
			} else {
				add(parts, configEditMountpointHide)
			}
		}
		if len(result) == limit {
			break
		}
	}
	return result
}

func planConfigEditMountpoint(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	if selector.privilege != configEditorProfilePrivilege {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	location, item, _ := selector.widgetLocation(c)
	server, ok := configEditMountpointServer(item, selector.parts)
	if !ok {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	location = configEditWidgetSourcePath(item, tree, location)
	if len(location) == 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	profiles := configEditLiteralMountpointProfiles(d, c, tree)
	path := append(slices.Clone(location), selector.parts[:3]...)
	switch selector.structure {
	case configEditMountpointAdd, configEditMountpointRekey:
		choices := configEditMountpointChoices(profiles, server)
		alias, supplied := value.(string)
		if value == nil && len(choices) != 0 {
			alias, supplied = choices[0], true
		}
		if !supplied || !slices.Contains(choices, alias) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		if selector.structure == configEditMountpointAdd && len(selector.parts) == 3 {
			lines := []string{"name: " + strconv.Quote(strings.ReplaceAll(alias, "-", " ")), "hide: false"}
			// Server Stats uses one local server when the list is omitted or empty.
			// Materialize that same server to give its mountpoint a source owner.
			serversPath := path[:len(location)+1]
			servers := configEditOwner(tree, serversPath)
			if server.Type == "local" && selector.parts[1].index == 0 &&
				(servers == nil || servers.Kind == yaml.SequenceNode && len(servers.Content) == 0) {
				lines = []string{"type: local", "mountpoints:", "  " + configEditMappingKeyText(profiles[alias].Path) + ":", "    " + lines[0], "    " + lines[1]}
				return d.planConfigEditListAppend(tree, serversPath, 0, lines, nil, value != nil)
			}
			return d.planConfigEditNamedSettingsInsertion(tree, path, profiles[alias].Path, lines, value != nil)
		}
		if selector.structure != configEditMountpointRekey {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		old, ok := configEditExistingMountpoint(profiles, server, selector.parts)
		if !ok {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		owner := configEditOwner(tree, path)
		key, settings, token, err := d.configEditMountpointEntry(tree, path, old.Path)
		if err != nil {
			return configEditSequencePlan{}, err
		}
		if !directConfigEditorMapping(settings) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		replacement := *key
		replacement.Value, replacement.Style = profiles[alias].Path, yaml.DoubleQuotedStyle
		items := slices.Clone(owner.Content)
		items[slices.Index(items, key)] = &replacement
		return configEditSequencePlan{token: token, post: []byte(strconv.Quote(replacement.Value)), sequence: owner, items: items}, nil
	case configEditMountpointRemove, configEditMountpointHide, configEditMountpointShow:
		profile, ok := configEditExistingMountpoint(profiles, server, selector.parts)
		if !ok || value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		if selector.structure == configEditMountpointRemove {
			itemPath := append(path, configEditStep{key: profile.Path})
			plan, err := d.planConfigEditNamedSettingsRemoval(tree, itemPath, len(path))
			if err == nil {
				return plan, nil
			}
			return d.planConfigEditLastNamedEntryRemoval(tree, itemPath)
		}
		return d.planConfigEditMountpointVisibility(tree, path, profile.Path, selector.structure == configEditMountpointHide)
	}
	return configEditSequencePlan{}, errConfigEditOperations
}

// An operator can use ordinary variable substitution elsewhere. Never copy a
// substituted path into a widget definition or return a substituted alias.
func configEditLiteralMountpointProfiles(d *configEditDocument, c *config, tree *yaml.Node) map[string]configEditorMountpointProfile {
	profiles := c.Server.ConfigInspector.Editor.MountpointProfiles
	literal := make(map[string]configEditorMountpointProfile, len(profiles))
	parent := []configEditStep{{key: "server"}, {key: "config-inspector"}, {key: "editor"}, {key: "mountpoint-profiles"}}
	raw, expanded := configEditOwner(d.root, parent), configEditOwner(tree, parent)
	for alias, profile := range profiles {
		rawKey, configured := configEditMappingValue(raw, alias)
		expandedKey, active := configEditMappingValue(expanded, alias)
		if rawKey == nil || configured == nil || expandedKey == nil || active == nil ||
			!sameInspectorYAMLNode(rawKey, expandedKey) || !sameInspectorYAMLNode(configured, active) {
			continue
		}
		_, storedPath := configEditMappingValue(configured, "path")
		_, storedAgent := configEditMappingValue(configured, "agent-url")
		if configEditScalarNode(storedPath, profile.Path) &&
			(storedAgent == nil && profile.AgentURL == "" || configEditScalarNode(storedAgent, profile.AgentURL)) {
			literal[alias] = profile
		}
	}
	return literal
}

func configEditExistingMountpoint(profiles map[string]configEditorMountpointProfile, server serverStatsRequest, parts []configEditStep) (configEditorMountpointProfile, bool) {
	if len(parts) != 4 || server.SystemInfoRequest == nil {
		return configEditorMountpointProfile{}, false
	}
	profile, ok := profiles[parts[3].label]
	_, exists := server.Mountpoints[parts[3].key]
	return profile, ok && exists && profile.matches(server) && profile.Path == parts[3].key
}

func (d *configEditDocument) configEditMountpointEntry(tree *yaml.Node, path []configEditStep, name string) (key, settings *yaml.Node, token configEditToken, err error) {
	rawKey, raw := configEditMappingValue(configEditOwner(d.root, path), name)
	key, settings = configEditMappingValue(configEditOwner(tree, path), name)
	if rawKey == nil || raw == nil || key == nil || settings == nil ||
		!sameInspectorYAMLNode(rawKey, key) || !sameInspectorYAMLNode(raw, settings) {
		return nil, nil, configEditToken{}, errConfigEditSource
	}
	token, err = d.token(rawKey)
	return key, settings, token, err
}

func (d *configEditDocument) planConfigEditMountpointVisibility(tree *yaml.Node, path []configEditStep, name string, hide bool) (configEditSequencePlan, error) {
	key, settings, _, err := d.configEditMountpointEntry(tree, path, name)
	if err != nil || !directConfigEditorMapping(settings) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	encoded := strconv.FormatBool(hide)
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: encoded}
	rawKey, raw := configEditMappingValue(configEditOwner(d.root, path), name)
	_, existing := configEditMappingValue(settings, "hide")
	if existing != nil {
		var old bool
		if existing.Decode(&old) != nil || !configEditScalarNode(existing, old) || old == hide {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		token, err := d.explicitScalar(raw, "hide")
		if err != nil {
			return configEditSequencePlan{}, err
		}
		items := slices.Clone(settings.Content)
		items[slices.Index(items, existing)] = node
		return configEditSequencePlan{token: token, post: []byte(encoded), sequence: settings, items: items}, nil
	}
	token, indent, ending, ok := d.mappingInsert(raw, settings)
	index := 2
	if !ok {
		token, indent, ending, ok = d.mappingInsertBefore(raw, settings)
		index = 0
	}
	var suffix []byte
	empty := key != nil && raw.Style == yaml.FlowStyle && len(raw.Content) == 0
	if empty {
		token, suffix, indent, ending, ok = d.emptyBlockCollection(rawKey, raw)
	}
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	hideKey := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "hide"}
	return configEditSequencePlan{token: token, post: append(bytes.Clone(suffix), indent+"hide: "+encoded+ending...),
		sequence: settings, items: slices.Insert(slices.Clone(settings.Content), index, hideKey, node), expandEmptyCollection: empty}, nil
}
