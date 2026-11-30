package glance

import (
	"bytes"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

func configEditWidgetTransferAction(action string) bool {
	return action == configEditMoveColumn || action == configEditDuplicateTo || action == configEditMoveWidgetRange
}

const (
	configEditMoveWidgetRange   = "move-widgets-to"
	configEditWidgetRangeLimit  = 4
	configEditTransferBeginning = " / Beginning"
)

type configEditWidgetTransferTarget struct {
	label  string
	path   []configEditStep
	count  int
	column bool
	kinds  []string
	page   int
}

// The labels contain source coordinates and registry identifiers only. User
// configured titles may come from protected or substituted source values.
func configEditWidgetTransferTargets(c *config, page int) []configEditWidgetTransferTarget {
	if page < 0 || page >= len(c.Pages) {
		return nil
	}
	var targets []configEditWidgetTransferTarget
	var visit func(configEditSelector, string, []configEditStep, widgets, []string)
	visit = func(selector configEditSelector, label string, path []configEditStep, list widgets, kinds []string) {
		if len(selector.widgets) >= configInspectorMaxDepth || len(targets) >= configInspectorMaxNodes {
			return
		}
		targets = append(targets, configEditWidgetTransferTarget{label: label, path: path, count: len(list), column: len(selector.widgets) == 0 && selector.region == "widgets", kinds: kinds, page: page})
		for index, item := range list {
			container, ok := item.(widgetContainer)
			if !ok || len(targets) >= configInspectorMaxNodes {
				continue
			}
			if _, micro := item.(*statusBarWidget); micro {
				continue
			}
			child := selector
			child.widgets = append(slices.Clone(selector.widgets), index)
			name := item.GetType()
			childLabel := label + " / " + strings.ToUpper(name[:1]) + name[1:] + " " + strconv.Itoa(index+1)
			location := append(slices.Clone(path), configEditStep{index: index}, configEditStep{key: "widgets"})
			_, permitted := configEditNestedWidgetCatalog(configEditorValueType(reflect.TypeOf(item)), reflect.TypeFor[widgets]())
			visit(child, childLabel, location, container.childWidgets(), permitted)
		}
	}
	addRegion := func(region string, column int, label string) {
		selector := configEditSelector{page: page, column: column, region: region, structure: configEditAppendWidget}
		path, list := selector.widgetRegion(c)
		visit(selector, label, path, list, configEditWidgetTypes(c, selector))
	}
	addRegion("head-widgets", 0, "Head widgets")
	addRegion("bottom-widgets", 0, "Bottom widgets")
	for column := range c.Pages[page].Columns {
		addRegion("widgets", column, "Column "+strconv.Itoa(column+1))
	}
	return targets
}

// Compare every membership and explicit grant, including denied routes. Equal
// per-dashboard membership and page restrictions imply equal viewer sets.
func configEditTransferAudienceMatches(c *config, from, to int) bool {
	left, right := c.Pages[from].Slug, c.Pages[to].Slug
	for index := range c.Pages {
		if index != from && c.Pages[index].Slug == left || index != to && c.Pages[index].Slug == right {
			return false
		}
	}
	if len(c.Auth.Access.Dashboards) == 0 && !c.Auth.Guest.Enabled {
		return true
	}
	equal := func(pages []string) bool { return slices.Contains(pages, left) == slices.Contains(pages, right) }
	for _, pages := range c.Dashboards.Items() {
		if !equal(pages) {
			return false
		}
	}
	for _, rule := range c.Auth.Access.Dashboards {
		if !equal(rule.Pages) {
			return false
		}
	}
	if c.Auth.Guest.Enabled {
		for _, pages := range c.Auth.Guest.Dashboards {
			if !equal(pages) {
				return false
			}
		}
	}
	return true
}

func configEditScopedWidgetTransferTargets(c *config, page int) []configEditWidgetTransferTarget {
	targets := configEditWidgetTransferTargets(c, page)
	for i := range c.Pages {
		if i == page || !configEditTransferAudienceMatches(c, page, i) {
			continue
		}
		for _, target := range configEditWidgetTransferTargets(c, i) {
			if len(targets) >= configInspectorMaxNodes {
				return targets
			}
			target.label = "Page " + strconv.Itoa(i+1) + " / " + target.label
			targets = append(targets, target)
		}
	}
	return targets
}

func configEditWidgetTransferDashboards(c *config, source, target int) int {
	count := 0
	for _, pages := range c.Dashboards.Items() {
		if slices.Contains(pages, c.Pages[source].Slug) || slices.Contains(pages, c.Pages[target].Slug) {
			count++
		}
	}
	return count
}

// Reuse the ordinary append geometry for an existing, empty or omitted
// destination. The discovery probe only needs its physical write range.
func (target configEditWidgetTransferTarget) insertionPlan(d *configEditDocument, before *yaml.Node, entries [][]string, stage, beginning bool) (configEditSequencePlan, error) {
	return d.planConfigEditListAppendMany(before, target.path, target.count, entries,
		func(node *yaml.Node) (configEditToken, bool) { return d.widgetEntry(node, true, false) }, stage, beginning)
}

func configEditWidgetRangeChoice(action, value string) (int, string, bool, bool) {
	value, beginning := strings.CutSuffix(value, configEditTransferBeginning)
	if action != configEditMoveWidgetRange {
		return 1, value, beginning, true
	}
	count, label, ok := strings.Cut(value, " | ")
	size, err := strconv.Atoi(count)
	return size, label, beginning, ok && err == nil && size >= 2 && size <= configEditWidgetRangeLimit && strconv.Itoa(size) == count
}

type configEditWidgetTransferSource struct {
	location       []configEditStep
	kind           string
	node, sequence *yaml.Node
	token, first   configEditToken
	duplicate      bool
	sameSourceOnly bool
	page           int
}

func describeConfigEditWidgetTransferSource(d *configEditDocument, c *config, before *yaml.Node, selector configEditSelector) (configEditWidgetTransferSource, error) {
	if selector.scope != "" || len(selector.widgets) == 0 {
		return configEditWidgetTransferSource{}, errConfigEditOperations
	}
	location, item, _ := selector.widgetLocation(c)
	if len(location) == 0 || item == nil {
		return configEditWidgetTransferSource{}, errConfigEditOperations
	}
	if _, micro := item.(microWidget); micro {
		return configEditWidgetTransferSource{}, errConfigEditOperations
	}
	index := location[len(location)-1].index
	path := location[:len(location)-1]
	raw, expanded := configEditWidgetSequence(d.root, path), configEditWidgetSequence(before, path)
	if raw == nil || expanded == nil || index >= len(raw.Content) || len(raw.Content) != len(expanded.Content) {
		return configEditWidgetTransferSource{}, errConfigEditSource
	}
	duplicate := selector.structure == configEditDuplicateTo
	if !duplicate && len(selector.widgets) > 1 && len(raw.Content) == 1 {
		return configEditWidgetTransferSource{}, errConfigEditOperations
	}
	node := raw.Content[index]
	entry, ok := d.widgetEntry(node, false, false)
	if !ok && configEditCreationLiteralWidget(node, item.GetType(), false, 0, false, false) {
		entry, ok = d.blockMappingEntry(node, true, func(string) bool { return true })
	}
	sameSourceOnly := !ok && !duplicate
	if sameSourceOnly {
		// Like in-list reorder, a move within one file may retain protected
		// literal settings. Copying them into another source would change
		// their ownership and is outside the reorder permission.
		entry, ok = d.widgetEntry(node, true, false)
	}
	if !ok || !sameInspectorYAMLNode(node, expanded.Content[index]) {
		return configEditWidgetTransferSource{}, errConfigEditSource
	}
	first, err := d.token(node.Content[0])
	if err != nil {
		return configEditWidgetTransferSource{}, err
	}
	return configEditWidgetTransferSource{location: location, kind: item.GetType(), node: expanded.Content[index],
		sequence: expanded, token: entry, first: first, duplicate: duplicate, sameSourceOnly: sameSourceOnly, page: selector.page}, nil
}

func (target configEditWidgetTransferTarget) verifyInsert(source configEditWidgetTransferSource, token configEditToken) error {
	path := source.location[:len(source.location)-1]
	if !slices.Contains(target.kinds, source.kind) || slices.Equal(path, target.path) ||
		len(target.path) >= len(source.location) && slices.Equal(source.location, target.path[:len(source.location)]) {
		return errConfigEditOperations
	}
	if source.sameSourceOnly && (token.occurrence != source.token.occurrence || target.page != source.page) ||
		!source.duplicate && token.occurrence == source.token.occurrence && token.start < source.token.end && source.token.start < token.end {
		return errConfigEditSource
	}
	return nil
}

func configEditTransferLines(d *configEditDocument, source configEditWidgetTransferSource) ([]string, bool) {
	file := d.parsed.inspector.editFiles[source.token.occurrence].contents
	entry := source.token
	lines := strings.Split(strings.TrimSuffix(string(file[source.first.start:entry.end]), "\n"), "\n")
	indent := strings.Repeat(" ", source.first.start-entry.start)
	for index, line := range lines {
		if index > 0 && !strings.HasPrefix(line, indent) && strings.TrimSpace(line) != "" {
			return nil, false
		}
		lines[index] = strings.TrimSuffix(strings.TrimPrefix(line, indent), "\r")
	}
	return lines, true
}

func planConfigEditWidgetRangeTransfer(d *configEditDocument, c *config, before *yaml.Node, selector configEditSelector, target configEditWidgetTransferTarget, count int, beginning bool) (configEditSequencePlan, error) {
	if target.page != selector.page && !configEditTransferAudienceMatches(c, selector.page, target.page) ||
		!selector.allowShared && configEditWidgetTransferDashboards(c, selector.page, target.page) > 1 ||
		count < 1 || count > configEditWidgetRangeLimit || count > 1 && target.page != selector.page {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	source, err := describeConfigEditWidgetTransferSource(d, c, before, selector)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	entry := source.token
	index := source.location[len(source.location)-1].index
	if count > len(source.sequence.Content)-index ||
		count > 1 && (source.duplicate || len(selector.widgets) > 1 && count == len(source.sequence.Content)) {
		return configEditSequencePlan{}, errConfigEditOperations
	}
	members := []configEditWidgetTransferSource{source}
	for offset := 1; offset < count; offset++ {
		next := selector
		next.widgets = slices.Clone(next.widgets)
		next.widgets[len(next.widgets)-1] += offset
		member, err := describeConfigEditWidgetTransferSource(d, c, before, next)
		if err != nil || member.token.occurrence != entry.occurrence || member.token.start != entry.end ||
			member.sequence != source.sequence {
			return configEditSequencePlan{}, errConfigEditSource
		}
		entry.end = member.token.end
		members = append(members, member)
	}
	lines := make([][]string, 0, len(members))
	for _, member := range members {
		item, ok := configEditTransferLines(d, member)
		if !ok {
			return configEditSequencePlan{}, errConfigEditSource
		}
		lines = append(lines, item)
	}
	insert, err := target.insertionPlan(d, before, lines, true, beginning)
	if err != nil {
		return configEditSequencePlan{}, err
	}
	start := slices.Index(insert.items, insert.insertedNode)
	if start < 0 || count > len(insert.items)-start {
		return configEditSequencePlan{}, errConfigEditSource
	}
	for i, member := range members {
		if err = target.verifyInsert(member, insert.token); err != nil {
			return configEditSequencePlan{}, err
		}
		if !sameInspectorYAMLNode(member.node, insert.items[start+i]) {
			return configEditSequencePlan{}, errConfigEditSource
		}
	}
	// The whole-document syntax validator checks the intended edit after
	// applying the splices. Also bind the proposal to the original node:
	// reindenting a block scalar may otherwise change the proposed value.
	if insert.insertedNode == nil || !sameInspectorYAMLNode(source.node, insert.insertedNode) {
		return configEditSequencePlan{}, errConfigEditSource
	}
	if source.duplicate {
		return insert, nil
	}
	plan := configEditSequencePlan{token: entry, sequence: source.sequence,
		items: slices.Delete(slices.Clone(source.sequence.Content), index, index+count), extra: []configEditSequencePlan{insert}}
	if len(plan.items) == 0 {
		file := d.parsed.inspector.editFiles[entry.occurrence].contents
		ending := "\n"
		if bytes.HasSuffix(file[entry.start:entry.end], []byte("\r\n")) {
			ending = "\r\n"
		}
		prefix := file[entry.start:source.first.start]
		plan.emptyCollection = true
		plan.post = append(bytes.Clone(prefix[:bytes.IndexByte(prefix, '-')]), "[]"+ending...)
	}
	return plan, nil
}
