package glance

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	configEditorMaxSelectors       = 12000
	configEditorMaxFields          = 4096
	configEditorSelectorProbeLimit = configEditorMaxSelectors + 1
)

// A scope limits enumeration before either budget is consumed. The zero value
// retains the bounded aggregate endpoint for diagnostics and existing clients.
type configEditorScope struct {
	kind                  string
	page, dashboard       int
	profiles, accessRoute bool
}

func parseConfigEditorScope(active *application, request *http.Request) (scope configEditorScope, base string, retain []string, ok bool) {
	raw := request.URL.RawQuery
	baseHeaders := request.Header.Values("X-Glance-Config-Base")
	retainHeaders := request.Header.Values("X-Glance-Config-Retain")
	if len(baseHeaders) > 1 || len(retainHeaders) > 1 {
		return
	}
	if raw == "" {
		return scope, "", nil, len(baseHeaders) == 0 && len(retainHeaders) == 0
	}
	if len(raw) > 128 {
		return
	}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return
	}
	for key, values := range query {
		switch key {
		case "scope":
			if len(values) != 1 {
				return
			}
		default:
			return
		}
	}
	parts := strings.Split(query.Get("scope"), ":")
	scope.kind = parts[0]
	switch scope.kind {
	case "global":
		if len(parts) != 1 {
			return
		}
	case "page", "dashboard":
		if scope.kind == "page" && len(parts) != 3 || scope.kind == "dashboard" && len(parts) != 2 {
			return
		}
		index, err := strconv.Atoi(parts[1])
		if err != nil || index < 0 || index >= max(1, len(active.dashboards)) || strconv.Itoa(index) != parts[1] {
			return
		}
		scope.dashboard = index
		if scope.kind == "page" {
			index, err = strconv.Atoi(parts[2])
			if err != nil || index < 0 || index >= len(active.Config.Pages) || strconv.Itoa(index) != parts[2] {
				return
			}
			scope.page = index
			if len(active.dashboards) != 0 && !slices.Contains(active.dashboards[scope.dashboard].Pages, &active.Config.Pages[index]) {
				return
			}
		}
	default:
		return
	}
	if len(baseHeaders) == 1 {
		base = baseHeaders[0]
		if !configEditorRequestID.MatchString(base) {
			return
		}
	}
	if len(retainHeaders) == 1 {
		if len(retainHeaders[0]) > configEditMaxOperations*65 {
			return
		}
		retain = strings.Split(retainHeaders[0], ",")
	}
	if len(retain) > configEditMaxOperations || len(retain) > 0 && base == "" {
		return
	}
	seen := make(map[string]bool, len(retain))
	for _, handle := range retain {
		if !configEditorRequestID.MatchString(handle) || seen[handle] {
			return
		}
		seen[handle] = true
	}
	return scope, base, retain, true
}

func (scope configEditorScope) name() string {
	switch scope.kind {
	case "page":
		return fmt.Sprintf("page:%d:%d", scope.dashboard, scope.page)
	case "dashboard":
		return fmt.Sprintf("dashboard:%d", scope.dashboard)
	default:
		return scope.kind
	}
}

func (scope configEditorScope) includesGlobal() bool {
	return scope.kind == "" || scope.kind == "global"
}
func (scope configEditorScope) includesPage(index int) bool {
	return scope.kind == "" || scope.kind == "page" && scope.page == index
}
func (scope configEditorScope) includesDashboard(index int) bool {
	return scope.kind == "" || (scope.kind == "page" || scope.kind == "dashboard") && scope.dashboard == index
}

func (editor *configEditor) capability(active *application, actor, session [32]byte, now time.Time, scope configEditorScope, base string, retain []string) (int, any) {
	if !editor.ready(active) {
		return http.StatusServiceUnavailable, configEditorStatus{Outcome: "unavailable"}
	}
	state := active.configInspector.Load()
	known := editor.contexts[actor]
	if known != nil && (known.session != session || known.revision != state.Revision || known.generation != state.RuntimeGeneration) {
		known = nil
	}
	if base != "" && (known == nil || known.view.Revision != base) {
		return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
	}
	// Retain only issued handles from this exact session and revision. A
	// context stores one bounded response plus at most one draft (16 edits),
	// not all handles ever exposed by navigation.
	handles := make(map[string]configEditSelector)
	for _, handle := range retain {
		selector, exists := known.handles[handle]
		if !exists {
			return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
		}
		handles[handle] = selector
	}
	if known != nil && known.scope == scope {
		for _, field := range known.view.Fields {
			handles[field.Handle] = known.handles[field.Handle]
		}
		known.handles = handles
		return http.StatusOK, known.view
	}
	if _, exists := editor.contexts[actor]; !exists && len(editor.contexts) >= configEditorMaxContexts {
		return http.StatusTooManyRequests, configEditorStatus{Outcome: "busy"}
	}
	document, fields, enumeration, code := editor.describeFieldsForScope(active, state, scope)
	if scope.kind == "" {
		editor.rememberAvailability(state, len(fields), now)
	}
	if code != http.StatusOK {
		outcome := "conflict"
		if code == http.StatusUnprocessableEntity {
			outcome = "rejected"
		}
		return code, configEditorStatus{Outcome: outcome}
	}
	if known != nil && !configEditorDocumentMatches(known, document) {
		return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
	}
	context := known
	if context == nil {
		context = &configEditorContext{
			session: session, generation: state.RuntimeGeneration, revision: state.Revision,
			files: make(map[int]os.FileInfo), groups: make(map[int]string),
			view: configEditorCapability{
				Revision: rand.Text(), SnapshotRevision: state.Revision, CSRF: rand.Text(),
				Expires: now.Add(configEditorLifetime),
			},
		}
		for occurrence, file := range document.parsed.inspector.editFiles {
			context.files[occurrence] = file.info
		}
	}
	context.scope = scope
	context.view.Scope = scope.name()
	context.view.DashboardRemovalBlockedByAccess = false
	if (scope.kind == "dashboard" || scope.kind == "page") && scope.dashboard >= 0 && scope.dashboard < len(active.dashboards) {
		name := active.dashboards[scope.dashboard].Name
		context.view.DashboardRemovalBlockedByAccess = name != "Default" && configEditDashboardAccessReferenced(&active.Config, name)
	}
	context.handles = handles
	context.view.Fields = make([]configEditorField, 0, len(fields))
	context.view.SourceProven = enumeration.sourceProven
	context.view.Enumeration = enumeration.configEditorEnumeration
	context.view.Creation = make(map[string][]configEditorCreationField)
	for _, described := range fields {
		group := context.groups[described.occurrence]
		if group == "" {
			group = rand.Text()
			context.groups[described.occurrence] = group
		}
		field := described.field
		// Stable opaque identity within this edit revision, including all
		// selector coordinates and operation metadata. Unissued or evicted
		// handles still fail the existing server-side lookup at Apply.
		fingerprint := editor.fingerprint("selector:"+context.view.Revision, fmt.Sprintf("%#v", described.selector))
		field.Handle, field.File = hex.EncodeToString(fingerprint[:]), group
		if field.Catalog != "" {
			for _, choice := range field.Options {
				configEditAddCreationCatalog(context.view.Creation, field.Catalog, choice, active.Config.Server.ConfigInspector.Editor.RestrictedTemplates)
			}
		}
		context.handles[field.Handle] = described.selector
		context.view.Fields = append(context.view.Fields, field)
	}
	editor.contexts[actor] = context
	return http.StatusOK, context.view
}

// The dashboard shares one short-lived summary per accepted revision. This
// summary grants no handles and cannot authorize a transaction.
func (editor *configEditor) menuAvailability(active *application, now time.Time) (int, any) {
	if !editor.ready(active) {
		return http.StatusServiceUnavailable, configEditorStatus{Outcome: "unavailable"}
	}
	state := active.configInspector.Load()
	if editor.availability.revision != state.Revision || !now.Before(editor.availability.Expires) {
		_, fields, _, _ := editor.describeFields(active, state)
		editor.rememberAvailability(state, len(fields), now)
	}
	return http.StatusOK, editor.availability
}

func (editor *configEditor) rememberAvailability(state *configInspectorState, writable int, now time.Time) {
	editor.availability = configEditorAvailability{
		revision: state.Revision, Writable: writable, Expires: now.Add(configEditorAvailabilityTTL),
	}
}

type describedConfigEditorField struct {
	selector   configEditSelector
	occurrence int
	field      configEditorField
}

type configEditorScan struct {
	configEditorEnumeration
	sourceProven int
}

func (editor *configEditor) describeFields(active *application, state *configInspectorState) (*configEditDocument, []describedConfigEditorField, configEditorScan, int) {
	return editor.describeFieldsForScope(active, state, configEditorScope{})
}

func (editor *configEditor) describeFieldsForScope(active *application, state *configInspectorState, scope configEditorScope) (*configEditDocument, []describedConfigEditorField, configEditorScan, int) {
	document, err := readConfigEditDocument(editor.path)
	if err != nil || state.digest != configEditorSourceDigest(document.parsed) {
		return nil, nil, configEditorScan{}, http.StatusConflict
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		return nil, nil, configEditorScan{}, http.StatusConflict
	}
	baseline, err := inputs.compile("", nil)
	if err != nil {
		return nil, nil, configEditorScan{}, http.StatusUnprocessableEntity
	}
	tree, err := configEditSyntaxTree(baseline.expanded.Contents)
	if err != nil || configEditSemanticDigest(tree) != active.Config.editSemanticDigest {
		return nil, nil, configEditorScan{}, http.StatusConflict
	}
	var fields []describedConfigEditorField
	var scan configEditorScan
	writable := make(map[int]bool)
	root := filepath.Dir(inputs.root.path)
	eligibleSource := func(occurrence int) bool {
		eligible, checked := writable[occurrence]
		if !checked {
			eligible = document.singlyOwned(occurrence) && configEditorWritableFile(root, document.parsed.inspector.editFiles[occurrence])
			writable[occurrence] = eligible
		}
		return eligible
	}
	planSources := func(plan configEditSequencePlan) []int {
		sources := []int{plan.token.occurrence}
		for _, part := range plan.extra {
			if !slices.Contains(sources, part.token.occurrence) {
				sources = append(sources, part.token.occurrence)
			}
		}
		if len(sources) > configEditMaxFiles {
			return nil
		}
		slices.Sort(sources)
		return sources
	}
	// Source proof describes a valid physical edit plan, independently of
	// the filesystem's current writability. A capability requires both.
	sourcesEligible := func(sources []int) bool {
		for _, source := range sources {
			if !eligibleSource(source) {
				return false
			}
		}
		return len(sources) != 0
	}
	selectors := configEditorSelectorsForScope(baseline.config, configEditorDashboardOrderSelectors(active, configEditorSelectorProbeLimit, scope), scope)
	if scope.profiles {
		selectors = append(configEditProviderProfileSelectors(baseline.config, selectors), selectors...)
	}
	var stylesheetOptions []string
	if stylesheets := configEditorStylesheetSelectors(baseline.config, scope); len(stylesheets) != 0 {
		stylesheetOptions = configEditorAvailableStylesheetProfiles(document, baseline.config, tree)
		for i := range stylesheets {
			stylesheets[i].profileOptions = stylesheetOptions
		}
		selectors = append(stylesheets, selectors...)
	}
	var rootRefs []configEditRootPageReference
	if scope.includesGlobal() {
		rootRefs = configEditRootPageRefs(document, baseline.config)
		selectors = append(configEditRootPageSelectors(rootRefs), selectors...)
	}
	scan.SelectorLimit = len(selectors) > configEditorMaxSelectors
	type transferOption struct {
		configEditWidgetTransferTarget
		token     configEditToken
		beginning bool
		start     bool
	}
	transferTargets := make(map[int][]transferOption)
	transferProbes := 0
	rangeTransferProbes := 0
	profileProbes := 0
	for _, selector := range selectors[:min(len(selectors), configEditorMaxSelectors)] {
		scan.SelectorsChecked++
		if selector.structure == configEditChangePageRoute && scope.accessRoute &&
			configEditPageRouteReferencedByAuth(baseline.config, baseline.config.Pages[selector.page].Slug) {
			selector.privilege = configEditorAccessRoutePrivilege
		}
		var token configEditToken
		field := configEditorField{Page: selector.page, Column: selector.column, Region: selector.region,
			Widgets: selector.widgets, Scope: selector.scope, Property: selector.propertyName()}
		if selector.dashboard != "" {
			field.Dashboard = &selector.dashboardID
		}
		if selector.structure != "" {
			if selector.scope == configEditRootFileScope {
				var err error
				token, err = configEditDescribeRootPage(document, baseline.config, tree, rootRefs, selector, &field)
				if err != nil {
					continue
				}
			} else if selector.structure == configEditProviderProfileRemove {
				plan, err := planConfigEditProviderProfile(document, baseline.config, tree, selector, true)
				if err != nil {
					continue
				}
				token, field.Kind, field.Value = plan.token, "action", false
				field.Sources = planSources(plan)
				field.PreservesIncludes = plan.removesIncludes || slices.ContainsFunc(plan.extra, func(part configEditSequencePlan) bool { return part.removesIncludes })
			} else if selector.structure == configEditProviderProfileAppend || selector.structure == configEditProviderProfileReplace {
				field.OptionSources = make(map[string][]int)
				for _, id := range selector.profileOptions {
					if profileProbes == configEditorMaxSelectors {
						scan.SelectorLimit = true
						break
					}
					profileProbes++
					plan, err := planConfigEditProviderProfile(document, baseline.config, tree, selector, id)
					if err != nil {
						continue
					}
					sources := planSources(plan)
					if sourcesEligible(sources) {
						token = plan.token
						field.Options = append(field.Options, id)
						field.OptionSources[id] = sources
					}
				}
				if len(field.Options) == 0 {
					continue
				}
				selector.profileOptions = slices.Clone(field.Options)
				field.Kind, field.Value = "move-column", ""
			} else if selector.structure == configEditTemplate {
				plan, err := describeConfigEditTemplate(document, baseline.config, tree, selector)
				if err != nil {
					continue
				}
				token = plan.token
				field.Kind, field.Value = "template", ""
				field.CreateInclude = plan.canCreateInclude()
				field.Help = "Replace with restricted markup. The configured text is private."
				if len(plan.fields) > 0 {
					field.Help += " Match operator-approved JSON paths with {{ .EditorValue \"path\" }}."
					field.Options = plan.fields
				}
			} else if configEditIncludeAction(selector.structure) {
				plan, err := describeConfigEditInclude(document, baseline.config, tree, selector)
				if err != nil {
					continue
				}
				token = plan.token
				field.Kind, field.Value = "add-item", ""
				if selector.structure == configEditInlineInclude {
					field.Kind, field.Value = "action", false
					field.Reference = plan.reference
				}
			} else if configEditWidgetTransferAction(selector.structure) {
				source, err := describeConfigEditWidgetTransferSource(document, baseline.config, tree, selector)
				if err != nil {
					continue
				}
				field.OptionSources = make(map[string][]int)
				field.OptionShared = make(map[string]int)
				field.OptionStart = make(map[string]bool)
				proven := false
				targets, cached := transferTargets[selector.page]
				if !cached {
					options := configEditWidgetTransferTargets(baseline.config, selector.page)
					if scope.kind == "page" {
						options = configEditScopedWidgetTransferTargets(baseline.config, selector.page)
					}
					for _, target := range options {
						// The aggregate availability probe retains column-only
						// discovery. The page scope owns the full menu.
						if scope.kind == "" && !target.column {
							continue
						}
						anchor, err := target.insertionPlan(document, tree, [][]string{{"type: clock"}}, false, false)
						if err == nil {
							targets = append(targets, transferOption{target, anchor.token, false, anchor.listIndex == 0})
							if scope.kind != "" && anchor.listIndex > 0 {
								first, err := target.insertionPlan(document, tree, [][]string{{"type: clock"}}, false, true)
								if err == nil {
									targets = append(targets, transferOption{target, first.token, true, true})
								}
							}
						}
					}
					transferTargets[selector.page] = targets
				}
				for _, target := range targets {
					if selector.structure == configEditMoveWidgetRange && target.page != selector.page {
						continue
					}
					if transferProbes == configEditorMaxSelectors {
						scan.SelectorLimit = true
						break
					}
					transferProbes++
					if target.verifyInsert(source, target.token) != nil {
						continue
					}
					sources := []int{target.token.occurrence}
					if !source.duplicate && source.token.occurrence != target.token.occurrence {
						sources = append(sources, source.token.occurrence)
						slices.Sort(sources)
					}
					proven = true
					if !sourcesEligible(sources) {
						continue
					}
					token = source.token
					if source.duplicate {
						token = target.token
					}
					shared := configEditWidgetTransferDashboards(baseline.config, selector.page, target.page)
					option := target.label
					if target.beginning {
						option += configEditTransferBeginning
					}
					if selector.structure != configEditMoveWidgetRange {
						field.Options = append(field.Options, option)
						field.OptionSources[option], field.OptionShared[option] = sources, shared
						if target.start {
							field.OptionStart[option] = true
						}
						continue
					}
					probe := selector
					probe.allowShared = true // Apply still requires explicit confirmation.
					remaining := len(source.sequence.Content) - source.location[len(source.location)-1].index
					for count := 2; count <= min(configEditWidgetRangeLimit, remaining); count++ {
						if rangeTransferProbes == configEditorMaxSelectors/8 {
							scan.SelectorLimit = true
							break
						}
						rangeTransferProbes++
						if _, err := planConfigEditWidgetRangeTransfer(document, baseline.config, tree, probe, target.configEditWidgetTransferTarget, count, target.beginning); err != nil {
							break
						}
						label := strconv.Itoa(count) + " | " + option
						field.Options = append(field.Options, label)
						field.OptionSources[label], field.OptionShared[label] = sources, shared
						if target.start {
							field.OptionStart[label] = true
						}
					}
				}
				if len(field.Options) == 0 {
					if proven {
						scan.sourceProven++
					}
					continue
				}
				field.Kind, field.Value = "move-column", ""
				selector.widgetTransferOptions = slices.Clone(field.Options)
			} else {
				plan, err := planConfigEditSequence(document, baseline.config, tree, selector, nil)
				if err != nil {
					continue
				}
				token, field.Kind, field.Value = plan.token, "action", false
				field.Sources = planSources(plan)
				field.PreservesIncludes = plan.removesIncludes || slices.ContainsFunc(plan.extra, func(part configEditSequencePlan) bool { return part.removesIncludes })
				field.CreateInclude = configEditCreationIncludeAction(selector.structure) && len(field.Sources) == 1
				if len(field.Sources) == 0 {
					continue
				}
				if selector.structure == configEditAdd || selector.structure == configEditAppendWidget {
					field.Kind, field.Value = "add-widget", ""
					field.Options = configEditWidgetTypes(baseline.config, selector)
					field.Catalog = "widget"
					if configEditMicroDestination(baseline.config, selector) {
						field.Catalog = "micro"
					}
				} else if selector.structure == configEditAddItem {
					field.Kind, field.Value = "add-item", ""
				}
				switch selector.structure {
				case configEditMountpointAdd, configEditMountpointRekey:
					_, item, _ := selector.widgetLocation(baseline.config)
					server, ok := configEditMountpointServer(item, selector.parts)
					if !ok {
						continue
					}
					field.Options = configEditMountpointChoices(configEditLiteralMountpointProfiles(document, baseline.config, tree), server)
					field.Kind, field.Value = "move-column", ""
				case configEditAddNamedEntry:
					if configEditWidgetDefaultsPath(selector, selector.parts) {
						field.Kind, field.Value, field.Catalog = "add-widget", "", configEditWidgetDefaultsCatalog
						field.Options = configEditWidgetDefaultChoices(baseline.config)
						if len(field.Options) == 0 {
							continue
						}
						break
					}
					field.CreationFields = configEditNamedSettingsCreationFields(baseline.config, selector)
					if len(field.CreationFields) == 0 {
						continue
					}
					field.Kind, field.Value, field.Options = "add-widget", "", []string{"item"}
				case configEditAppendCollection:
					_, list := configEditCollectionDestination(baseline.config, tree, selector)
					if !list.IsValid() {
						continue
					}
					if item, scalar := configEditScalarItemField(list.Type().Elem()); scalar {
						field.CreationFields = []configEditorCreationField{item}
					} else {
						field.CreationFields = configEditCreationFields(reflect.New(list.Type().Elem()))
					}
					if len(field.CreationFields) == 0 {
						continue
					}
					field.Kind, field.Value, field.Options = "add-widget", "", []string{"item"}
				case configEditChangePageRoute:
					field.Kind, field.Value, field.Options = "add-widget", "", []string{"item"}
					field.CreationFields = []configEditorCreationField{{Name: "slug", Kind: "page-route", Required: true}}
					field.AccessRuleMigration = selector.privilege == configEditorAccessRoutePrivilege
				case configEditCreatePage, configEditCopyPage, configEditCreateDashboard, configEditRenamePage,
					configEditRenameDashboard:
					field.Kind, field.Value, field.Options = "add-widget", "", []string{"item"}
					field.CreationFields = []configEditorCreationField{{Name: "name", Kind: "text", Required: true}}
				case configEditAddColumn, configEditInsertColumnBefore, configEditInsertColumnAfter:
					field.Kind, field.Value = "move-column", ""
					field.Options = configEditColumnChoices(&baseline.config.Pages[selector.page])
				case configEditAttachPage:
					field.Kind, field.Value = "move-column", ""
					members, _ := baseline.config.Dashboards.Get(selector.dashboard)
					for i := range baseline.config.Pages {
						if !slices.Contains(members, baseline.config.Pages[i].Slug) {
							field.Options = append(field.Options, strconv.Itoa(i))
						}
					}
				}
			}
		} else {
			property, err := describeConfigEdit(document, baseline, tree, selector)
			if err != nil {
				continue
			}
			token, field.Kind, field.Value, field.Options = property.token, property.scalar.kind, property.scalar.value, property.scalar.options
			field.Group, field.Help = property.scalar.group, property.scalar.help
			field.State, field.CanReset = "configured", property.removal.occurrence != 0
			if property.node == nil {
				field.State = "default"
				if selector.scope == "" && selector.region == "" && len(selector.parts) > 0 && selector.parts[0].key == "theme" {
					field.Value = nil
				}
			}
			if selector.stylesheetProfile() {
				if len(stylesheetOptions) == 0 && !field.CanReset {
					continue
				}
				configEditorStylesheetProfileField(baseline.config, &field, stylesheetOptions)
			}
		}
		if field.CreateInclude {
			source := document.parsed.inspector.editFiles[token.occurrence]
			field.CreateInclude = configEditIncludeCreationAllowed(baseline.config, source.path)
		}
		scan.sourceProven++
		if len(field.OptionSources) == 0 {
			if len(field.Sources) == 0 {
				field.Sources = []int{token.occurrence}
			}
			if !sourcesEligible(field.Sources) {
				continue
			}
		}
		if len(fields) == configEditorMaxFields {
			scan.FieldLimit = true
			break
		}
		field.Shared = selector.dashboardCount(baseline.config)
		fields = append(fields, describedConfigEditorField{selector, token.occurrence, field})
	}
	return document, fields, scan, http.StatusOK
}

func configEditorDashboardOrderSelectors(active *application, limit int, scope configEditorScope) []configEditSelector {
	if limit <= 0 {
		return nil
	}
	pageIndex := make(map[*page]int, len(active.Config.Pages))
	for i := range active.Config.Pages {
		pageIndex[&active.Config.Pages[i]] = i
	}
	var result []configEditSelector
	if len(active.dashboards) == 0 && scope.includesDashboard(0) && len(active.Config.Pages) <= configEditMaxImplicitPages {
		for i := range active.Config.Pages {
			if scope.includesPage(i) {
				result = append(result, configEditSelector{page: i, dashboard: "Default", dashboardID: 0, property: configEditCreateDashboard, structure: configEditCreateDashboard})
				if len(result) == limit || scope.kind == "" {
					break
				}
			}
		}
		return result
	}
	for index, dashboard := range active.dashboards {
		if !scope.includesDashboard(index) {
			continue
		}
		if _, ok := active.Config.Dashboards.Get(dashboard.Name); !ok {
			continue
		}
		for _, action := range []string{configEditAttachPage, configEditRemoveDashboard, configEditRenameDashboard,
			configEditDashboardUp, configEditDashboardDown} {
			if dashboard.Name == "Default" && (action == configEditAttachPage || action == configEditRemoveDashboard) {
				continue
			}
			result = append(result, configEditSelector{scope: configEditDashboardScope, dashboard: dashboard.Name, dashboardID: index,
				property: action, structure: action})
			if len(result) == limit {
				return result
			}
		}
		for _, page := range dashboard.Pages {
			id, ok := pageIndex[page]
			if !ok {
				continue
			}
			// The dashboard's membership list is editable from its Settings.
			// Include only these three structural selectors for other pages,
			// not their properties, widgets or page-definition operations.
			actions := []string{configEditPageUp, configEditPageDown, configEditDetachPage}
			if scope.includesPage(id) {
				actions = append(actions, configEditCreatePage, configEditCopyPage, configEditCreateDashboard)
			}
			for _, action := range actions {
				result = append(result, configEditSelector{page: id, dashboard: dashboard.Name,
					dashboardID: index, property: action, structure: action})
				if len(result) == limit {
					return result
				}
			}
		}
	}
	return result
}

func configEditorSelectors(configuration *config, dashboardSelectors []configEditSelector) []configEditSelector {
	return configEditorSelectorsForScope(configuration, dashboardSelectors, configEditorScope{})
}

func configEditorSelectorsForScope(configuration *config, dashboardSelectors []configEditSelector, scope configEditorScope) []configEditSelector {
	var selectors []configEditSelector
	appendFields := func(selector configEditSelector, owner reflect.Value, include func([]configEditStep) bool) {
		collectionScope := selector.region != "" && len(selector.widgets) > 0 ||
			selector.scope == configEditorGlobalScope && len(selector.parts) > 0 && selector.parts[0].key == "decorations"
		visitItem := func(parts []configEditStep, itemType reflect.Type) bool {
			if !collectionScope {
				return true
			}
			actions := []string{configEditMoveUp, configEditMoveDown, configEditDuplicateItem, configEditRemoveItem}
			if _, scalar := configEditScalarItemField(itemType); !scalar && configEditorValueType(itemType).Kind() != reflect.Struct {
				return true
			}
			if itemType == reflect.TypeFor[string]() {
				actions = append(actions, configEditAddItem)
			}
			for _, action := range actions {
				if len(selectors) >= configEditorSelectorProbeLimit {
					return false
				}
				item := selector
				item.collection, item.parts = true, parts
				item.structure, item.property = action, action
				selectors = append(selectors, item)
			}
			return true
		}
		visitCollection := func(parts []configEditStep, itemType reflect.Type) bool {
			if len(selectors) >= configEditorSelectorProbeLimit {
				return false
			}
			_, scalar := configEditScalarItemField(itemType)
			if collectionScope && (scalar || itemType.Kind() == reflect.Struct) {
				collection := selector
				collection.parts = parts
				collection.property, collection.structure = configEditAppendCollection, configEditAppendCollection
				selectors = append(selectors, collection)
				if scalar && len(selectors) < configEditorSelectorProbeLimit {
					collection.property, collection.structure = configEditResetCollection, configEditResetCollection
					selectors = append(selectors, collection)
				}
			}
			return true
		}
		visitNamed := func(parts []configEditStep, _ reflect.Type) bool {
			if include != nil && !include(parts) {
				return true
			}
			named := selector
			named.parts = parts
			selectors = append(selectors, configEditNamedSettingsSelectors(configuration, named, configEditorSelectorProbeLimit-len(selectors))...)
			return len(selectors) < configEditorSelectorProbeLimit
		}
		visitConfigEditorScalars(owner, selector.parts, func(parts []configEditStep, property string) bool {
			if len(selectors) == configEditorSelectorProbeLimit {
				return false
			}
			if include != nil && !include(parts) {
				return true
			}
			if selector.scope == configEditorGlobalScope && len(parts) > 0 && parts[0].key == "widget-defaults" {
				if !configEditorDefaultFieldAllowed(parts[1:], property) {
					return true
				}
				if len(parts) == 3 {
					if _, configured := configuration.WidgetDefaults.Types[parts[2].key]; !configured {
						return true
					}
				}
			}
			selector.property, selector.parts = property, parts
			selectors = append(selectors, selector)
			return true
		}, visitItem, visitCollection, visitNamed)
	}
	appendDestination := func(selector configEditSelector) {
		if len(selectors) >= configEditorSelectorProbeLimit {
			return
		}
		selector.structure, selector.property = configEditAppendWidget, configEditAppendWidget
		selectors = append(selectors, selector)
	}
	var visit func(configEditSelector, widgets, bool)
	visit = func(selector configEditSelector, list widgets, destination bool) {
		if len(selector.widgets) >= configInspectorMaxDepth || len(selectors) >= configEditorSelectorProbeLimit {
			return
		}
		if destination {
			appendDestination(selector)
		}
		for i, widget := range list {
			if len(selectors) >= configEditorSelectorProbeLimit {
				return
			}
			child := selector
			child.widgets = append(append([]int(nil), selector.widgets...), i)
			appendFields(child, reflect.ValueOf(widget), nil)
			if scope.profiles {
				profiles := configuration.Server.ConfigInspector.Editor.MountpointProfiles
				selectors = append(selectors, configEditMountpointSelectors(profiles, child, widget, configEditorSelectorProbeLimit-len(selectors))...)
			}
			actions := []string{configEditMoveUp, configEditMoveDown, configEditDuplicate, configEditRemove, configEditAdd}
			if scope.kind != "" {
				actions = append(actions, configEditExtractInclude, configEditAttachInclude, configEditInlineInclude)
				if child.scope == "" && widget.GetType() == "group" {
					actions = append(actions, configEditUngroup)
				}
			}
			for _, action := range actions {
				if len(selectors) >= configEditorSelectorProbeLimit {
					break
				}
				structure := child
				structure.property, structure.structure = action, action
				selectors = append(selectors, structure)
			}
			var templates []string
			switch widget.GetType() {
			case "html":
				templates = []string{"source"}
			case "custom-api":
				templates = []string{"template", "expanded-template"}
			}
			if scope.kind == "" {
				templates = nil
			}
			for _, template := range templates {
				for _, action := range []string{configEditExtractInclude, configEditAttachInclude, configEditInlineInclude, configEditTemplate} {
					if len(selectors) >= configEditorSelectorProbeLimit {
						break
					}
					structure := child
					structure.property, structure.structure = action, action
					structure.parts = []configEditStep{{key: template}}
					selectors = append(selectors, structure)
				}
			}
			if _, micro := widget.(microWidget); child.scope == "" && !micro {
				actions := []string{configEditMoveColumn, configEditDuplicateTo}
				if i+1 < len(list) {
					actions = append(actions, configEditMoveWidgetRange)
				}
				if scope.kind == "" {
					actions = nil
					if child.region == "widgets" && len(child.widgets) == 1 && len(configuration.Pages[child.page].Columns) > 1 {
						actions = []string{configEditMoveColumn}
					}
				}
				for _, action := range actions {
					if len(selectors) >= configEditorSelectorProbeLimit {
						break
					}
					transfer := child
					transfer.property, transfer.structure = action, action
					selectors = append(selectors, transfer)
				}
			}
			if container, ok := widget.(widgetContainer); ok {
				visit(child, container.childWidgets(), true)
			}
		}
	}
	left := configEditSelector{scope: configEditorFooterScope, region: "left"}
	right := configEditSelector{scope: configEditorFooterScope, region: "right"}
	// Reserve both footer destinations and the direct settings of every page
	// before enumerating nested theme/default settings. Absent-parent support
	// can expose many additional fields per page, even with no configured theme.
	// Keep the existing global bounds; do not let an early page's optional
	// subtrees or a long footer list hide basic navigation/layout controls.
	if scope.includesGlobal() {
		appendDestination(left)
		appendDestination(right)
	}
	for pageIndex := range configuration.Pages {
		if !scope.includesPage(pageIndex) {
			continue
		}
		if len(selectors) >= configEditorSelectorProbeLimit {
			break
		}
		appendFields(configEditSelector{page: pageIndex}, reflect.ValueOf(&configuration.Pages[pageIndex]),
			func(parts []configEditStep) bool { return len(parts) == 0 })
	}
	root := reflect.ValueOf(configuration).Elem()
	for _, key := range slices.Sorted(maps.Keys(configEditorFields()(root.Type()))) {
		if scope.includesGlobal() && configEditorGlobalProperty(key) {
			field := configEditorFields()(root.Type())[key]
			if key == "footer-micro-widgets" {
				// Footer widgets have their own region coordinates; expose only
				// the container setting in the global scalar scope.
				if len(selectors) < configEditorSelectorProbeLimit {
					selectors = append(selectors, configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: key}}, property: "max-per-side"})
				}
				continue
			}
			appendFields(configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: key}}}, root.FieldByIndex(field.index), nil)
			if key == "widget-defaults" {
				selector := configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: key}, {key: "types"}}}
				selectors = append(selectors, configEditNamedSettingsSelectors(configuration, selector, configEditorSelectorProbeLimit-len(selectors))...)
			}
		}
	}
	for pageIndex := range configuration.Pages {
		if !scope.includesPage(pageIndex) {
			continue
		}
		if len(selectors) >= configEditorSelectorProbeLimit {
			break
		}
		page := &configuration.Pages[pageIndex]
		actions := []string{configEditRemovePage, configEditRenamePage, configEditChangePageRoute, configEditAddColumn}
		if scope.kind != "" {
			actions = append(actions, configEditExtractInclude, configEditAttachInclude, configEditInlineInclude)
		}
		if len(configuration.Dashboards.keys) == 0 {
			actions = append(actions, configEditCreatePage, configEditCopyPage, configEditPageUp, configEditPageDown)
		}
		for _, action := range actions {
			if len(selectors) == configEditorSelectorProbeLimit {
				break
			}
			scope := configEditDefinition
			if action == configEditAddColumn {
				scope = ""
			}
			selectors = append(selectors, configEditSelector{page: pageIndex, scope: scope, property: action, structure: action})
		}
		for columnIndex := range page.Columns {
			for _, action := range []string{configEditRemoveColumn, configEditColumnLeft, configEditColumnRight,
				configEditInsertColumnBefore, configEditInsertColumnAfter} {
				if len(selectors) == configEditorSelectorProbeLimit {
					break
				}
				selectors = append(selectors, configEditSelector{page: pageIndex, column: columnIndex, scope: configEditorColumnScope,
					property: action, structure: action})
			}
			appendFields(configEditSelector{page: pageIndex, column: columnIndex, scope: configEditorColumnScope}, reflect.ValueOf(&page.Columns[columnIndex]), nil)
		}
	}
	remaining := configEditorSelectorProbeLimit - len(selectors)
	selectors = append(selectors, dashboardSelectors[:min(len(dashboardSelectors), remaining)]...)
	// Nested page settings still use the same scanner and source proofs. They
	// are enumerated once, after the bounded high-priority pass above.
	for pageIndex := range configuration.Pages {
		if !scope.includesPage(pageIndex) {
			continue
		}
		if len(selectors) >= configEditorSelectorProbeLimit {
			break
		}
		appendFields(configEditSelector{page: pageIndex}, reflect.ValueOf(&configuration.Pages[pageIndex]),
			func(parts []configEditStep) bool { return len(parts) != 0 })
		if len(selectors) < configEditorSelectorProbeLimit {
			selectors = append(selectors, configEditSelector{page: pageIndex, parts: []configEditStep{{key: "theme"}},
				property: configEditRemovePageTheme, structure: configEditRemovePageTheme})
		}
	}
	if scope.includesGlobal() {
		visit(left, configuration.FooterMicroWidgets.Left.asWidgets(), false)
		visit(right, configuration.FooterMicroWidgets.Right.asWidgets(), false)
	}
	for pageIndex := range configuration.Pages {
		if !scope.includesPage(pageIndex) {
			continue
		}
		if len(selectors) >= configEditorSelectorProbeLimit {
			break
		}
		page := &configuration.Pages[pageIndex]
		visit(configEditSelector{page: pageIndex, region: "head-widgets"}, page.HeadWidgets, true)
		for columnIndex := range page.Columns {
			visit(configEditSelector{page: pageIndex, region: "widgets", column: columnIndex}, page.Columns[columnIndex].Widgets, true)
		}
		visit(configEditSelector{page: pageIndex, region: "bottom-widgets"}, page.BottomWidgets, true)
	}
	return selectors
}
