package glance

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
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
	content := prioritizeWidgetImages(string(renderWidget(candidate)))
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

// Make image-heavy fragments compete less with the remaining dashboard HTML.
// Preserve the original markup byte-for-byte except for missing image hints;
// in particular, do not rewrite scripts, text, comments, URLs or explicit hints.
func prioritizeWidgetImages(markup string) string {
	if !strings.Contains(markup, "<") {
		return markup
	}
	tokens := html.NewTokenizer(strings.NewReader(markup))
	var output strings.Builder
	output.Grow(len(markup))
	for {
		kind := tokens.Next()
		raw := tokens.Raw()
		if kind == html.ErrorToken {
			if tokens.Err() != io.EOF {
				return markup
			}
			output.Write(raw)
			return output.String()
		}
		if (kind == html.StartTagToken || kind == html.SelfClosingTagToken) && len(raw) >= 4 && strings.EqualFold(string(raw[:4]), "<img") {
			// Token() may normalize the tokenizer's backing buffer in place.
			original := string(raw)
			token := tokens.Token()
			if token.Data == "img" {
				var hasLoading, hasPriority bool
				for _, attr := range token.Attr {
					switch attr.Key {
					case "loading":
						hasLoading = true
					case "fetchpriority":
						hasPriority = true
					}
				}
				output.WriteString(original[:4])
				if !hasLoading {
					output.WriteString(` loading="lazy"`)
				}
				if !hasPriority {
					output.WriteString(` fetchpriority="low"`)
				}
				output.WriteString(original[4:])
			} else {
				output.WriteString(original)
			}
			continue
		}
		output.Write(raw)
	}
}
