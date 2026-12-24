package glance

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The page layout contains only immutable configuration and widget identifiers.
// Rendering it must not wait on widget refreshes or full-page template execution.
func (a *application) handlePageLayoutRequest(w http.ResponseWriter, r *http.Request) {
	page := a.authorizePageContent(w, r)
	if page == nil {
		return
	}

	var response bytes.Buffer
	started := time.Now()
	err := pageContentTemplate.Execute(&response, templateData{
		Page:           page,
		PageLayoutOnly: true,
	})
	renderDiagnostics.recordPageTemplateExecution(time.Since(started), err)
	if err != nil {
		writeInternalServerError(w, "Failed to render page layout", err)
		return
	}

	setContentRenderTiming(w, started)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(response.Bytes())
}

// Resolve only top-level page widgets. Composite widgets render their children
// together, and the live-refresh index deliberately excludes some containers.
// Resolving through the authorized page also prevents access to widgets on
// other dashboards, including footer and nested-only widgets.
func topLevelPageWidget(page *page, id uint64) widget {
	for _, candidate := range page.HeadWidgets {
		if candidate.GetID() == id {
			return candidate
		}
	}
	for _, column := range page.Columns {
		for _, candidate := range column.Widgets {
			if candidate.GetID() == id {
				return candidate
			}
		}
	}
	for _, candidate := range page.BottomWidgets {
		if candidate.GetID() == id {
			return candidate
		}
	}
	return nil
}

func (a *application) handlePageWidgetContentRequest(w http.ResponseWriter, r *http.Request) {
	page := a.authorizePageContent(w, r)
	if page == nil {
		return
	}

	id, err := strconv.ParseUint(r.PathValue("widget"), 10, 64)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	candidate := topLevelPageWidget(page, id)
	if candidate == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	started := time.Now()
	content := renderWidget(candidate)
	setContentRenderTiming(w, started)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(content))
}

// List the render targets that can appear in this fragment. Status bars own
// compact child rendering; groups and other containers expose their nested
// widget roots. The normal SSE endpoint still independently authorizes IDs.
func pageWidgetRenderIDs(candidate widget) string {
	var ids []string
	var visit func(widget)
	visit = func(current widget) {
		ids = append(ids, strconv.FormatUint(current.GetID(), 10))
		if _, bar := current.(*statusBarWidget); bar {
			return
		}
		if container, ok := current.(widgetContainer); ok {
			for _, child := range container.childWidgets() {
				visit(child)
			}
		}
	}
	visit(candidate)
	return strings.Join(ids, " ")
}

// Measure generation separately from downstream body transfer time. This
// header contains only an elapsed duration, not widget data or identities.
func setContentRenderTiming(w http.ResponseWriter, started time.Time) {
	w.Header().Set("Server-Timing", fmt.Sprintf("render;dur=%.3f", float64(time.Since(started))/float64(time.Millisecond)))
}
