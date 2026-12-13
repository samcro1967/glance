package glance

import (
	"html/template"

	"gopkg.in/yaml.v3"
)

var (
	bookmarksWidgetTemplate           = mustParseTemplate("bookmarks.html", "widget-base.html")
	bookmarksWidgetHorizontalTemplate = mustParseTemplate("bookmarks-horizontal.html", "widget-base.html")
	bookmarksWidgetGridTemplate       = mustParseTemplate("bookmarks-grid.html", "widget-base.html")
)

type bookmarkLink struct {
	Title        string          `yaml:"title" editor-semantic:"display-title"`
	URL          string          `yaml:"url" editor-semantic:"navigation-url" editor-required:"true"`
	Description  string          `yaml:"description"`
	Icon         customIconField `yaml:"icon"`
	SameTabRaw   *bool           `yaml:"same-tab"`
	SameTab      bool            `yaml:"-"`
	HideArrowRaw *bool           `yaml:"hide-arrow"`
	HideArrow    bool            `yaml:"-"`
	Target       string          `yaml:"target" editor-semantic:"browser-target" config-choices:"_blank,_self,_parent,_top"`
}

type bookmarkGroup struct {
	Title            string               `yaml:"title"`
	Color            *hslColorField       `yaml:"color"`
	SameTab          bool                 `yaml:"same-tab"`
	HideArrow        bool                 `yaml:"hide-arrow"`
	Target           string               `yaml:"target" editor-semantic:"browser-target" config-choices:"_blank,_self,_parent,_top"`
	Links            []bookmarkLink       `yaml:"links"`
	configuredFields yamlConfiguredFields `yaml:"-"`
}

func (group *bookmarkGroup) UnmarshalYAML(node *yaml.Node) error {
	type plain bookmarkGroup
	if err := node.Decode((*plain)(group)); err != nil {
		return err
	}

	group.configuredFields = yamlMappingFields(node)
	return nil
}

type bookmarksWidget struct {
	widgetBase `yaml:",inline"`
	cachedHTML template.HTML   `yaml:"-"`
	Style      string          `yaml:"style"`
	Groups     []bookmarkGroup `yaml:"groups"`
}

func (widget *bookmarksWidget) setProviders(providers *widgetProviders) {
	widget.widgetBase.setProviders(providers)
	if providers == nil {
		return
	}

	for groupIndex := range widget.Groups {
		for linkIndex := range widget.Groups[groupIndex].Links {
			widget.Groups[groupIndex].Links[linkIndex].Icon.resolveResourceProxy(providers.resourceProxyURL)
		}
	}
}

func (widget *bookmarksWidget) initialize() error {
	widget.withTitle("Bookmarks").withError(nil)

	for g := range widget.Groups {
		group := &widget.Groups[g]
		for l := range group.Links {
			link := &group.Links[l]
			if link.SameTabRaw == nil {
				link.SameTab = group.SameTab
			} else {
				link.SameTab = *link.SameTabRaw
			}

			if link.HideArrowRaw == nil {
				link.HideArrow = group.HideArrow
			} else {
				link.HideArrow = *link.HideArrowRaw
			}

			if link.Target == "" {
				if group.Target != "" {
					link.Target = group.Target
				} else {
					if link.SameTab {
						link.Target = ""
					} else {
						link.Target = "_blank"
					}
				}
			}
		}
	}

	template := bookmarksWidgetTemplate
	switch widget.Style {
	case "grid-cards":
		template = bookmarksWidgetGridTemplate
	case "horizontal":
		template = bookmarksWidgetHorizontalTemplate
	}

	widget.cacheStaticTemplate(widget, template, &widget.cachedHTML)

	return nil
}

func (widget *bookmarksWidget) Render() template.HTML {
	return widget.renderCachedTemplate()
}

func (widget *bookmarksWidget) setDefaultNewTab(value bool) {
	widget.widgetBase.setDefaultNewTab(value)
	for i := range widget.Groups {
		group := &widget.Groups[i]

		if group.configuredFields["same-tab"] {
			continue
		}

		group.SameTab = !value
	}
}
