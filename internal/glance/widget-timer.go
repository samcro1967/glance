package glance

import (
	"errors"
	"html/template"
)

var timerWidgetTemplate = mustParseTemplate("timer.html", "widget-base.html")

type timerWidget struct {
	widgetBase `yaml:",inline"`
	cachedHTML template.HTML `yaml:"-"`
	TimerID    string        `yaml:"id"`
	HourFormat string        `yaml:"hour-format" config-choices:"12h,24h" config-choice-default:"12h"`
}

func (widget *timerWidget) initialize() error {
	widget.withTitle("Timers").withError(nil)

	if widget.HourFormat == "" {
		widget.HourFormat = "12h"
	} else if !configChoiceAllowed(widget, "hour-format", widget.HourFormat) {
		return errors.New("hour-format must be either 12h or 24h")
	}

	widget.cacheStaticTemplate(widget, timerWidgetTemplate, &widget.cachedHTML)
	return nil
}

func (widget *timerWidget) Render() template.HTML {
	return widget.renderCachedTemplate()
}
