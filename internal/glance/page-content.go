package glance

import (
	"bytes"
	"net/http"
	"strconv"
)

// The page layout contains only immutable configuration and widget identifiers.
// Rendering it must not wait on widget refreshes or full-page template execution.
func (a *application) handlePageLayoutRequest(w http.ResponseWriter, r *http.Request) {
	page := a.authorizePageContent(w, r)
	if page == nil {
		return
	}

	var response bytes.Buffer
	if err := pageContentTemplate.Execute(&response, templateData{
		Page:           page,
		PageLayoutOnly: true,
	}); err != nil {
		writeInternalServerError(w, "Failed to render page layout", err)
		return
	}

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

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(renderWidget(candidate)))
}
