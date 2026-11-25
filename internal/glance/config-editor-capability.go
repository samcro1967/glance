package glance

import (
	"crypto/rand"
	"net/http"
	"os"
	"path/filepath"
	"time"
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
	document, fields, sourceProven, code := editor.describeFields(active, state)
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
	context.view.SourceProven = sourceProven
	groups := make(map[int]string)
	for _, described := range fields {
		group := groups[described.occurrence]
		if group == "" {
			group = rand.Text()
			groups[described.occurrence] = group
		}
		field := described.field
		field.Handle, field.File = rand.Text(), group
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

func (editor *configEditor) describeFields(active *application, state *configInspectorState) (*configEditDocument, []describedConfigEditorField, int, int) {
	document, err := readConfigEditDocument(editor.path)
	if err != nil || state.digest != configEditorSourceDigest(document.parsed) {
		return nil, nil, 0, http.StatusConflict
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		return nil, nil, 0, http.StatusConflict
	}
	baseline, err := inputs.compile("", nil)
	if err != nil {
		return nil, nil, 0, http.StatusUnprocessableEntity
	}
	tree, err := configEditSyntaxTree(baseline.expanded.Contents)
	if err != nil || configEditSemanticDigest(tree) != active.Config.editSemanticDigest {
		return nil, nil, 0, http.StatusConflict
	}
	var fields []describedConfigEditorField
	sourceProven := 0
	writable := make(map[int]bool)
	root := filepath.Dir(inputs.root.path)
	for _, selector := range configEditorSelectors(baseline.config) {
		token, _, value, field, err := describeConfigEdit(document, baseline, tree, selector)
		if err != nil {
			continue
		}
		sourceProven++
		eligible, checked := writable[token.occurrence]
		if !checked {
			eligible = configEditorWritableFile(root, document.parsed.inspector.editFiles[token.occurrence])
			writable[token.occurrence] = eligible
		}
		if !eligible {
			continue
		}
		var options []string
		if field == "width" {
			options = configEditPageWidths[:]
		}
		fields = append(fields, describedConfigEditorField{selector, token.occurrence, configEditorField{
			Page: selector.page, Column: selector.column, Region: selector.region, Widgets: selector.widgets,
			Property: field, Value: value, Options: options,
		}})
	}
	return document, fields, sourceProven, http.StatusOK
}

func configEditorSelectors(configuration *config) []configEditSelector {
	var selectors []configEditSelector
	var visit func(configEditSelector, widgets)
	visit = func(selector configEditSelector, list widgets) {
		if len(selector.widgets) >= configInspectorMaxDepth {
			return
		}
		for i, widget := range list {
			if len(selectors) >= configInspectorMaxNodes {
				return
			}
			child := selector
			child.widgets = append(append([]int(nil), selector.widgets...), i)
			switch widget := widget.(type) {
			case *clockWidget:
				selectors = append(selectors, child)
			case *groupWidget, *stackWidget, *splitColumnWidget:
				visit(child, widget.(widgetContainer).childWidgets())
			}
		}
	}
	for pageIndex := range configuration.Pages {
		if len(selectors) >= configInspectorMaxNodes {
			break
		}
		page := &configuration.Pages[pageIndex]
		selectors = append(selectors, configEditSelector{page: pageIndex}, configEditSelector{page: pageIndex, property: "width"})
		visit(configEditSelector{page: pageIndex, region: "head-widgets"}, page.HeadWidgets)
		for columnIndex := range page.Columns {
			visit(configEditSelector{page: pageIndex, region: "widgets", column: columnIndex}, page.Columns[columnIndex].Widgets)
		}
		visit(configEditSelector{page: pageIndex, region: "bottom-widgets"}, page.BottomWidgets)
	}
	return selectors
}
