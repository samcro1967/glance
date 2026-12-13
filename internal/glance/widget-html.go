package glance

import (
	"html/template"
)

type htmlWidget struct {
	widgetBase `yaml:",inline"`
	Source     template.HTML `yaml:"source"`
}

func (widget *htmlWidget) initialize() error {
	widget.withTitle("").withError(nil)
	widget.withoutRefresh()

	return nil
}

func (widget *htmlWidget) Render() template.HTML {
	return widget.Source
}
