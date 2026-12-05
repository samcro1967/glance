package glance

import (
	"context"
	"fmt"
	"html/template"
	"os"
	"strings"
	"time"

	"github.com/yuin/goldmark"
)

var markdownWidgetTemplate = mustParseTemplate("markdown.html", "widget-base.html")

type markdownWidget struct {
	widgetBase  `yaml:",inline"`
	Source      string        `yaml:"source" editor-required:"true"`
	File        string        `yaml:"file"`
	FileProfile string        `yaml:"file-profile,omitempty" editor:"protected"`
	Content     template.HTML `yaml:"-"`
	markdown    goldmark.Markdown
}

func (widget *markdownWidget) initialize() error {
	widget.withTitle("")

	hasSource := strings.TrimSpace(widget.Source) != ""
	hasFile := strings.TrimSpace(widget.File) != ""

	if widget.FileProfile == "" && hasSource == hasFile {
		return fmt.Errorf("markdown widget must specify exactly one of source or file")
	}
	if widget.FileProfile != "" && (!configEditorNamedKey(widget.FileProfile) || hasSource || hasFile) {
		return fmt.Errorf("markdown file-profile must be a valid label and used by itself")
	}

	widget.markdown = newMarkdownRenderer()

	if hasSource {
		widget.withoutRefresh()
		content, err := renderMarkdown(widget.markdown, []byte(widget.Source))
		if err != nil {
			return err
		}

		widget.Content = content
		widget.ContentAvailable = true
		return nil
	}

	widget.withCacheDuration(5 * time.Minute)
	return nil
}

func (widget *markdownWidget) update(ctx context.Context) {
	select {
	case <-ctx.Done():
		widget.canContinueUpdateAfterHandlingErr(ctx.Err())
		return
	default:
	}

	var body []byte
	var err error
	if widget.FileProfile != "" {
		body, err = widget.Providers.readConfigFileProfile(ctx, "markdown", widget.FileProfile)
	} else {
		body, err = os.ReadFile(widget.File)
	}
	if err != nil {
		widget.canContinueUpdateAfterHandlingErr(fmt.Errorf("reading markdown file: %w", err))
		return
	}

	content, err := renderMarkdown(widget.markdown, body)
	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	widget.Content = content
}

func (widget *markdownWidget) Render() template.HTML {
	return widget.renderTemplate(widget, markdownWidgetTemplate)
}
