package glance

import (
	"bytes"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	configEditProviderProfileAppend  = "append-provider-profile"
	configEditProviderProfileReplace = "replace-provider-profile"
	configEditProviderProfileRemove  = "remove-provider-profile"
)

func configEditProviderProfileAction(action string) bool {
	return action == configEditProviderProfileAppend || action == configEditProviderProfileReplace || action == configEditProviderProfileRemove
}

var configEditProviderProfileReference = regexp.MustCompile(`^\$\{(?:(?:env:|readFileFromEnv:)?[A-Z0-9_]+|secret:[a-zA-Z0-9_-]+)\}$`)

// Prove that substitution cannot replace a key, add a collection member,
// or materialize a secret into the YAML written by the editor.
func configEditProviderProfileRawSafe(raw, expanded *yaml.Node) bool {
	if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) {
		return false
	}
	for _, key := range []string{"type", "position", "widgets"} {
		if _, value := configEditMappingValue(raw, key); value != nil {
			return false
		}
	}
	budget := configInspectorMaxNodes
	return configEditProviderProfileNodesSafe(raw, expanded, false, 0, &budget)
}

func configEditProviderProfileNodesSafe(raw, expanded *yaml.Node, sensitive bool, depth int, budget *int) bool {
	if raw == nil || expanded == nil || raw.Kind != expanded.Kind || raw.Anchor != "" || expanded.Anchor != "" ||
		raw.Style&yaml.TaggedStyle != 0 || expanded.Style&yaml.TaggedStyle != 0 ||
		len(raw.Content) != len(expanded.Content) || depth > configInspectorMaxSyntaxDepth || *budget == 0 {
		return false
	}
	*budget--
	switch raw.Kind {
	case yaml.MappingNode:
		if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) {
			return false
		}
		for i := 0; i < len(raw.Content); i += 2 {
			key, compiledKey := raw.Content[i], expanded.Content[i]
			if depth == 0 && slices.Contains([]string{"template", "expanded-template", "editor-template-json-fields", "allow-potentially-dangerous-html"}, key.Value) &&
				!sameInspectorYAMLNode(raw.Content[i+1], expanded.Content[i+1]) {
				return false
			}
			if !sameInspectorYAMLNode(key, compiledKey) || strings.HasPrefix(key.Value, "$") ||
				!configEditProviderProfileNodesSafe(raw.Content[i+1], expanded.Content[i+1],
					sensitive || configEditProviderProfileSensitiveKey(key.Value), depth+1, budget) {
				return false
			}
		}
		return true
	case yaml.SequenceNode:
		for i, value := range raw.Content {
			if !configEditProviderProfileNodesSafe(value, expanded.Content[i], sensitive, depth+1, budget) {
				return false
			}
		}
		return true
	case yaml.ScalarNode:
		if configEditProviderProfileReference.MatchString(raw.Value) && raw.ShortTag() == "!!str" {
			// A public value such as a title, link or inline content may
			// reach the dashboard after activation. Only credential
			// values can resolve from deployment secrets.
			return sensitive && !sameInspectorYAMLNode(raw, expanded)
		}
		return !sensitive && !strings.Contains(raw.Value, "${") && !strings.Contains(raw.Value, "$include") &&
			configEditProviderProfileLiteralSafe(raw.Value) && sameInspectorYAMLNode(raw, expanded)
	default:
		return false
	}
}

func configEditProviderProfileSensitiveKey(key string) bool {
	key = strings.ToLower(key)
	compact := strings.NewReplacer("-", "", "_", "").Replace(key)
	switch compact {
	case "authorization", "proxyauthorization", "basicauth", "cookie", "headers", "credential", "credentials", "key", "password",
		"secret", "token", "signature", "sig", "session", "sessionid",
		"awsaccesskeyid", "googleaccessid", "keypairid", "xamzcredential", "xamzsignature", "xgoogcredential", "xgoogsignature":
		return true
	}
	for _, suffix := range []string{"apikey", "password", "token", "secret", "privatekey", "accesskey"} {
		if strings.HasSuffix(compact, suffix) {
			return true
		}
	}
	return false
}

func configEditProviderProfileLiteralSafe(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return true
	}
	if parsed.User != nil {
		return false
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return false
	}
	for key := range query {
		if configEditProviderProfileSensitiveKey(key) {
			return false
		}
	}
	return true
}

// The include walker has already flattened the raw syntax. Verify every
// setting still belongs to the profile's proven physical occurrence, so a
// nested include cannot be copied as if it were part of the approved map.
func (d *configEditDocument) providerProfileOccurrence(node *yaml.Node, occurrence int) bool {
	if node.Line < 1 || node.Line > len(d.parsed.inspectorOccurrences) ||
		int(d.parsed.inspectorOccurrences[node.Line-1]) != occurrence {
		return false
	}
	if node.Kind == yaml.ScalarNode {
		span, ok := d.spans[node]
		if !ok || span.Decorated || span.Start.Line < 1 {
			return false
		}
		last := span.End.Line
		if span.End.Column == 1 && last > span.Start.Line {
			last--
		}
		if last > len(d.parsed.inspectorOccurrences) {
			return false
		}
		for line := span.Start.Line; line <= last; line++ {
			if int(d.parsed.inspectorOccurrences[line-1]) != occurrence {
				return false
			}
		}
	}
	for _, child := range node.Content {
		if !d.providerProfileOccurrence(child, occurrence) {
			return false
		}
	}
	return true
}

func configEditProviderProfileCopy(node *yaml.Node) *yaml.Node {
	copy := *node
	copy.HeadComment, copy.LineComment, copy.FootComment = "", "", ""
	if len(node.Content) != 0 && (node.Kind == yaml.MappingNode || node.Kind == yaml.SequenceNode) {
		// Generated entries use the same block form the inverse splice verifies.
		copy.Style &^= yaml.FlowStyle
	}
	copy.Content = make([]*yaml.Node, len(node.Content))
	for i, child := range node.Content {
		copy.Content[i] = configEditProviderProfileCopy(child)
	}
	return &copy
}

func configEditDisableProfileRedirects(raw, expanded *yaml.Node) bool {
	_, rawValue := configEditMappingValue(raw, "follow-redirects")
	_, expandedValue := configEditMappingValue(expanded, "follow-redirects")
	if rawValue != nil || expandedValue != nil {
		return configEditScalarNode(rawValue, false) && configEditScalarNode(expandedValue, false)
	}
	for _, request := range []*yaml.Node{raw, expanded} {
		if !directConfigEditorMapping(request) {
			return false
		}
		request.Content = append(request.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "follow-redirects"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"})
	}
	return true
}

func configEditProviderProfileRedirectPolicy(kind string, raw, expanded *yaml.Node) bool {
	if kind != "custom-api" && kind != "extension" {
		return true
	}
	if !configEditDisableProfileRedirects(raw, expanded) {
		return false
	}
	if kind != "custom-api" {
		return true
	}
	_, subrequests := configEditMappingValue(raw, "subrequests")
	_, effectiveSubrequests := configEditMappingValue(expanded, "subrequests")
	if subrequests == nil || subrequests.ShortTag() == "!!null" {
		return true
	}
	if !directConfigEditorMapping(subrequests) || !directConfigEditorMapping(effectiveSubrequests) {
		return false
	}
	for i := 1; i < len(subrequests.Content); i += 2 {
		if !configEditDisableProfileRedirects(subrequests.Content[i], effectiveSubrequests.Content[i]) {
			return false
		}
	}
	return true
}

func readConfigEditProviderProfile(d *configEditDocument, c *config, tree *yaml.Node, id string, profile configEditorProviderProfile, position *yaml.Node, requireAvailable bool) (rawWidget, effectiveWidget *yaml.Node, err error) {
	profilePath := []configEditStep{{key: "server"}, {key: "config-inspector"}, {key: "editor"}, {key: "provider-profiles"}}
	rawKey, raw := configEditMappingValue(configEditOwner(d.root, profilePath), id)
	effectiveKey, expanded := configEditMappingValue(configEditOwner(tree, profilePath), id)
	if rawKey == nil || effectiveKey == nil || !sameInspectorYAMLNode(rawKey, effectiveKey) {
		return nil, nil, errConfigEditSource
	}
	token, err := d.token(rawKey)
	if err != nil {
		return nil, nil, err
	}
	_, rawType := configEditMappingValue(raw, "type")
	_, effectiveType := configEditMappingValue(expanded, "type")
	_, rawMicro := configEditMappingValue(raw, "micro")
	_, effectiveMicro := configEditMappingValue(expanded, "micro")
	_, rawDisabled := configEditMappingValue(raw, "disabled")
	_, effectiveDisabled := configEditMappingValue(expanded, "disabled")
	_, rawSettings := configEditMappingValue(raw, "settings")
	_, effectiveSettings := configEditMappingValue(expanded, "settings")
	fieldCount := 4
	if rawMicro != nil {
		fieldCount += 2
	}
	if rawDisabled != nil {
		fieldCount += 2
	}
	if profile.Disabled || !configEditScalarNode(rawType, profile.Type) || !configEditScalarNode(effectiveType, profile.Type) ||
		len(raw.Content) != fieldCount || len(raw.Content) != len(expanded.Content) ||
		!(rawDisabled == nil && effectiveDisabled == nil ||
			configEditScalarNode(rawDisabled, false) && configEditScalarNode(effectiveDisabled, false)) ||
		!(rawMicro == nil && effectiveMicro == nil && !profile.Micro ||
			configEditScalarNode(rawMicro, profile.Micro) && configEditScalarNode(effectiveMicro, profile.Micro)) ||
		!configEditProviderProfileRawSafe(rawSettings, effectiveSettings) || !d.providerProfileOccurrence(raw, token.occurrence) ||
		!configEditProviderProfileFilesAllowed(d, c, tree, rawSettings, effectiveSettings, profile.Type, requireAvailable) {
		return nil, nil, errConfigEditSource
	}
	typeKey := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "type"}
	typeValue := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: profile.Type}
	rawWidget = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{typeKey, typeValue}}
	effectiveWidget = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{typeKey, typeValue}}
	rawWidget.Content = append(rawWidget.Content, configEditProviderProfileCopy(rawSettings).Content...)
	effectiveWidget.Content = append(effectiveWidget.Content, configEditProviderProfileCopy(effectiveSettings).Content...)
	if !configEditProviderProfileRedirectPolicy(profile.Type, rawWidget, effectiveWidget) {
		return nil, nil, errConfigEditSource
	}
	for _, node := range []*yaml.Node{rawWidget, effectiveWidget} {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: editorProviderPolicyKey},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: editorProviderIsolatedPolicy})
	}
	base := widgetBase{Type: profile.Type, EditorProviderPolicy: editorProviderIsolatedPolicy}
	if err = base.configureEditorProviderPolicy(effectiveWidget); err != nil {
		return nil, nil, errConfigEditSource
	}
	if position != nil {
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "position"}
		rawWidget.Content = append(rawWidget.Content, key, configEditProviderProfileCopy(position))
		effectiveWidget.Content = append(effectiveWidget.Content, key, position)
	}
	return rawWidget, effectiveWidget, nil
}

func planConfigEditProviderProfile(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	if selector.privilege != configEditorProfilePrivilege || !c.Server.ConfigInspector.Editor.Enabled {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if selector.structure == configEditProviderProfileRemove {
		if value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return planConfigEditExistingProviderProfile(d, c, tree, selector, "")
	}
	id, ok := value.(string)
	profile, known := c.Server.ConfigInspector.Editor.ProviderProfiles[id]
	if !ok || !known || profile.Disabled || !configEditorNamedKey(id) || !slices.Contains(selector.profileOptions, id) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if selector.structure == configEditProviderProfileReplace {
		return planConfigEditExistingProviderProfile(d, c, tree, selector, id)
	}
	destination := selector
	destination.structure = configEditAppendWidget
	path, list := configEditWidgetAppendLocation(c, destination)
	if len(path) == 0 || profile.Micro != configEditMicroDestination(c, destination) ||
		!slices.Contains(configEditWidgetTypes(c, destination), profile.Type) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	var position *yaml.Node
	if destination.scope == configEditorFooterScope {
		number := configEditFooterPosition(c, list)
		if _, err := strconv.Atoi(number); err != nil {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		position = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: number}
	}
	rawWidget, effectiveWidget, err := readConfigEditProviderProfile(d, c, tree, id, profile, position, true)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	body, err := yaml.Marshal(rawWidget)
	if err != nil {
		return configEditSequencePlan{}, errConfigEditSource
	}
	lines := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	plan, err := d.planConfigEditListAppend(tree, path, len(list), lines,
		func(node *yaml.Node) (configEditToken, bool) { return d.widgetEntry(node, true, false) }, true)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	if index := slices.Index(plan.items, plan.insertedNode); index >= 0 {
		plan.items[index] = effectiveWidget
		return plan, nil
	}
	return configEditSequencePlan{}, errConfigEditValidation
}

func configEditExistingProviderSettings(widget *yaml.Node) *yaml.Node {
	if !directConfigEditorMapping(widget) {
		return nil
	}
	settings := *widget
	settings.Content = nil
	for index := 0; index < len(widget.Content); index += 2 {
		key := widget.Content[index]
		if key.Value != "type" && key.Value != "position" {
			settings.Content = append(settings.Content, key, widget.Content[index+1])
		}
	}
	return &settings
}

func planConfigEditExistingProviderProfile(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, replacement string) (configEditSequencePlan, error) {
	location, item, _ := selector.widgetLocation(c)
	location = configEditWidgetSourcePath(item, tree, location)
	if len(location) == 0 || item == nil {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	index := location[len(location)-1].index
	path := location[:len(location)-1]
	source, effective := configEditWidgetSequence(d.root, path), configEditWidgetSequence(tree, path)
	if source == nil || effective == nil || len(source.Content) != len(effective.Content) || index >= len(source.Content) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if replacement == "" && len(selector.widgets) > 1 && len(source.Content) == 1 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	raw, expanded := source.Content[index], effective.Content[index]
	_, kind := configEditMappingValue(raw, "type")
	_, effectiveKind := configEditMappingValue(expanded, "type")
	if !configEditorProviderProfileType(item.GetType()) || !configEditScalarNode(kind, item.GetType()) ||
		!configEditScalarNode(effectiveKind, item.GetType()) || !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	marked := configEditScalarNode(editorProviderField(raw, editorProviderPolicyKey), editorProviderIsolatedPolicy) &&
		configEditScalarNode(editorProviderField(expanded, editorProviderPolicyKey), editorProviderIsolatedPolicy)
	allowLegacy := c.Server.ConfigInspector.Editor.AllowLegacyProviderRemoval
	if (replacement != "" || !marked && !allowLegacy) &&
		!configEditProviderProfileRawSafe(configEditExistingProviderSettings(raw), configEditExistingProviderSettings(expanded)) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	micro, isMicro := item.(microWidget)
	_, position := configEditMappingValue(raw, "position")
	_, effectivePosition := configEditMappingValue(expanded, "position")
	if position != nil || effectivePosition != nil {
		if !isMicro || position == nil || effectivePosition == nil ||
			position.ShortTag() != "!!int" || !sameInspectorYAMLNode(position, effectivePosition) ||
			position.Value != strconv.Itoa(micro.GetPosition()) {
			return configEditSequencePlan{}, errConfigEditSource
		}
	}
	profiles := c.Server.ConfigInspector.Editor.ProviderProfiles
	if replacement == "" {
		matched := marked || allowLegacy
		for _, id := range selector.profileOptions {
			if matched {
				break
			}
			profile, known := profiles[id]
			if !known || profile.Type != item.GetType() || profile.Micro != isMicro {
				continue
			}
			rawProfile, expandedProfile, err := readConfigEditProviderProfile(d, c, tree, id, profile, position, false)
			if err == nil && sameInspectorYAMLNode(raw, configEditLegacyProfileNode(rawProfile)) &&
				sameInspectorYAMLNode(expanded, configEditLegacyProfileNode(expandedProfile)) {
				matched = true
				break
			}
		}
		if !matched {
			return configEditSequencePlan{}, errConfigEditSource
		}
		return d.planSequenceRemoval(path, source, effective, index, func(node *yaml.Node) (configEditToken, bool) {
			return d.blockSequenceEntryWithOwnership(node, true, configEditAllRemovalKeys, true, true)
		}, func(node *yaml.Node) bool {
			return d.removalLiteral(node, true, configEditAllRemovalKeys, true, 0)
		}, len(selector.widgets) == 1, true)
	}
	token, ok := d.blockSequenceEntryWithOwnership(raw, true, func(string) bool { return true }, true, true)
	if !ok {
		return configEditSequencePlan{}, errConfigEditSource
	}
	first, err := d.token(raw.Content[0])
	if err != nil {
		return configEditSequencePlan{}, err
	}
	file := d.parsed.inspector.editFiles[token.occurrence].contents
	prefix := file[token.start:first.start]
	ending := "\n"
	if bytes.HasSuffix(file[token.start:token.end], []byte("\r\n")) {
		ending = "\r\n"
	}
	plan := configEditSequencePlan{token: token, sequence: effective, items: slices.Clone(effective.Content)}
	profile := profiles[replacement]
	if profile.Type != item.GetType() || profile.Micro != isMicro {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	rawProfile, effectiveProfile, err := readConfigEditProviderProfile(d, c, tree, replacement, profile, position, true)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	body, err := yaml.Marshal(rawProfile)
	if err != nil {
		return configEditSequencePlan{}, errConfigEditSource
	}
	lines := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	continuation := strings.Repeat(" ", len(prefix))
	plan.post = append(bytes.Clone(prefix), lines[0]+ending...)
	for _, line := range lines[1:] {
		plan.post = append(plan.post, continuation+line+ending...)
	}
	plan.items[index] = effectiveProfile
	plan.changedLines = bytes.Count(plan.post, []byte{'\n'}) != bytes.Count(file[token.start:token.end], []byte{'\n'})
	return plan, nil
}

func configEditLegacyProfileNode(node *yaml.Node) *yaml.Node {
	copy := *node
	copy.Content = nil
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value != editorProviderPolicyKey {
			copy.Content = append(copy.Content, node.Content[i:i+2]...)
		}
	}
	return &copy
}
