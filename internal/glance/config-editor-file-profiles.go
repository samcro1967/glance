package glance

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	configEditorFileProfileMaxBytes    = 4 << 20
	configEditorMarkdownSourceMaxBytes = 32 << 10
)

var errConfigEditorFileProfile = errors.New("approved file profile is unavailable")

type configEditorFileProfile struct {
	Kind string `yaml:"kind"`
	Path string `yaml:"path"`
}

func validateConfigEditorFileProfiles(root string, profiles map[string]configEditorFileProfile) error {
	if len(profiles) == 0 && root == "" {
		return nil
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == string(filepath.Separator) || len(profiles) > 64 {
		return errors.New("file profiles require a dedicated absolute root and at most 64 entries")
	}
	for id, profile := range profiles {
		if !configEditorNamedKey(id) || !profile.valid() {
			return errors.New("file profiles require valid labels and relative Markdown or ICS paths")
		}
	}
	return nil
}

func (profile configEditorFileProfile) valid() bool {
	if !filepath.IsLocal(profile.Path) || filepath.Clean(profile.Path) != profile.Path || len(profile.Path) > 256 {
		return false
	}
	for _, part := range strings.Split(profile.Path, string(filepath.Separator)) {
		if !configEditorIconAssetPart.MatchString(part) {
			return false
		}
	}
	ext := filepath.Ext(profile.Path)
	return profile.Kind == "markdown" && (ext == ".md" || ext == ".markdown") || profile.Kind == "ics" && ext == ".ics"
}

func (p *widgetProviders) openConfigFileProfile(kind, label string) *os.File {
	if p == nil || p.fileProfileRoot == "" {
		return nil
	}
	profile, ok := p.fileProfiles[label]
	if !ok || profile.Kind != kind || !profile.valid() {
		return nil
	}
	root := openInspectorRoot(p.fileProfileRoot)
	if root == nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	file, info := openConfigEditSource(root, filepath.Join(p.fileProfileRoot, profile.Path), nil)
	if file == nil {
		return nil
	}
	if info.Size() > configEditorFileProfileMaxBytes {
		_ = file.Close()
		return nil
	}
	return file
}

func (p *widgetProviders) readConfigFileProfile(ctx context.Context, kind, label string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file := p.openConfigFileProfile(kind, label)
	if file == nil {
		return nil, errConfigEditorFileProfile
	}
	defer func() { _ = file.Close() }()
	body, err := io.ReadAll(io.LimitReader(file, configEditorFileProfileMaxBytes+1))
	if err != nil || len(body) > configEditorFileProfileMaxBytes {
		return nil, errConfigEditorFileProfile
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return body, nil
}

func validateConfiguredFileProfiles(config *config) error {
	profiles := config.Server.ConfigInspector.Editor.FileProfiles
	visit := func(candidate widget) bool {
		switch widget := candidate.(type) {
		case *markdownWidget:
			return widget.FileProfile == "" || profiles[widget.FileProfile].Kind == "markdown"
		case *calendarWidget:
			return configFileProfileSourcesValid(widget.Sources, profiles)
		case *icsEventsWidget:
			return configFileProfileSourcesValid(widget.Sources, profiles)
		default:
			return true
		}
	}
	for i := range config.Pages {
		page := &config.Pages[i]
		if !configFileProfileWidgetsValid(page.HeadWidgets, visit) || !configFileProfileWidgetsValid(page.BottomWidgets, visit) {
			return errConfigEditorFileProfile
		}
		for _, column := range page.Columns {
			if !configFileProfileWidgetsValid(column.Widgets, visit) {
				return errConfigEditorFileProfile
			}
		}
	}
	return nil
}

func configFileProfileWidgetsValid(widgets widgets, visit func(widget) bool) bool {
	for _, widget := range collectRefreshWidgets(widgets) {
		if !visit(widget) {
			return false
		}
	}
	return true
}

func configFileProfileSourcesValid(sources []icsEventSource, profiles map[string]configEditorFileProfile) bool {
	for _, source := range sources {
		if source.FileProfile != "" && profiles[source.FileProfile].Kind != "ics" {
			return false
		}
	}
	return true
}

// File access is authorized independently of provider connectivity. A provider
// profile can use a literal file label backed by a literal, available file.
func configEditProviderProfileFilesAllowed(document *configEditDocument, c *config, tree, rawWidget, expandedWidget *yaml.Node, kind string, requireAvailable bool) bool {
	switch kind {
	case "markdown":
		_, raw := configEditMappingValue(rawWidget, "source")
		_, expanded := configEditMappingValue(expandedWidget, "source")
		if (raw != nil || expanded != nil) &&
			(raw == nil || expanded == nil || raw.Kind != yaml.ScalarNode || raw.ShortTag() != "!!str" ||
				len(raw.Value) > configEditorMarkdownSourceMaxBytes || strings.Contains(raw.Value, "${") ||
				!sameInspectorYAMLNode(raw, expanded)) {
			return false
		}
		return configEditFileProfileSettingAllowed(document, c, tree, rawWidget, expandedWidget, kind, requireAvailable)
	case "calendar", "ics-events":
		_, raw := configEditMappingValue(rawWidget, "sources")
		_, expanded := configEditMappingValue(expandedWidget, "sources")
		if raw == nil && expanded == nil {
			return true
		}
		if raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || expanded.Kind != yaml.SequenceNode ||
			len(raw.Content) != len(expanded.Content) {
			return false
		}
		for i, source := range raw.Content {
			if !configEditFileProfileSettingAllowed(document, c, tree, source, expanded.Content[i], "ics", requireAvailable) {
				return false
			}
		}
	}
	return true
}

func configEditFileProfileSettingAllowed(document *configEditDocument, c *config, tree, raw, expanded *yaml.Node, kind string, requireAvailable bool) bool {
	if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) {
		return false
	}
	if _, file := configEditMappingValue(raw, "file"); file != nil {
		return false
	}
	_, source := configEditMappingValue(raw, "file-profile")
	_, effective := configEditMappingValue(expanded, "file-profile")
	if source == nil && effective == nil {
		return true
	}
	if effective == nil || !configEditorNamedKey(effective.Value) || !configEditScalarNode(source, effective.Value) ||
		!configEditScalarNode(effective, effective.Value) {
		return false
	}
	editor := c.Server.ConfigInspector.Editor
	path := []configEditStep{{key: "server"}, {key: "config-inspector"}, {key: "editor"}}
	rawOwner, expandedOwner := configEditOwner(document.root, path), configEditOwner(tree, path)
	_, rawRoot := configEditMappingValue(rawOwner, "file-profile-root")
	_, expandedRoot := configEditMappingValue(expandedOwner, "file-profile-root")
	_, rawProfiles := configEditMappingValue(rawOwner, "file-profiles")
	_, expandedProfiles := configEditMappingValue(expandedOwner, "file-profiles")
	rawKey, rawProfile := configEditMappingValue(rawProfiles, effective.Value)
	expandedKey, expandedProfile := configEditMappingValue(expandedProfiles, effective.Value)
	profile, ok := editor.FileProfiles[effective.Value]
	if !ok || profile.Kind != kind || !configEditScalarNode(rawRoot, editor.FileProfileRoot) ||
		!configEditScalarNode(expandedRoot, editor.FileProfileRoot) || !configEditScalarNode(rawKey, effective.Value) ||
		!configEditScalarNode(expandedKey, effective.Value) || rawProfile == nil || expandedProfile == nil ||
		!sameInspectorYAMLNode(rawProfile, expandedProfile) {
		return false
	}
	_, rawKind := configEditMappingValue(rawProfile, "kind")
	_, rawPath := configEditMappingValue(rawProfile, "path")
	if !configEditScalarNode(rawKind, kind) || !configEditScalarNode(rawPath, profile.Path) {
		return false
	}
	if !requireAvailable {
		return true
	}
	providers := widgetProviders{fileProfileRoot: editor.FileProfileRoot, fileProfiles: editor.FileProfiles}
	file := providers.openConfigFileProfile(kind, effective.Value)
	if file == nil {
		return false
	}
	_ = file.Close()
	return true
}
