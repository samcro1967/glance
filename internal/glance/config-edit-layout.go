package glance

import (
	"bytes"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	configEditMaxImplicitPages   = 256
	configEditAddColumn          = "add-column"
	configEditColumnSizesAction  = "change-column-sizes"
	configEditInsertColumnBefore = "insert-column-before"
	configEditInsertColumnAfter  = "insert-column-after"
	configEditRemoveColumn       = "remove-column"
	configEditColumnLeft         = "move-column-left"
	configEditColumnRight        = "move-column-right"
	configEditCreatePage         = "create-page"
	configEditCopyPage           = "duplicate-page"
	configEditRemovePage         = "remove-page"
	configEditAttachPage         = "add-existing-page"
	configEditDetachPage         = "remove-from-dashboard"
	configEditDefinition         = "page-definition"
	configEditDashboardScope     = "dashboard-layout"
	configEditCreateDashboard    = "create-dashboard"
	configEditRemoveDashboard    = "remove-dashboard"
	configEditRenameDashboard    = "rename-dashboard"
	configEditDashboardUp        = "move-dashboard-up"
	configEditDashboardDown      = "move-dashboard-down"
	configEditRenamePage         = "rename-page"
	configEditChangePageRoute    = "change-page-route"
)

func configEditLayoutAction(action string) bool {
	switch action {
	case configEditColumnSizesAction, configEditAddColumn, configEditInsertColumnBefore, configEditInsertColumnAfter, configEditRemoveColumn, configEditColumnLeft, configEditColumnRight,
		configEditCreatePage, configEditRemovePage, configEditAttachPage, configEditDetachPage,
		configEditCreateDashboard, configEditRemoveDashboard, configEditRenameDashboard,
		configEditDashboardUp, configEditDashboardDown, configEditRenamePage, configEditChangePageRoute:
		return true
	}
	return false
}

func configEditLayoutEntryKey(key string) bool {
	// Allow only the structural keys needed to traverse an entire page or
	// column. Existing security-sensitive configuration cannot be copied.
	switch key {
	case "type", "slug", "columns", "widgets", "head-widgets", "bottom-widgets":
		return true
	}
	return !configEditorProtectedKey(key)
}

func configEditLayoutText(value any) (string, bool) {
	if form, ok := value.([]any); ok {
		if len(form) != 3 || form[0] != "item" || form[1] != "name" {
			return "", false
		}
		value = form[2]
	}
	title, ok := value.(string)
	return title, ok && strings.TrimSpace(title) == title && titleToSlug(title) != "" && configEditorSafeText(title)
}

func planConfigEditLayout(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	switch selector.structure {
	case configEditColumnSizesAction:
		if selector.page < 0 || selector.page >= len(c.Pages) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return planConfigEditColumnSizes(d, &c.Pages[selector.page], tree, selector.page, value)
	case configEditAddColumn, configEditInsertColumnBefore, configEditInsertColumnAfter, configEditRemoveColumn, configEditColumnLeft, configEditColumnRight:
		return planConfigEditColumns(d, c, tree, selector, value)
	case configEditAttachPage, configEditDetachPage:
		return planConfigEditMembership(d, c, tree, selector.dashboard, selector.structure, selector.page, value)
	case configEditChangePageRoute:
		return planConfigEditPageRoute(d, c, tree, selector, value)
	case configEditCreateDashboard:
		return planConfigEditDashboardCreation(d, c, tree, selector, value)
	case configEditRemoveDashboard, configEditRenameDashboard,
		configEditDashboardUp, configEditDashboardDown:
		return planConfigEditDashboard(d, c, tree, selector, value)
	}
	if selector.structure == configEditRenamePage {
		return planConfigEditPageRename(d, c, tree, selector.page, value)
	}
	return planConfigEditPageDefinition(d, c, tree, selector, value)
}

// Dashboard removal and rename must not leave dangling authorization rules.
// The editor has no grant to remove or migrate dashboard access rules.
func configEditDashboardAccessReferenced(c *config, name string) bool {
	_, restricted := c.Auth.Access.Dashboards[name]
	_, guest := c.Auth.Guest.Dashboards[name]
	return restricted || guest
}

type configEditDashboardInitialPage struct {
	title, slug string
}

// Use only literal page identities that can be resolved from the accepted
// configuration. No page definition is written when it is shared.
func configEditDashboardPageChoices(d *configEditDocument, c *config, tree *yaml.Node) []string {
	path := []configEditStep{{key: "pages"}}
	raw, expanded := configEditOwner(d.root, path), configEditOwner(tree, path)
	if raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || expanded.Kind != yaml.SequenceNode ||
		raw.Anchor != "" || len(raw.Content) != len(c.Pages) || len(expanded.Content) != len(c.Pages) {
		return nil
	}
	var choices []string
	for i := range c.Pages {
		owner, active := raw.Content[i], expanded.Content[i]
		if !directConfigEditorMapping(owner) || !directConfigEditorMapping(active) {
			continue
		}
		key := "slug"
		_, node := configEditMappingValue(owner, key)
		_, effective := configEditMappingValue(active, key)
		if node == nil && effective == nil {
			key = "name"
			_, node = configEditMappingValue(owner, key)
			_, effective = configEditMappingValue(active, key)
		}
		slug := c.Pages[i].Slug
		if node == nil || effective == nil || !configEditorSafeText(slug) ||
			!configEditScalarNode(node, node.Value) || !sameInspectorYAMLNode(node, effective) {
			continue
		}
		if _, err := d.explicitScalar(owner, key); err != nil ||
			key == "slug" && node.Value != slug || key == "name" && titleToSlug(node.Value) != slug {
			continue
		}
		choices = append(choices, strconv.Itoa(i))
	}
	return choices
}

func planConfigEditDashboardCreation(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	form, ok := value.([]any)
	if !ok || len(form) < 5 || form[0] != "item" || form[1] != "name" || form[3] != "initial-page" {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	title, ok := configEditLayoutText(form[2])
	if !ok || !configEditDashboardNameAvailable(c, title, selector) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	switch form[4] {
	case "existing":
		if len(form) != 7 || form[5] != "page" {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		choice, ok := form[6].(string)
		if !ok || !slices.Contains(configEditDashboardPageChoices(d, c, tree), choice) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		index, _ := strconv.Atoi(choice)
		return planConfigEditDashboard(d, c, tree, selector, configEditDashboardInitialPage{title, c.Pages[index].Slug})
	case "new":
		if len(form) != 9 || form[5] != "page-name" || form[7] != "columns" {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		pageTitle, validTitle := configEditLayoutText(form[6])
		layout, validLayout := form[8].(string)
		slug := titleToSlug(pageTitle)
		sizes := strings.Split(layout, ",")
		if !validTitle || !validLayout || slug == titleToSlug(title) ||
			!configEditPageNameAvailable(c, slug) || !configEditValidColumnSizes("default", sizes) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return planConfigEditDashboardWithNewPage(d, c, tree, selector, title, pageTitle, sizes)
	}
	return configEditSequencePlan{}, errConfigEditOperations
}

func planConfigEditDashboardWithNewPage(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector,
	dashboardTitle, pageTitle string, sizes []string) (configEditSequencePlan, error) {
	membership, err := planConfigEditDashboard(d, c, tree, selector,
		configEditDashboardInitialPage{dashboardTitle, titleToSlug(pageTitle)})
	if err != nil {
		return configEditSequencePlan{}, err
	}
	path := []configEditStep{{key: "pages"}}
	raw, expanded := configEditWidgetSequence(d.root, path), configEditWidgetSequence(tree, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(c.Pages) || len(expanded.Content) != len(c.Pages) ||
		selector.page < 0 || selector.page >= len(c.Pages) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	return d.planPageCreation(raw, expanded, selector.page, pageTitle, sizes, membership)
}

func planConfigEditDashboard(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	path := []configEditStep{{key: "dashboards"}}
	raw, expanded := configEditOwner(d.root, path), configEditOwner(tree, path)
	if len(c.Dashboards.keys) == 0 && raw == nil && expanded == nil {
		return planConfigEditImplicitDashboard(d, c, tree, selector, value)
	}
	if !directConfigEditorMapping(raw) || !directConfigEditorMapping(expanded) || raw.Style != expanded.Style ||
		(raw.Style != 0 && !(selector.structure == configEditRemoveDashboard && raw.Style == yaml.FlowStyle)) ||
		len(raw.Content) == 0 || len(raw.Content) != len(expanded.Content) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	// A new dashboard would require a corresponding grant in this policy.
	if selector.structure == configEditCreateDashboard &&
		len(c.Auth.Access.Dashboards) != 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if selector.structure == configEditRemoveDashboard || selector.structure == configEditRenameDashboard {
		if selector.dashboard == "Default" || configEditDashboardAccessReferenced(c, selector.dashboard) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
	}
	i := slices.IndexFunc(expanded.Content, func(node *yaml.Node) bool {
		return node.Kind == yaml.ScalarNode && node.Value == selector.dashboard
	})
	if i < 0 || i%2 != 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	key := raw.Content[i]
	if !sameInspectorYAMLNode(key, expanded.Content[i]) || !sameInspectorYAMLNode(raw.Content[i+1], expanded.Content[i+1]) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if selector.structure == configEditRemoveDashboard {
		if value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return d.planDashboardRemoval(raw, expanded, i)
	}
	if selector.structure == configEditRenameDashboard {
		title, ok := configEditLayoutText(value)
		if value != nil && (!ok || !configEditDashboardNameAvailable(c, title, selector)) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		keySpan, err := d.token(key)
		if err != nil {
			return configEditSequencePlan{}, err
		}
		items := slices.Clone(expanded.Content)
		replacement := *items[i]
		replacement.Value, replacement.Style = title, yaml.DoubleQuotedStyle
		items[i] = &replacement
		return configEditSequencePlan{token: keySpan, post: []byte(strconv.Quote(title)), sequence: expanded, items: items}, nil
	}
	moving := selector.structure == configEditDashboardUp || selector.structure == configEditDashboardDown
	span, keySpan, err := dashboardEntryBounds(d, key, raw.Content[i+1], moving)
	if err != nil && selector.structure == configEditCreateDashboard {
		// Creation can use another proven sibling as its insertion anchor.
		for j := 0; j < len(raw.Content); j += 2 {
			if j == i || !sameInspectorYAMLNode(raw.Content[j], expanded.Content[j]) ||
				!sameInspectorYAMLNode(raw.Content[j+1], expanded.Content[j+1]) {
				continue
			}
			span, keySpan, err = dashboardEntryBounds(d, raw.Content[j], raw.Content[j+1], false)
			if err == nil {
				i = j
				break
			}
		}
	}
	if err != nil {
		return configEditSequencePlan{}, err
	}
	source := d.parsed.inspector.editFiles[span.occurrence].contents
	plan := configEditSequencePlan{token: span, sequence: expanded, items: slices.Clone(expanded.Content)}
	switch selector.structure {
	case configEditDashboardUp, configEditDashboardDown:
		neighbor := i + 2
		if selector.structure == configEditDashboardUp {
			neighbor = i - 2
		}
		if neighbor < 0 || neighbor >= len(raw.Content) || value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		other, _, err := dashboardEntryBounds(d, raw.Content[neighbor], raw.Content[neighbor+1], true)
		if err != nil || other.occurrence != span.occurrence ||
			!sameInspectorYAMLNode(raw.Content[neighbor], expanded.Content[neighbor]) ||
			!sameInspectorYAMLNode(raw.Content[neighbor+1], expanded.Content[neighbor+1]) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		if other.start < span.start {
			span, other = other, span
		}
		if span.end > other.start || len(bytes.TrimSpace(source[span.end:other.start])) != 0 {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.token.start, plan.token.end = span.start, other.end
		plan.post = bytes.Clone(source[other.start:other.end])
		plan.post = append(plan.post, source[span.end:other.start]...)
		plan.post = append(plan.post, source[span.start:span.end]...)
		plan.items[i], plan.items[neighbor] = plan.items[neighbor], plan.items[i]
		plan.items[i+1], plan.items[neighbor+1] = plan.items[neighbor+1], plan.items[i+1]
		return plan, nil
	}
	initial, ok := value.(configEditDashboardInitialPage)
	if selector.structure != configEditCreateDashboard || !ok {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	newKey := *expanded.Content[i]
	newKey.Value, newKey.Style = initial.title, yaml.DoubleQuotedStyle
	indent := strings.Repeat(" ", keySpan.start-span.start)
	ending := "\n"
	if source[span.end-2] == '\r' {
		ending = "\r\n"
	}
	plan.token.start = span.end
	plan.post = []byte(indent + strconv.Quote(initial.title) + ":" + ending + indent + "  - " + strconv.Quote(initial.slug) + ending)
	member := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: initial.slug, Style: yaml.DoubleQuotedStyle}
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{member}}
	plan.items = slices.Insert(plan.items, i+2, &newKey, list)
	return plan, nil
}

// Materialize the implicit Default without changing any existing page route
// or membership. Only literal source-proven page identities may be copied.
func planConfigEditImplicitDashboard(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	initial, ok := value.(configEditDashboardInitialPage)
	if !ok || len(c.Pages) > configEditMaxImplicitPages || selector.structure != configEditCreateDashboard ||
		selector.dashboard != "Default" || len(c.Auth.Access.Dashboards) != 0 || len(c.Auth.Guest.Dashboards) != 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	path := []configEditStep{{key: "pages"}}
	if configEditWidgetSequence(d.root, path) == nil || configEditWidgetSequence(tree, path) == nil ||
		len(configEditDashboardPageChoices(d, c, tree)) != len(c.Pages) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	token, indent, ending, ok := d.mappingInsertBefore(d.root, tree)
	if !ok || token.occurrence != 1 || indent != "" {
		return configEditSequencePlan{}, errConfigEditSource
	}
	var text strings.Builder
	text.WriteString("dashboards:" + ending + "  Default:" + ending)
	for i := range c.Pages {
		text.WriteString("    - " + strconv.Quote(c.Pages[i].Slug) + ending)
	}
	text.WriteString("  " + strconv.Quote(initial.title) + ":" + ending + "    - " + strconv.Quote(initial.slug) + ending)
	var fragment yaml.Node
	if yaml.Unmarshal([]byte(text.String()), &fragment) != nil || len(fragment.Content) != 1 || len(fragment.Content[0].Content) != 2 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	return configEditSequencePlan{token: token, post: []byte(text.String()), sequence: tree, items: append(slices.Clone(fragment.Content[0].Content), tree.Content...)}, nil
}

func dashboardEntryBounds(d *configEditDocument, key, members *yaml.Node, moving bool) (configEditToken, configEditToken, error) {
	if key.HeadComment != "" || key.FootComment != "" || members.Kind != yaml.SequenceNode || members.Style & ^yaml.FlowStyle != 0 ||
		members.Anchor != "" || len(members.Content) == 0 {
		return configEditToken{}, configEditToken{}, errConfigEditSource
	}
	start, err := d.token(key)
	if err != nil {
		return configEditToken{}, configEditToken{}, err
	}
	// The key and complete membership block must belong to this physical mapping.
	source := d.parsed.inspector.editFiles[start.occurrence].contents
	keyLine := d.parsed.editLines[key.Line-1].offset
	newline := bytes.IndexByte(source[start.end:], '\n')
	if newline < 0 || len(bytes.TrimSpace(source[keyLine:start.start])) != 0 {
		return configEditToken{}, configEditToken{}, errConfigEditSource
	}
	cursor := start.end + newline + 1
	if members.Style == yaml.FlowStyle {
		for _, member := range members.Content {
			if !inspectorScalarCandidate(member) || !configEditorSafeText(member.Value) {
				return configEditToken{}, configEditToken{}, errConfigEditSource
			}
		}
		var line yaml.Node
		if yaml.Unmarshal(source[keyLine:cursor], &line) != nil || len(line.Content) != 1 ||
			line.Content[0].Kind != yaml.MappingNode || len(line.Content[0].Content) != 2 ||
			!sameInspectorYAMLNode(line.Content[0].Content[0], key) ||
			!sameInspectorYAMLNode(line.Content[0].Content[1], members) {
			return configEditToken{}, configEditToken{}, errConfigEditSource
		}
		return configEditToken{start.occurrence, keyLine, cursor}, start, nil
	}
	for _, member := range members.Content {
		entry, ok := d.collectionEntry(member, reflect.TypeFor[string](), false)
		if moving {
			// A whole-dashboard move carries the entire membership block, including
			// internal comments. Prove each literal line independently of its
			// attached comments; never extend this allowance to creation or removal.
			entry, ok = d.scalarCollectionEntry(member, reflect.TypeFor[string]())
		}
		if !ok || entry.occurrence != start.occurrence || entry.start < cursor {
			return configEditToken{}, configEditToken{}, errConfigEditSource
		}
		gap := source[cursor:entry.start]
		if len(bytes.TrimSpace(gap)) != 0 {
			if !moving || !configEditCommentOnlyGap(gap) {
				return configEditToken{}, configEditToken{}, errConfigEditSource
			}
			// A comment at dashboard indentation (or above) is not unambiguously
			// part of this membership. Keep rejecting such boundaries.
			for _, line := range bytes.Split(gap, []byte{'\n'}) {
				if len(bytes.TrimSpace(line)) != 0 && len(line)-len(bytes.TrimLeft(line, " ")) <= start.start-keyLine {
					return configEditToken{}, configEditToken{}, errConfigEditSource
				}
			}
		}
		cursor = entry.end
	}
	if moving {
		// Trailing attached comments outside the verified byte range have no
		// proven owner. Reparse the complete physical mapping before allowing
		// a swap; expanded membership alone cannot prove physical ownership.
		if members.FootComment != "" || members.Content[len(members.Content)-1].FootComment != "" {
			return configEditToken{}, configEditToken{}, errConfigEditSource
		}
		var fragment yaml.Node
		if yaml.Unmarshal(source[keyLine:cursor], &fragment) != nil || len(fragment.Content) != 1 ||
			fragment.Content[0].Kind != yaml.MappingNode || len(fragment.Content[0].Content) != 2 ||
			!sameInspectorYAMLNode(fragment.Content[0].Content[0], key) ||
			!sameInspectorYAMLNode(fragment.Content[0].Content[1], members) {
			return configEditToken{}, configEditToken{}, errConfigEditSource
		}
	}
	return configEditToken{start.occurrence, keyLine, cursor}, start, nil
}

func configEditDashboardNameAvailable(c *config, title string, selector configEditSelector) bool {
	slug := titleToSlug(title)
	if strings.EqualFold(title, "Default") || slices.Contains(reservedDashboardSlugs, slug) {
		return false
	}
	for name := range c.Dashboards.Items() {
		if titleToSlug(name) == slug && (selector.structure != configEditRenameDashboard || name != selector.dashboard) {
			return false
		}
	}
	for index := range c.Pages {
		if c.Pages[index].Slug == slug {
			return false
		}
	}
	return true
}

func planConfigEditPageRename(d *configEditDocument, c *config, tree *yaml.Node, index int, value any) (configEditSequencePlan, error) {
	if index < 0 || index >= len(c.Pages) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	title, ok := configEditLayoutText(value)
	if value == nil {
		title = "Renamed page"
	} else if !ok {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	path := []configEditStep{{key: "pages"}, {index: index}}
	owner, expanded := configEditOwner(d.root, path), configEditOwner(tree, path)
	_, name := configEditMappingValue(owner, "name")
	_, active := configEditMappingValue(expanded, "name")
	if !configEditScalarNode(name, c.Pages[index].Title) || !configEditScalarNode(active, c.Pages[index].Title) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	token, err := d.explicitScalar(owner, "name")
	if err != nil {
		return configEditSequencePlan{}, err
	}
	plan := configEditSequencePlan{token: token, post: []byte(strconv.Quote(title)),
		sequence: expanded, items: slices.Clone(expanded.Content)}
	replacement := *active
	replacement.Style, replacement.Value = yaml.DoubleQuotedStyle, title
	plan.items[slices.Index(plan.items, active)] = &replacement
	_, explicit := configEditMappingValue(owner, "slug")
	_, activeSlug := configEditMappingValue(expanded, "slug")
	slug := c.Pages[index].Slug
	if explicit != nil || activeSlug != nil {
		if !configEditScalarNode(explicit, slug) || !configEditScalarNode(activeSlug, slug) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		return plan, nil
	}
	at, indent, ending, verified := d.mappingInsert(owner, expanded)
	if !verified || owner.Content[1] != name || at.occurrence != token.occurrence || at.start < token.end ||
		!configEditorSafeText(slug) || slug == "" {
		return configEditSequencePlan{}, errConfigEditSource
	}
	// Preserve existing membership, routes and authorization by pinning the
	// previously inferred slug while changing the visible title.
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	plan.post = append(plan.post, source[token.end:at.start]...)
	plan.post = append(plan.post, indent+"slug: "+strconv.Quote(slug)+ending...)
	plan.token.end = at.start
	key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "slug"}
	scalar := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: slug}
	plan.items = slices.Insert(plan.items, 2, key, scalar)
	return plan, nil
}

func configEditColumnSizes(p *page, removed int) []string {
	var sizes []string
	for i, column := range p.Columns {
		if i != removed {
			sizes = append(sizes, column.Size)
		}
	}
	return sizes
}

func configEditValidColumnSizes(width string, sizes []string) bool {
	if len(sizes) == 0 || len(sizes) > 3 || width == "slim" && len(sizes) > 2 {
		return false
	}
	full, medium := 0, 0
	for _, size := range sizes {
		switch size {
		case "full":
			full++
		case "medium":
			medium++
		case "small":
		default:
			return false
		}
	}
	return validColumnMix(len(sizes), full, medium)
}

// Enumerate ordered layouts at the existing column count. Staging the whole
// combination also supports transitions where each individual edit is invalid.
func configEditColumnSizeOptions(p *page) []string {
	current := strings.Join(configEditColumnSizes(p, -1), ",")
	return slices.DeleteFunc(configEditColumnLayouts(p.Width, len(p.Columns)), func(option string) bool {
		return option == current
	})
}

func configEditColumnLayouts(width string, count int) []string {
	if count < 1 || count > 3 {
		return nil
	}
	sizes := make([]string, count)
	var options []string
	var visit func(int)
	visit = func(index int) {
		if index == count {
			if configEditValidColumnSizes(width, sizes) {
				options = append(options, strings.Join(sizes, ","))
			}
			return
		}
		for _, size := range []string{"small", "medium", "full"} {
			sizes[index] = size
			visit(index + 1)
		}
	}
	visit(0)
	return options
}

func planConfigEditColumnSizes(d *configEditDocument, p *page, tree *yaml.Node, pageIndex int, value any) (configEditSequencePlan, error) {
	choices := configEditColumnSizeOptions(p)
	if len(choices) == 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	var requested []string
	if value != nil {
		option, ok := value.(string)
		if !ok || !slices.Contains(choices, option) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		requested = strings.Split(option, ",")
	}
	path := []configEditStep{{key: "pages"}, {index: pageIndex}, {key: "columns"}}
	raw, expanded := configEditWidgetSequence(d.root, path), configEditWidgetSequence(tree, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(p.Columns) || len(expanded.Content) != len(p.Columns) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	parts := make([]configEditSequencePlan, 0, len(p.Columns))
	codec := configEditorScalar{kind: "text", options: []string{"small", "medium", "full"}}
	for i, column := range p.Columns {
		if requested != nil && column.Size == requested[i] {
			continue
		}
		owner, other := raw.Content[i], expanded.Content[i]
		if !directConfigEditorMapping(owner) || !directConfigEditorMapping(other) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		_, node := configEditMappingValue(owner, "size")
		_, effective := configEditMappingValue(other, "size")
		if !configEditScalarNode(node, column.Size) || !configEditScalarNode(effective, column.Size) ||
			!sameInspectorYAMLNode(node, effective) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		token, err := d.explicitScalar(owner, "size")
		if err != nil {
			return configEditSequencePlan{}, err
		}
		part := configEditSequencePlan{token: token, sequence: effective}
		if requested != nil {
			encoded, ok := codec.encode(requested[i], node.Style)
			if !ok {
				return configEditSequencePlan{}, errConfigEditOperations
			}
			part.scalar, part.post = requested[i], []byte(encoded)
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	plan := parts[0]
	plan.extra = parts[1:]
	return plan, nil
}

func configEditColumnChoices(p *page) []string {
	sizes := configEditColumnSizes(p, -1)
	return slices.DeleteFunc([]string{"small", "medium", "full"}, func(size string) bool {
		return !configEditValidColumnSizes(p.Width, append(sizes, size))
	})
}

func planConfigEditColumns(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	p := &c.Pages[selector.page]
	path := []configEditStep{{key: "pages"}, {index: selector.page}, {key: "columns"}}
	raw, expanded := configEditWidgetSequence(d.root, path), configEditWidgetSequence(tree, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(p.Columns) || len(expanded.Content) != len(p.Columns) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	bounds := func(node *yaml.Node) (configEditToken, bool) {
		return d.blockMappingEntry(node, true, func(string) bool { return true })
	}
	if configEditColumnInsertion(selector.structure) {
		choices := configEditColumnChoices(p)
		size, ok := value.(string)
		if len(choices) == 0 || value != nil && (!ok || !slices.Contains(choices, size)) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		index := selector.column
		if selector.structure == configEditAddColumn {
			index = len(raw.Content) - 1
		}
		if index < 0 || index >= len(raw.Content) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		anchor, ok := bounds(raw.Content[index])
		if !ok || !sameInspectorYAMLNode(raw.Content[index], expanded.Content[index]) {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan, err := d.appendLayoutMapping(raw.Content[index], anchor, expanded, []string{"size: " + size})
		if err != nil {
			return configEditSequencePlan{}, err
		}
		at := index + 1
		if selector.structure == configEditInsertColumnBefore {
			plan.token.start, plan.token.end = anchor.start, anchor.start
			at = index
		}
		item := plan.items[len(plan.items)-1]
		plan.items = slices.Insert(plan.items[:len(plan.items)-1], at, item)
		return plan, nil
	}
	index := selector.column
	if index < 0 || index >= len(raw.Content) || value != nil && value != true {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if selector.structure == configEditRemoveColumn {
		if len(p.Columns[index].Widgets) != 0 || !configEditValidColumnSizes(p.Width, configEditColumnSizes(p, index)) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return d.planSequenceRemoval(path, raw, expanded, index, bounds, func(node *yaml.Node) bool {
			return d.removalLiteral(node, true, configEditAllRemovalKeys, false, 0)
		}, false, false)
	}
	neighbor := index + 1
	if selector.structure == configEditColumnLeft {
		neighbor = index - 1
	}
	if neighbor < 0 || neighbor >= len(raw.Content) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	return d.swapLayoutEntries(raw, expanded, index, neighbor, bounds)
}

func configEditColumnInsertion(action string) bool {
	return action == configEditAddColumn || action == configEditInsertColumnBefore || action == configEditInsertColumnAfter
}

func (d *configEditDocument) appendLayoutMapping(last *yaml.Node, anchor configEditToken, sequence *yaml.Node, lines []string) (configEditSequencePlan, error) {
	first, err := d.token(last.Content[0])
	if err != nil {
		return configEditSequencePlan{}, err
	}
	source := d.parsed.inspector.editFiles[anchor.occurrence].contents
	prefix := source[anchor.start:first.start]
	ending := "\n"
	if source[anchor.end-2] == '\r' {
		ending = "\r\n"
	}
	block := append(bytes.Clone(prefix), lines[0]+ending...)
	indent := strings.Repeat(" ", len(prefix))
	for _, line := range lines[1:] {
		block = append(block, indent+line+ending...)
	}
	return appendConfigEditSequenceEntry(anchor, sequence, block)
}

func appendConfigEditSequenceEntry(anchor configEditToken, sequence *yaml.Node, block []byte) (configEditSequencePlan, error) {
	var fragment yaml.Node
	if yaml.Unmarshal(block, &fragment) != nil || len(fragment.Content) != 1 ||
		fragment.Content[0].Kind != yaml.SequenceNode || len(fragment.Content[0].Content) != 1 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	anchor.start = anchor.end
	return configEditSequencePlan{token: anchor, post: block, sequence: sequence,
		items: append(slices.Clone(sequence.Content), fragment.Content[0].Content[0])}, nil
}

func planConfigEditMembership(d *configEditDocument, c *config, tree *yaml.Node, dashboard, action string,
	pageIndex int, value any) (configEditSequencePlan, error) {
	// Default supports new page definitions, not attachment of existing ones.
	// Apply the policy here as well as at capability enumeration so forged or
	// obsolete selectors cannot bypass the workspace restriction.
	if action == configEditAttachPage && dashboard == "Default" {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	members, found := c.Dashboards.Get(dashboard)
	if !found || len(members) == 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	path := []configEditStep{{key: "dashboards"}, {key: dashboard}}
	raw, expanded := configEditOwner(d.root, path), configEditOwner(tree, path)
	if raw == nil || expanded == nil || raw.Kind != yaml.SequenceNode || expanded.Kind != yaml.SequenceNode ||
		raw.Anchor != "" || expanded.Anchor != "" || raw.Style != expanded.Style ||
		(raw.Style != 0 && raw.Style != yaml.FlowStyle) || len(raw.Content) != len(members) || len(expanded.Content) != len(members) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	bounds := func(node *yaml.Node) (configEditToken, bool) {
		// Removing a membership line leaves standalone comments intact.
		return d.scalarCollectionEntry(node, reflect.TypeFor[string]())
	}
	if action == configEditDetachPage || action == configEditRemovePage {
		slug := c.Pages[pageIndex].Slug
		index := slices.Index(members, slug)
		if len(members) < 2 || index < 0 || value != nil && value != true ||
			slices.Contains(c.Auth.Access.Dashboards[dashboard].Pages, slug) ||
			slices.Contains(c.Auth.Guest.Dashboards[dashboard], slug) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		if raw.Style == yaml.FlowStyle {
			return d.planConfigEditScalarFlowList(tree, path, reflect.TypeFor[string](), len(members), index, "", value != nil)
		}
		return d.planSequenceRemoval(path, raw, expanded, index, bounds, func(node *yaml.Node) bool {
			return configEditLiteralScalarItem(node, reflect.TypeFor[string]())
		}, false, false)
	}
	// Adding membership without updating an explicit page allowlist would
	// leave the new page inaccessible under this dashboard.
	if len(c.Auth.Access.Dashboards[dashboard].Pages) != 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	slug, ok := value.(string)
	if action == configEditAttachPage {
		index, err := strconv.Atoi(slug)
		if value == nil {
			index = -1
			for i := range c.Pages {
				if !slices.Contains(members, c.Pages[i].Slug) {
					index = i
					break
				}
			}
		}
		if value != nil && err != nil || index < 0 || index >= len(c.Pages) {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		slug = c.Pages[index].Slug
	} else if !ok {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if slug == "" || slices.Contains(members, slug) || !configEditorSafeText(slug) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	if raw.Style == yaml.FlowStyle {
		// Page creation passes an actual slug; a membership availability
		// probe must still describe the exact insertion point and candidate.
		return d.planConfigEditScalarFlowList(tree, path, reflect.TypeFor[string](), len(members), -1, strconv.Quote(slug), true)
	}
	last := len(members) - 1
	// Appending after a scalar does not move or delete its leading comment.
	// Keep rejecting trailing comments whose association could change, and
	// retain the exact physical token and single-owner checks.
	member := raw.Content[last]
	anchor, ok := d.scalarCollectionEntry(member, reflect.TypeFor[string]())
	if !ok || member.FootComment != "" || !sameInspectorYAMLNode(member, expanded.Content[last]) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	token, err := d.token(raw.Content[last])
	if err != nil {
		return configEditSequencePlan{}, err
	}
	source := d.parsed.inspector.editFiles[anchor.occurrence].contents
	ending := "\n"
	if source[anchor.end-2] == '\r' {
		ending = "\r\n"
	}
	block := append(bytes.Clone(source[anchor.start:token.start]), strconv.Quote(slug)+ending...)
	return appendConfigEditSequenceEntry(anchor, expanded, block)
}

func planConfigEditPageDefinition(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	path := []configEditStep{{key: "pages"}}
	raw, expanded := configEditWidgetSequence(d.root, path), configEditWidgetSequence(tree, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(c.Pages) || len(expanded.Content) != len(c.Pages) ||
		selector.page < 0 || selector.page >= len(c.Pages) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	index := selector.page
	bounds := func(node *yaml.Node) (configEditToken, bool) {
		return d.blockMappingEntry(node, true, configEditLayoutEntryKey)
	}
	if selector.structure == configEditPageUp || selector.structure == configEditPageDown {
		neighbor := index + 1
		if selector.structure == configEditPageUp {
			neighbor = index - 1
		}
		if len(c.Dashboards.keys) != 0 || neighbor < 0 || neighbor >= len(raw.Content) || value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		return d.swapLayoutEntries(raw, expanded, index, neighbor, func(node *yaml.Node) (configEditToken, bool) {
			return d.blockMappingEntry(node, true, func(string) bool { return true })
		})
	}
	if selector.structure == configEditRemovePage {
		if len(raw.Content) <= 1 || value != nil && value != true {
			return configEditSequencePlan{}, errConfigEditOperations
		}
		plan, err := d.planSequenceRemoval(path, raw, expanded, index, bounds, func(node *yaml.Node) bool {
			return d.removalLiteral(node, true, configEditLayoutEntryKey, false, 0)
		}, false, false)
		if err != nil {
			return configEditSequencePlan{}, err
		}
		for name, members := range c.Dashboards.Items() {
			if !slices.Contains(members, c.Pages[index].Slug) {
				continue
			}
			member, err := planConfigEditMembership(d, c, tree, name, selector.structure, index, value)
			if err != nil {
				return configEditSequencePlan{}, errConfigEditSource
			}
			plan.extra = append(plan.extra, member)
		}
		return plan, nil
	}
	if selector.structure != configEditCreatePage {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	title, ok := configEditLayoutText(value)
	if value == nil {
		title = "New page"
	} else if !ok {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	slug := titleToSlug(title)
	if value != nil && !configEditPageNameAvailable(c, slug) {
		return configEditSequencePlan{}, errConfigEditOperations
	}

	var membership configEditSequencePlan
	if selector.dashboard != "" {
		if value == nil {
			slug = "editor-preview-page-" + strconv.Itoa(len(c.Pages))
			members, _ := c.Dashboards.Get(selector.dashboard)
			for slices.Contains(members, slug) {
				slug += "-new"
			}
		}
		var err error
		membership, err = planConfigEditMembership(d, c, tree, selector.dashboard, selector.structure, index, slug)
		if err != nil {
			return configEditSequencePlan{}, err
		}
	}
	return d.planPageCreation(raw, expanded, index, title, []string{"full"}, membership)
}

func configEditPageNameAvailable(c *config, slug string) bool {
	if slices.Contains(reservedPageSlugs, slug) {
		return false
	}
	for dashboard := range c.Dashboards.Items() {
		if dashboard != "Default" && titleToSlug(dashboard) == slug {
			return false
		}
	}
	for index := range c.Pages {
		if c.Pages[index].Slug == slug {
			return false
		}
	}
	return true
}

func configEditPageCreationLines(title string, sizes []string) []string {
	lines := []string{"name: " + strconv.Quote(title), "columns:"}
	for _, size := range sizes {
		lines = append(lines, "  - size: "+size)
	}
	return lines
}

func (d *configEditDocument) planPageCreation(raw, expanded *yaml.Node, index int, title string, sizes []string,
	membership configEditSequencePlan) (configEditSequencePlan, error) {
	original := raw.Content[index]
	anchor, ok := d.blockMappingEntry(original, true, func(string) bool { return true })
	insertBefore := false
	if !ok {
		// The existing page can contain includes. Adding a sibling before its
		// dash needs a verified start, independent of the page's end.
		anchor, ok = d.blockMappingStart(original)
		insertBefore = ok
	}
	if membership.token.occurrence != 0 &&
		(!ok || anchor.occurrence != membership.token.occurrence) {
		// Preserve the established inline creation workflow when it is
		// available. Otherwise an eligible included page file may be edited
		// together with the membership source.
		if inline, err := d.planPageInlineBeforeIncludes(raw, expanded, membership, configEditPageCreationLines(title, sizes)); err == nil {
			return inline, nil
		}
	}
	if !ok || !insertBefore && !sameInspectorYAMLNode(original, expanded.Content[index]) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	var plan configEditSequencePlan
	var err error
	plan, err = d.appendLayoutMapping(original, anchor, expanded, configEditPageCreationLines(title, sizes))
	if err != nil {
		return configEditSequencePlan{}, err
	}
	last := len(plan.items) - 1
	destination := index + 1
	if insertBefore {
		destination = index
		plan.token.start, plan.token.end = anchor.start, anchor.start
	}
	plan.items = slices.Insert(plan.items[:last], destination, plan.items[last])
	if membership.token.occurrence != 0 {
		if membership.token.occurrence == plan.token.occurrence && membership.token.start == plan.token.start {
			return configEditSequencePlan{}, errConfigEditSource
		}
		plan.extra = append(plan.extra, membership)
	}
	return plan, nil
}

// An included page's bytes need not be copied or changed to create a new
// page. When the pages key itself belongs to the dashboard membership file,
// insert a new inline entry before its existing entries or include directives.
func (d *configEditDocument) planPageInlineBeforeIncludes(raw, expanded *yaml.Node,
	membership configEditSequencePlan, lines []string) (configEditSequencePlan, error) {
	root := d.root
	if root.Kind == yaml.DocumentNode {
		root = root.Content[0]
	}
	key, _ := configEditMappingValue(root, "pages")
	token, err := d.token(key)
	if err != nil || token.occurrence != membership.token.occurrence ||
		raw.Line <= key.Line || raw.Line > len(d.lines) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	newline := bytes.IndexByte(source[token.end:], '\n')
	if newline < 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	tail := bytes.TrimSpace(source[token.end : token.end+newline])
	if len(tail) == 0 || tail[0] != ':' {
		return configEditSequencePlan{}, errConfigEditSource
	}
	tail = bytes.TrimSpace(tail[1:])
	if len(tail) != 0 && tail[0] != '#' {
		return configEditSequencePlan{}, errConfigEditSource
	}
	line := d.lines[raw.Line-1]
	dash := raw.Column - 1
	depth := dash - d.parsed.editLines[key.Line-1].indent
	if depth < 0 || dash < 0 || dash >= len(line) || line[dash] != '-' ||
		len(bytes.Trim(line[:dash], " ")) != 0 {
		return configEditSequencePlan{}, errConfigEditSource
	}
	point := token.end + newline + 1
	if point == membership.token.start {
		return configEditSequencePlan{}, errConfigEditSource
	}
	indent, ending := strings.Repeat(" ", depth), "\n"
	if source[point-2] == '\r' {
		ending = "\r\n"
	}
	block := []byte(indent + "- " + lines[0] + ending + indent + "  " + strings.Join(lines[1:], ending+indent+"  ") + ending)
	token.start, token.end = point, point
	plan, err := appendConfigEditSequenceEntry(token, expanded, block)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	last := len(plan.items) - 1
	plan.items = slices.Insert(plan.items[:last], 0, plan.items[last])
	plan.extra = []configEditSequencePlan{membership}
	return plan, nil
}

func (d *configEditDocument) blockMappingStart(node *yaml.Node) (configEditToken, bool) {
	if !directConfigEditorMapping(node) || node.Style != 0 || len(node.Content) == 0 ||
		node.HeadComment != "" || node.Content[0].HeadComment != "" {
		return configEditToken{}, false
	}
	first := node.Content[0]
	token, err := d.token(first)
	if err != nil {
		return configEditToken{}, false
	}
	start := d.parsed.editLines[first.Line-1].offset
	source := d.parsed.inspector.editFiles[token.occurrence].contents
	newline := bytes.IndexByte(source[token.end:], '\n')
	if newline < 0 || !bytes.Equal(bytes.TrimSpace(source[start:token.start]), []byte("-")) {
		return configEditToken{}, false
	}
	return configEditToken{token.occurrence, start, token.end + newline + 1}, true
}

func configEditFooterPosition(c *config, list widgets) string {
	used := make(map[int]bool, len(list))
	for _, item := range list {
		micro, ok := item.(microWidget)
		if !ok {
			return ""
		}
		used[micro.GetPosition()] = true
	}
	for position := 1; position <= c.FooterMicroWidgets.MaxPerSide; position++ {
		if !used[position] {
			return strconv.Itoa(position)
		}
	}
	return ""
}

func planConfigEditFooterOrder(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	if len(selector.widgets) != 1 || value != nil && value != true {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	path, list := selector.widgetRegion(c)
	index := selector.widgets[0]
	neighbor := index + 1
	if selector.structure == configEditMoveUp {
		neighbor = index - 1
	}
	if index < 0 || index >= len(list) || neighbor < 0 || neighbor >= len(list) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	raw, expanded := configEditWidgetSequence(d.root, path), configEditWidgetSequence(tree, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(list) || len(expanded.Content) != len(list) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	return planConfigEditMicroPositionSwap(d, raw, expanded, list[index], list[neighbor])
}

// Status-bar micro-widgets are also sorted by their configured position.
// Resolve both runtime siblings to the original YAML before choosing a swap.
func planConfigEditNestedMicroOrder(d *configEditDocument, c *config, tree *yaml.Node, selector configEditSelector, value any) (configEditSequencePlan, error) {
	if len(selector.widgets) < 2 || value != nil && value != true {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	location, current, _ := selector.widgetLocation(c)
	other := selector
	other.widgets = slices.Clone(selector.widgets)
	if selector.structure == configEditMoveUp {
		other.widgets[len(other.widgets)-1]--
	} else {
		other.widgets[len(other.widgets)-1]++
	}
	_, next, _ := other.widgetLocation(c)
	a, aOK := current.(microWidget)
	b, bOK := next.(microWidget)
	if !aOK || !bOK || len(location) == 0 {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	path := location[:len(location)-1]
	raw, expanded := configEditWidgetSequence(d.root, path), configEditWidgetSequence(tree, path)
	if raw == nil || expanded == nil || len(raw.Content) != len(expanded.Content) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if a.GetPosition() != b.GetPosition() {
		return planConfigEditMicroPositionSwap(d, raw, expanded, current, next)
	}
	return d.swapLayoutEntries(raw, expanded, configEditWidgetSourceIndex(current, expanded), configEditWidgetSourceIndex(next, expanded),
		func(node *yaml.Node) (configEditToken, bool) { return d.widgetEntry(node, true, false) })
}

func planConfigEditMicroPositionSwap(d *configEditDocument, raw, expanded *yaml.Node, current, next widget) (configEditSequencePlan, error) {
	patchPosition := func(item, other widget) (configEditSequencePlan, error) {
		sourceIndex := configEditWidgetSourceIndex(item, expanded)
		if sourceIndex < 0 {
			return configEditSequencePlan{}, errConfigEditSource
		}
		_, rawPosition := configEditMappingValue(raw.Content[sourceIndex], "position")
		_, position := configEditMappingValue(expanded.Content[sourceIndex], "position")
		token, err := d.explicitScalar(raw.Content[sourceIndex], "position")
		micro, ok := other.(microWidget)
		original, originalOK := item.(microWidget)
		var pos int
		if !ok || !originalOK || err != nil || position == nil || rawPosition == nil || rawPosition.Style != 0 || rawPosition.ShortTag() != "!!int" ||
			!sameInspectorYAMLNode(rawPosition, position) || rawPosition.Decode(&pos) != nil || pos != original.GetPosition() {
			return configEditSequencePlan{}, errConfigEditSource
		}
		replacement := strconv.Itoa(micro.GetPosition())
		return configEditSequencePlan{token: token, post: []byte(replacement), sequence: position, scalar: replacement}, nil
	}
	first, err := patchPosition(current, next)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	second, err := patchPosition(next, current)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	first.extra = append(first.extra, second)
	return first, nil
}
