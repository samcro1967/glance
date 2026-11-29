package glance

import (
	"maps"
	"regexp"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"
)

var configEditPageRoutePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// A route migration preserves each dashboard's existing page membership.
// Explicit page grants require a separately authorized access-policy edit.
func planConfigEditPageRoute(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	index := selector.page
	if index < 0 || index >= len(c.Pages) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	oldSlug := c.Pages[index].Slug
	if oldSlug == "" || !configEditorSafeText(oldSlug) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	migrateAccess := configEditPageRouteReferencedByAuth(c, oldSlug)
	if migrateAccess && (selector.privilege != configEditorAccessRoutePrivilege || !c.Server.ConfigInspector.Editor.AccessRuleMigration ||
		value != nil && !selector.allowShared) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	for i := range c.Pages {
		if i != index && c.Pages[i].Slug == oldSlug {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	}
	for _, name := range c.Dashboards.keys {
		if name != "Default" && titleToSlug(name) == oldSlug {
			// Renaming the page would activate a previously shadowed dashboard.
			return configEditSequencePlan{}, errConfigEditOperations
		}
	}
	slug, valid := configEditPageRouteValue(c, value)
	if !valid {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	path := []configEditStep{{key: "pages"}, {index: index}}
	raw, expanded := configEditOwner(d.root, path), configEditOwner(tree, path)
	_, original := configEditMappingValue(raw, "slug")
	_, effective := configEditMappingValue(expanded, "slug")
	_, name := configEditMappingValue(raw, "name")
	activeKey, active := configEditMappingValue(expanded, "name")
	// Empty string slugs and omitted slugs both fall back to the page name.
	// Prove that inferred identity independently before adding or replacing one.
	if !configEditScalarNode(original, oldSlug) {
		if original != nil && !configEditScalarNode(original, "") ||
			!configEditScalarNode(name, c.Pages[index].Title) || active == nil || !sameInspectorYAMLNode(name, active) ||
			titleToSlug(name.Value) != oldSlug {
			return configEditSequencePlan{}, errConfigEditSource
		}
	}
	var plan configEditSequencePlan
	if original != nil || effective != nil {
		if original == nil || effective == nil || !sameInspectorYAMLNode(original, effective) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		token, err := d.explicitScalar(raw, "slug")
		if err != nil {
			return configEditSequencePlan{}, err
		}
		plan = configEditRouteReplacement(token, expanded, effective, slug)
	} else {
		at, indent, ending, ok := d.mappingInsertAfter(raw, expanded, "name")
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "slug"}
		node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: slug}
		plan = configEditSequencePlan{token: at, post: []byte(indent + "slug: " + strconv.Quote(slug) + ending),
			sequence: expanded, items: slices.Insert(slices.Clone(expanded.Content), slices.Index(expanded.Content, activeKey)+2, key, node)}
	}
	addReferences := func(path []configEditStep, members []string) error {
		if member := slices.Index(members, oldSlug); member >= 0 {
			// Canonical validation rejects duplicates. Keep the splice
			// fail-closed if a future caller uses a partially validated config.
			if slices.Contains(members[member+1:], oldSlug) {
				return errConfigEditSource
			}
			reference, err := configEditRouteReference(d, tree, path, len(members), member, oldSlug, slug)
			if err != nil {
				return err
			}
			plan.extra = append(plan.extra, reference)
		}
		return nil
	}
	for name, members := range c.Dashboards.Items() {
		if err := addReferences([]configEditStep{{key: "dashboards"}, {key: name}}, members); err != nil {
			return configEditSequencePlan{}, err
		}
	}
	if migrateAccess {
		for _, name := range slices.Sorted(maps.Keys(c.Auth.Access.Dashboards)) {
			path := []configEditStep{{key: "auth"}, {key: "access"}, {key: "dashboards"}, {key: name}, {key: "pages"}}
			if err := addReferences(path, c.Auth.Access.Dashboards[name].Pages); err != nil {
				return configEditSequencePlan{}, err
			}
		}
		for _, name := range slices.Sorted(maps.Keys(c.Auth.Guest.Dashboards)) {
			path := []configEditStep{{key: "auth"}, {key: "guest"}, {key: "dashboards"}, {key: name}}
			if err := addReferences(path, c.Auth.Guest.Dashboards[name]); err != nil {
				return configEditSequencePlan{}, err
			}
		}
	}
	return plan, nil
}

func configEditPageRouteReferencedByAuth(c *config, slug string) bool {
	for _, access := range c.Auth.Access.Dashboards {
		if slices.Contains(access.Pages, slug) {
			return true
		}
	}
	for _, pages := range c.Auth.Guest.Dashboards {
		if slices.Contains(pages, slug) {
			return true
		}
	}
	return false
}

func configEditPageRouteValue(c *config, value any) (string, bool) {
	if form, ok := value.([]any); ok {
		if len(form) != 3 || form[0] != "item" || form[1] != "slug" {
			return "", false
		}
		value = form[2]
	}
	used := make(map[string]bool, len(c.Pages)+len(c.Dashboards.keys))
	for i := range c.Pages {
		used[c.Pages[i].Slug] = true
	}
	for _, name := range c.Dashboards.keys {
		if name != "Default" {
			used[titleToSlug(name)] = true
		}
	}
	for _, slug := range reservedPageSlugs {
		used[slug] = true
	}
	for _, slug := range reservedDashboardSlugs {
		used[slug] = true
	}
	used["auth"], used["debug"] = true, true
	if value == nil {
		// Enumeration needs a harmless unique placeholder to prove the splice.
		for i := 1; ; i++ {
			slug := "editor-preview-route-" + strconv.Itoa(i)
			if !used[slug] {
				return slug, true
			}
		}
	}
	slug, ok := value.(string)
	return slug, ok && len(slug) <= 80 && configEditPageRoutePattern.MatchString(slug) &&
		!used[slug] && !configEditPageRouteReferencedByAuth(c, slug)
}

func configEditRouteReference(d *configEditDocument, tree *yaml.Node, path []configEditStep, count, index int, oldSlug, slug string) (configEditSequencePlan, error) {
	raw, expanded := configEditOwner(d.root, path), configEditOwner(tree, path)
	if raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || expanded.Kind != yaml.SequenceNode ||
		raw.Anchor != "" || expanded.Anchor != "" || raw.Style & ^yaml.FlowStyle != 0 || raw.Style != expanded.Style ||
		len(raw.Content) != count || len(expanded.Content) != count {
		return configEditSequencePlan{}, errConfigEditSource
	}
	member, active := raw.Content[index], expanded.Content[index]
	if !configEditScalarNode(member, oldSlug) || !sameInspectorYAMLNode(member, active) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	token, err := d.token(member)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	return configEditRouteReplacement(token, expanded, active, slug), nil
}

func configEditRouteReplacement(token configEditToken, owner, existing *yaml.Node, slug string) configEditSequencePlan {
	items := slices.Clone(owner.Content)
	replacement := *existing
	replacement.Style, replacement.Value = yaml.DoubleQuotedStyle, slug
	items[slices.Index(items, existing)] = &replacement
	return configEditSequencePlan{token: token, post: []byte(strconv.Quote(slug)), sequence: owner, items: items}
}
