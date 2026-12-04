package glance

import (
	"errors"
	"fmt"
	"html/template"
	"time"
)

var clockWidgetTemplate = mustParseTemplate("clock.html", "widget-base.html")

type clockWidget struct {
	widgetBase `yaml:",inline"`
	cachedHTML template.HTML `yaml:"-"`
	HourFormat string        `yaml:"hour-format" config-choices:"12h,24h" config-choice-default:"24h"`
	Timezones  []struct {
		Timezone string `yaml:"timezone" editor-semantic:"timezone" editor-required:"true"`
		Label    string `yaml:"label"`
	} `yaml:"timezones"`
}

func (widget *clockWidget) initialize() error {
	widget.withTitle("Clock").withError(nil)

	if widget.HourFormat == "" {
		widget.HourFormat = "24h"
	} else if !configChoiceAllowed(widget, "hour-format", widget.HourFormat) {
		return errors.New("hour-format must be either 12h or 24h")
	}

	for t := range widget.Timezones {
		if widget.Timezones[t].Timezone == "" {
			return errors.New("missing timezone value")
		}

		if _, err := time.LoadLocation(widget.Timezones[t].Timezone); err != nil {
			return fmt.Errorf("invalid timezone '%s': %w", widget.Timezones[t].Timezone, err)
		}
	}

	widget.cacheStaticTemplate(widget, clockWidgetTemplate, &widget.cachedHTML)

	return nil
}

func (widget *clockWidget) Render() template.HTML {
	return widget.renderCachedTemplate()
}
