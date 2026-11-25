package glance

import (
	"crypto/rand"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"time"
)

const (
	configEditorMaxSelectors       = 12000
	configEditorMaxFields          = 4096
	configEditorSelectorProbeLimit = configEditorMaxSelectors + 1
)

func (editor *configEditor) capability(active *application, actor, session [32]byte, now time.Time) (int, any) {
	if !editor.ready(active) {
		return http.StatusServiceUnavailable, configEditorStatus{Outcome: "unavailable"}
	}
	state := active.configInspector.Load()
	if known := editor.contexts[actor]; known != nil && known.session == session &&
		known.revision == state.Revision && known.generation == state.RuntimeGeneration {
		return http.StatusOK, known.view
	}
	if _, exists := editor.contexts[actor]; !exists && len(editor.contexts) >= configEditorMaxContexts {
		return http.StatusTooManyRequests, configEditorStatus{Outcome: "busy"}
	}
	document, fields, enumeration, code := editor.describeFields(active, state)
	editor.rememberAvailability(state, len(fields), now)
	if code != http.StatusOK {
		outcome := "conflict"
		if code == http.StatusUnprocessableEntity {
			outcome = "rejected"
		}
		return code, configEditorStatus{Outcome: outcome}
	}
	context := &configEditorContext{
		session: session, generation: state.RuntimeGeneration, revision: state.Revision,
		files: make(map[int]os.FileInfo), handles: make(map[string]configEditSelector),
		view: configEditorCapability{
			Revision: rand.Text(), SnapshotRevision: state.Revision, CSRF: rand.Text(),
			Expires: now.Add(configEditorLifetime), Fields: make([]configEditorField, 0),
		},
	}
	for occurrence, file := range document.parsed.inspector.editFiles {
		context.files[occurrence] = file.info
	}
	context.view.SourceProven = enumeration.sourceProven
	context.view.Enumeration = enumeration.configEditorEnumeration
	groups := make(map[int]string)
	context.view.Creation = make(map[string][]configEditorCreationField)
	for _, described := range fields {
		group := groups[described.occurrence]
		if group == "" {
			group = rand.Text()
			groups[described.occurrence] = group
		}
		field := described.field
		field.Handle, field.File = rand.Text(), group
		if field.Catalog != "" {
			for _, choice := range field.Options {
				key := field.Catalog + ":" + choice
				if _, known := context.view.Creation[key]; !known {
					context.view.Creation[key] = configEditCreationFields(configEditWidgetOwner(choice, field.Catalog == "micro"))
				}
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
	selectors := configEditorSelectors(baseline.config, configEditorDashboardOrderSelectors(active, configEditorSelectorProbeLimit))
	scan.SelectorLimit = len(selectors) > configEditorMaxSelectors
	for _, selector := range selectors[:min(len(selectors), configEditorMaxSelectors)] {
		scan.SelectorsChecked++
		var token configEditToken
		field := configEditorField{Page: selector.page, Column: selector.column, Region: selector.region,
			Widgets: selector.widgets, Scope: selector.scope, Property: selector.propertyName()}
		if selector.dashboard != "" {
			field.Dashboard = &selector.dashboardID
		}
		if selector.structure != "" {
			if selector.structure == configEditMoveColumn {
				field.Options, token = configEditColumnMoveOptions(document, baseline.config, tree, selector)
				if len(field.Options) == 0 {
					continue
				}
				field.Kind, field.Value = "move-column", ""
			} else {
				plan, err := planConfigEditSequence(document, baseline.config, tree, selector, nil)
				if err != nil {
					continue
				}
				token, field.Kind, field.Value = plan.token, "action", false
				if selector.structure == configEditAdd || selector.structure == configEditAppendWidget {
					field.Kind, field.Value = "add-widget", ""
					field.Options = configEditWidgetTypes(baseline.config, selector)
					if selector.structure == configEditAppendWidget {
						field.Catalog = "widget"
						if configEditMicroDestination(baseline.config, selector) {
							field.Catalog = "micro"
						}
					}
				} else if selector.structure == configEditAddItem {
					field.Kind, field.Value = "add-item", ""
				}
				switch selector.structure {
				case configEditAppendCollection:
					_, list := configEditCollectionDestination(baseline.config, tree, selector)
					if !list.IsValid() {
						continue
					}
					field.CreationFields = configEditCreationFields(reflect.New(list.Type().Elem()))
					if len(field.CreationFields) == 0 {
						continue
					}
					field.Kind, field.Value, field.Options = "add-widget", "", []string{"item"}
				case configEditCreatePage, configEditCopyPage, configEditCreateDashboard, configEditRenamePage,
					configEditRenameDashboard, configEditCopyDashboard:
					field.Kind, field.Value, field.Options = "add-widget", "", []string{"item"}
					field.CreationFields = []configEditorCreationField{{Name: "name", Kind: "text", Required: true}}
				case configEditAddColumn:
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
			}
		}
		scan.sourceProven++
		eligible, checked := writable[token.occurrence]
		if !checked {
			eligible = configEditorWritableFile(root, document.parsed.inspector.editFiles[token.occurrence])
			writable[token.occurrence] = eligible
		}
		if !eligible {
			continue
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

func configEditorDashboardOrderSelectors(active *application, limit int) []configEditSelector {
	if limit <= 0 {
		return nil
	}
	pageIndex := make(map[*page]int, len(active.Config.Pages))
	for i := range active.Config.Pages {
		pageIndex[&active.Config.Pages[i]] = i
	}
	var result []configEditSelector
	for index, dashboard := range active.dashboards {
		if _, ok := active.Config.Dashboards.Get(dashboard.Name); !ok {
			continue
		}
		for _, action := range []string{configEditAttachPage, configEditRemoveDashboard, configEditRenameDashboard,
			configEditCopyDashboard, configEditDashboardUp, configEditDashboardDown} {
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
			for _, action := range []string{configEditPageUp, configEditPageDown, configEditDetachPage, configEditCreatePage,
				configEditCopyPage, configEditCreateDashboard} {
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
	var selectors []configEditSelector
	appendFields := func(selector configEditSelector, owner reflect.Value) {
		visitItem := func(parts []configEditStep, itemType reflect.Type) bool {
			if selector.region == "" || len(selector.widgets) == 0 {
				return true
			}
			actions := []string{configEditMoveUp, configEditMoveDown, configEditDuplicateItem, configEditRemoveItem}
			switch configEditorValueType(itemType).Kind() {
			case reflect.String:
				if itemType != reflect.TypeFor[string]() {
					return true
				}
				actions = append(actions, configEditAddItem)
			case reflect.Struct:
			default:
				return true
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
			if selector.region != "" && len(selector.widgets) > 0 && itemType.Kind() == reflect.Struct {
				collection := selector
				collection.parts = parts
				collection.property, collection.structure = configEditAppendCollection, configEditAppendCollection
				selectors = append(selectors, collection)
			}
			return true
		}
		visitConfigEditorScalars(owner, selector.parts, func(parts []configEditStep, property string) bool {
			if len(selectors) == configEditorSelectorProbeLimit {
				return false
			}
			selector.property, selector.parts = property, parts
			selectors = append(selectors, selector)
			return true
		}, visitItem, visitCollection)
	}
	root := reflect.ValueOf(configuration).Elem()
	for _, key := range slices.Sorted(maps.Keys(configEditorFields()(root.Type()))) {
		if configEditorGlobalProperty(key) {
			field := configEditorFields()(root.Type())[key]
			appendFields(configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: key}}}, root.FieldByIndex(field.index))
		}
	}
	var visit func(configEditSelector, widgets)
	visit = func(selector configEditSelector, list widgets) {
		if len(selector.widgets) >= configInspectorMaxDepth || len(selectors) >= configEditorSelectorProbeLimit {
			return
		}
		destination := selector
		destination.structure, destination.property = configEditAppendWidget, configEditAppendWidget
		selectors = append(selectors, destination)
		for i, widget := range list {
			if len(selectors) >= configEditorSelectorProbeLimit {
				return
			}
			child := selector
			child.widgets = append(append([]int(nil), selector.widgets...), i)
			appendFields(child, reflect.ValueOf(widget))
			for _, action := range []string{configEditMoveUp, configEditMoveDown, configEditDuplicate, configEditRemove, configEditAdd} {
				if len(selectors) >= configEditorSelectorProbeLimit {
					break
				}
				structure := child
				structure.property, structure.structure = action, action
				selectors = append(selectors, structure)
			}
			if len(selectors) < configEditorSelectorProbeLimit && child.scope == "" && child.region == "widgets" &&
				len(child.widgets) == 1 && len(configuration.Pages[child.page].Columns) > 1 {
				move := child
				move.property, move.structure = configEditMoveColumn, configEditMoveColumn
				selectors = append(selectors, move)
			}
			if container, ok := widget.(widgetContainer); ok {
				visit(child, container.childWidgets())
			}
		}
	}
	visit(configEditSelector{scope: configEditorFooterScope, region: "left"}, configuration.FooterMicroWidgets.Left.asWidgets())
	visit(configEditSelector{scope: configEditorFooterScope, region: "right"}, configuration.FooterMicroWidgets.Right.asWidgets())
	// Reserve early slots for footer, global and page/column settings so
	// dense early pages do not crowd out every later page.
	for pageIndex := range configuration.Pages {
		if len(selectors) >= configEditorSelectorProbeLimit {
			break
		}
		page := &configuration.Pages[pageIndex]
		appendFields(configEditSelector{page: pageIndex}, reflect.ValueOf(page))
		actions := []string{configEditRemovePage, configEditRenamePage, configEditAddColumn}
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
			for _, action := range []string{configEditRemoveColumn, configEditColumnLeft, configEditColumnRight} {
				if len(selectors) == configEditorSelectorProbeLimit {
					break
				}
				selectors = append(selectors, configEditSelector{page: pageIndex, column: columnIndex, scope: configEditorColumnScope,
					property: action, structure: action})
			}
			appendFields(configEditSelector{page: pageIndex, column: columnIndex, scope: configEditorColumnScope}, reflect.ValueOf(&page.Columns[columnIndex]))
		}
	}
	remaining := configEditorSelectorProbeLimit - len(selectors)
	selectors = append(selectors, dashboardSelectors[:min(len(dashboardSelectors), remaining)]...)
	for pageIndex := range configuration.Pages {
		if len(selectors) >= configEditorSelectorProbeLimit {
			break
		}
		page := &configuration.Pages[pageIndex]
		visit(configEditSelector{page: pageIndex, region: "head-widgets"}, page.HeadWidgets)
		for columnIndex := range page.Columns {
			visit(configEditSelector{page: pageIndex, region: "widgets", column: columnIndex}, page.Columns[columnIndex].Widgets)
		}
		visit(configEditSelector{page: pageIndex, region: "bottom-widgets"}, page.BottomWidgets)
	}
	return selectors
}
