package glance

import (
	"bytes"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	configEditRootFileScope    = "root-page-file"
	configEditRootFileAdd      = "add-page-include"
	configEditRootFileCreate   = "create-page-include"
	configEditRootFileRetarget = "retarget-page-include"
	configEditRootFileRemove   = "remove-page-include"
	configEditRootFileUp       = "page-include-up"
	configEditRootFileDown     = "page-include-down"
)

type configEditRootPageReference struct {
	token      configEditToken
	occurrence int
	indent     string
}

func configEditRootPageRefs(d *configEditDocument, c *config) []configEditRootPageReference {
	raw := configEditWidgetSequence(d.root, []configEditStep{{key: "pages"}})
	if raw == nil || raw.Style != 0 || len(raw.Content) != len(c.Pages) {
		return nil
	}
	root := d.root
	if root.Kind == yaml.DocumentNode {
		root = root.Content[0]
	}
	key, _ := configEditMappingValue(root, "pages")
	header, err := d.token(key)
	if err != nil || header.occurrence != 1 || key.Column != 1 {
		return nil
	}
	inspector := d.parsed.inspector
	lines := bytes.SplitAfter(inspector.editFiles[1].contents, []byte{'\n'})
	offsets := make([]int, len(lines))
	for i := 1; i < len(lines); i++ {
		offsets[i] = offsets[i-1] + len(lines[i-1])
	}
	owners := make([]int, len(raw.Content))
	counts := make(map[int]int)
	for i, node := range raw.Content {
		if node.Line < 1 || node.Line > len(d.parsed.inspectorOccurrences) {
			return nil
		}
		id := int(d.parsed.inspectorOccurrences[node.Line-1])
		for id > 1 && inspector.occurrences[id-1].Parent > 1 {
			id = inspector.occurrences[id-1].Parent
		}
		owners[i] = id
		counts[id]++
	}
	refs := make([]configEditRootPageReference, len(owners))
	for i, id := range owners {
		if id <= 1 || counts[id] != 1 {
			continue
		}
		occ := inspector.occurrences[id-1]
		target, exists := inspector.editFiles[id]
		if !exists || occ.Parent != 1 || occ.Directive <= d.parsed.Sources[key.Line-1].Line || occ.Directive > len(lines) {
			continue
		}
		line := lines[occ.Directive-1]
		if !bytes.HasSuffix(line, []byte{'\n'}) {
			continue
		}
		matches := configIncludePattern.FindSubmatch(bytes.TrimRight(line, "\r\n"))
		if len(matches) != 3 || len(matches[1]) == 0 ||
			!bytes.HasPrefix(line, append(bytes.Clone(matches[1]), '$')) ||
			!configEditRootPagePath(strings.TrimPrefix(string(matches[2]), "./")) ||
			filepath.Join(filepath.Dir(inspector.editFiles[1].path), string(matches[2])) != target.path {
			continue
		}
		start := offsets[occ.Directive-1]
		if start <= header.end {
			continue
		}
		refs[i] = configEditRootPageReference{configEditToken{1, start, start + len(line)}, id, string(matches[1])}
	}
	return refs
}

func configEditRootPagePath(name string) bool {
	return configEditIncludeFilename.MatchString(strings.TrimPrefix(name, "pages/"))
}

func configEditRootPageMembers(d *configEditDocument, c *config, tree *yaml.Node, index int) ([]configEditSequencePlan, []string, error) {
	var plans []configEditSequencePlan
	var dashboards []string
	for name, members := range c.Dashboards.Items() {
		if !slices.Contains(members, c.Pages[index].Slug) {
			continue
		}
		plan, err := planConfigEditMembership(d, c, tree, name, configEditRemovePage, index, true)
		if err != nil {
			return nil, nil, err
		}
		plans = append(plans, plan)
		dashboards = append(dashboards, name)
	}
	return plans, dashboards, nil
}

func configEditRootPageNeighbor(refs []configEditRootPageReference, index int, action string) (int, bool) {
	neighbor := index + 1
	if action == configEditRootFileUp {
		neighbor = index - 1
	}
	return neighbor, neighbor >= 0 && neighbor < len(refs) &&
		refs[neighbor].occurrence != 0 && refs[neighbor].indent == refs[index].indent
}

func configEditRootPageSelectors(refs []configEditRootPageReference) []configEditSelector {
	var out []configEditSelector
	add := func(index int, action string) {
		out = append(out, configEditSelector{scope: configEditRootFileScope, page: index, property: action, structure: action})
	}
	for i, ref := range refs {
		if ref.occurrence == 0 {
			continue
		}
		if len(out) == 0 {
			add(i, configEditRootFileAdd)
			add(i, configEditRootFileCreate)
		}
		for _, action := range []string{configEditRootFileUp, configEditRootFileDown} {
			if _, ok := configEditRootPageNeighbor(refs, i, action); ok {
				add(i, action)
			}
		}
		add(i, configEditRootFileRetarget)
		if len(refs) > 1 {
			add(i, configEditRootFileRemove)
		}
	}
	return out
}

func configEditDescribeRootPage(d *configEditDocument, c *config, tree *yaml.Node, refs []configEditRootPageReference, selector configEditSelector, field *configEditorField) (configEditToken, error) {
	ref := refs[selector.page]
	field.Reference = ref.occurrence
	field.Kind, field.Value = "action", false
	switch selector.structure {
	case configEditRootFileAdd, configEditRootFileRetarget, configEditRootFileCreate:
		field.Kind, field.Value, field.Options = "add-widget", "", []string{"item"}
		field.CreationFields = []configEditorCreationField{{Name: "filename", Kind: "page-file", Required: true}}
		if selector.structure == configEditRootFileCreate {
			field.CreationFields = append([]configEditorCreationField{{Name: "name", Kind: "text", Required: true}}, field.CreationFields...)
			var dashboards []string
			for name, members := range c.Dashboards.Items() {
				if _, err := planConfigEditMembership(d, c, tree, name, configEditCreatePage, selector.page, "editor-new-page-preview"); err == nil &&
					!slices.Contains(members, "editor-new-page-preview") {
					dashboards = append(dashboards, name)
				}
			}
			if len(dashboards) != 0 {
				field.CreationFields = append(field.CreationFields, configEditorCreationField{Name: "dashboard", Kind: "text", Options: dashboards})
			}
		}
	case configEditRootFileRemove:
		plans, affected, err := configEditRootPageMembers(d, c, tree, selector.page)
		if err != nil {
			return configEditToken{}, err
		}
		field.AffectedDashboards = affected
		field.PreservesIncludes = true
		field.Sources = []int{ref.token.occurrence}
		for _, plan := range plans {
			if !slices.Contains(field.Sources, plan.token.occurrence) {
				field.Sources = append(field.Sources, plan.token.occurrence)
			}
		}
		if len(field.Sources) > configEditMaxFiles {
			return configEditToken{}, errConfigEditSource
		}
	case configEditRootFileUp, configEditRootFileDown:
		// The two directives have the same verified parent.
	default:
		return configEditToken{}, errConfigEditOperations
	}
	return ref.token, nil
}

func configEditRootPageForm(value any, action string) (filename, title, dashboard string, err error) {
	form, ok := value.([]any)
	if !ok || len(form) < 3 || len(form) > 7 || len(form)%2 != 1 || form[0] != "item" {
		return "", "", "", errConfigEditOperations
	}
	seen := make(map[string]bool)
	for i := 1; i < len(form); i += 2 {
		key, ok := form[i].(string)
		text, textOK := form[i+1].(string)
		if !ok || !textOK || seen[key] {
			return "", "", "", errConfigEditOperations
		}
		seen[key] = true
		switch key {
		case "filename":
			filename = text
		case "name":
			title = text
		case "dashboard":
			dashboard = text
		default:
			return "", "", "", errConfigEditOperations
		}
	}
	if !configEditRootPagePath(filename) || action == configEditRootFileCreate && (!strings.HasPrefix(filename, "pages/") || title == "") ||
		action != configEditRootFileCreate && (seen["name"] || seen["dashboard"]) {
		return "", "", "", errConfigEditOperations
	}
	return filename, title, dashboard, nil
}

func buildConfigEditRootPageCandidate(d *configEditDocument, inputs *frozenConfigEditInputs, baseline *compiledConfigEdit, before *yaml.Node, operation configEditOperation) (*configEditCandidate, error) {
	selector := operation.selector
	refs := configEditRootPageRefs(d, baseline.config)
	index := selector.page
	pages := configEditWidgetSequence(before, []configEditStep{{key: "pages"}})
	if index < 0 || index >= len(refs) || refs[index].occurrence == 0 || pages == nil || len(pages.Content) != len(refs) {
		return nil, errConfigEditSource
	}
	if selector.dashboardCount(baseline.config) > 1 && !selector.allowShared {
		return nil, errConfigEditOperations
	}
	ref := refs[index]
	source := inputs.root.contents
	var splices []configEditSplice
	var plans []configEditSequencePlan
	var creation *configEditChange
	var retarget bool
	digest := configEditSemanticDigest(before)
	switch selector.structure {
	case configEditRootFileUp, configEditRootFileDown:
		neighbor, ok := configEditRootPageNeighbor(refs, index, selector.structure)
		if !ok || operation.value != true {
			return nil, errConfigEditOperations
		}
		other := refs[neighbor].token
		splices = append(splices, configEditSplice{ref.token, string(source[other.start:other.end]), true},
			configEditSplice{other, string(source[ref.token.start:ref.token.end]), true})
		pages.Content[index], pages.Content[neighbor] = pages.Content[neighbor], pages.Content[index]
	case configEditRootFileRemove:
		if operation.value != true || len(refs) < 2 {
			return nil, errConfigEditOperations
		}
		var affected []string
		var err error
		plans, affected, err = configEditRootPageMembers(d, baseline.config, before, index)
		if err != nil || len(affected) > 0 && !selector.allowShared {
			return nil, errConfigEditOperations
		}
		splices = append(splices, configEditSplice{ref.token, "", true})
		pages.Content = slices.Delete(pages.Content, index, index+1)
	case configEditRootFileAdd, configEditRootFileCreate, configEditRootFileRetarget:
		filename, title, dashboard, err := configEditRootPageForm(operation.value, selector.structure)
		if err != nil {
			return nil, err
		}
		target := filepath.Join(filepath.Dir(inputs.root.path), filename)
		if !configEditIncludeCreationAllowed(baseline.config, filepath.Dir(inputs.root.path), target) {
			return nil, errConfigEditSource
		}
		ending := "\n"
		if bytes.HasSuffix(source[ref.token.start:ref.token.end], []byte("\r\n")) {
			ending = "\r\n"
		}
		var fragment []byte
		if selector.structure == configEditRootFileCreate {
			if _, valid := configEditLayoutText(title); !valid {
				return nil, errConfigEditOperations
			}
			if dashboard != "" {
				plan, err := planConfigEditMembership(d, baseline.config, before, dashboard, configEditCreatePage, index, titleToSlug(title))
				if err != nil {
					return nil, err
				}
				plans = append(plans, plan)
			}
			fragment = []byte("- name: " + strconv.Quote(title) + ending + "  columns:" + ending + "    - size: full" + ending)
			creation, err = configEditCreateIncludeFile(inputs, baseline.config, inputs.root.path, filename, fragment)
			if err != nil {
				return nil, err
			}
		} else {
			if _, alreadyUsed := inputs.files[target]; alreadyUsed {
				return nil, errConfigEditOperations
			}
			dependency, err := readConfigEditIncludeDependency(filepath.Dir(inputs.root.path), target)
			if err != nil {
				return nil, err
			}
			fragment = dependency.contents
			if configIncludePattern.Match(fragment) || bytes.Contains(fragment, []byte("${")) {
				return nil, errConfigEditSource
			}
			inputs.dependencies = map[string]configEditSource{target: dependency}
		}
		node, err := configEditSyntaxTree(fragment)
		if err != nil || node.Kind != yaml.SequenceNode || len(node.Content) != 1 {
			return nil, errConfigEditValidation
		}
		reference := ref.token
		retarget = selector.structure == configEditRootFileRetarget
		if retarget {
			pages.Content[index] = node.Content[0]
		} else {
			reference.start = reference.end
			pages.Content = slices.Insert(pages.Content, index+1, node.Content[0])
		}
		splices = append(splices, configEditSplice{reference, ref.indent + "$include: " + filename + ending, true})
	default:
		return nil, errConfigEditOperations
	}
	for _, plan := range plans {
		splices = append(splices, configEditSplice{plan.token, string(plan.post), true})
		plan.applySyntax()
	}
	changes, err := d.spliceChanges(splices)
	if err != nil || len(changes) == 0 || creation != nil && len(changes) >= configEditMaxFiles {
		return nil, errConfigEditSource
	}
	if creation != nil {
		changes = append([]configEditChange{*creation}, changes...)
	}
	compiled, err := inputs.compileSourceGraph(changes, true, true)
	if err != nil {
		return nil, err
	}
	if selector.structure == configEditRootFileRemove && !d.verifyRemovedIncludeEdges(compiled.source,
		append([]configEditSequencePlan{{token: ref.token, removesIncludes: true}}, plans...)) {
		return nil, errConfigEditSource
	}
	after, err := configEditSyntaxTree(compiled.expanded.Contents)
	if err != nil || !sameInspectorYAMLNode(before, after) ||
		retarget && compiled.config.Pages[index].Slug != baseline.config.Pages[index].Slug {
		return nil, errConfigEditValidation
	}
	return &configEditCandidate{inputs: inputs, compiled: compiled, changes: changes, baseline: digest, graphEdit: true}, nil
}
