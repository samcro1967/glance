package glance

import (
	"context"
	"fmt"
	"html/template"
	"slices"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	monitorWidgetTemplate         = mustParseTemplate("monitor.html", "widget-base.html")
	monitorWidgetCompactTemplate  = mustParseTemplate("monitor-compact.html", "widget-base.html")
	monitorWidgetGridTemplate     = mustParseTemplate("monitor-grid.html", "widget-base.html")
	monitorWidgetExpandedTemplate = mustParseTemplate("monitor-expanded.html")
)

type monitorSite struct {
	*SiteStatusRequest `yaml:",inline" editor-required:"url"`
	Status             *siteStatus          `yaml:"-"`
	URL                string               `yaml:"-"`
	ErrorURL           string               `yaml:"error-url" editor-semantic:"navigation-url"`
	Title              string               `yaml:"title"`
	Description        string               `yaml:"description"`
	Icon               customIconField      `yaml:"icon"`
	SameTab            bool                 `yaml:"same-tab"`
	StatusText         string               `yaml:"-"`
	StatusStyle        string               `yaml:"-"`
	AltStatusCodes     []int                `yaml:"alt-status-codes"`
	configuredFields   yamlConfiguredFields `yaml:"-"`
}

func (site *monitorSite) UnmarshalYAML(node *yaml.Node) error {
	type plain monitorSite
	if err := node.Decode((*plain)(site)); err != nil {
		return err
	}

	site.configuredFields = yamlMappingFields(node)
	return nil
}

type monitorWidget struct {
	widgetBase      `yaml:",inline"`
	searchTargets   searchTargetSnapshot
	Sites           []monitorSite `yaml:"sites"`
	Style           string        `yaml:"style"`
	ShowFailingOnly bool          `yaml:"show-failing-only"`
	HasFailing      bool          `yaml:"-"`
}

func (widget *monitorWidget) setProviders(providers *widgetProviders) {
	widget.widgetBase.setProviders(providers)
	if providers == nil {
		return
	}

	for index := range widget.Sites {
		widget.Sites[index].Icon.resolveResourceProxy(providers.resourceProxyURL)
	}
}

func (widget *monitorWidget) initialize() error {
	widget.withTitle("Monitor").withCacheDuration(5 * time.Minute)

	for i, site := range widget.Sites {
		if site.SiteStatusRequest == nil || (site.DefaultURL == "" && site.CheckURL == "") {
			return fmt.Errorf("site %d (%q): url or check-url is required", i+1, site.Title)
		}
	}

	widget.publishSearchTargets()
	return nil
}

func (widget *monitorWidget) update(ctx context.Context) {
	ctx = withWidgetResourceFreshness(ctx, &widget.widgetBase)
	requests := make([]*SiteStatusRequest, len(widget.Sites))

	for i := range widget.Sites {
		requests[i] = widget.Sites[i].SiteStatusRequest
	}

	statuses, err := fetchStatusForSites(ctx, requests)

	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	defer widget.publishSearchTargets()
	widget.HasFailing = false

	for i := range widget.Sites {
		site := &widget.Sites[i]
		status := &statuses[i]
		site.Status = status

		if !slices.Contains(site.AltStatusCodes, status.Code) && (status.Code >= 400 || status.Error != nil) {
			widget.HasFailing = true
		}

		if status.Error != nil && site.ErrorURL != "" {
			site.URL = site.ErrorURL
		} else if site.SiteStatusRequest != nil {
			site.URL = site.DefaultURL
		}

		if status.Error != nil {
			site.StatusText = "Error"
			site.StatusStyle = "error"
		} else {
			site.StatusText = statusCodeToText(status.Code, site.AltStatusCodes)
			site.StatusStyle = statusCodeToStyle(status.Code, site.AltStatusCodes)
		}
	}

	widget.Critical = widget.HasFailing
}

func (widget *monitorWidget) Render() template.HTML {
	switch widget.Style {
	case "compact":
		return widget.renderTemplate(widget, monitorWidgetCompactTemplate)
	case "grid-cards":
		return widget.renderTemplate(widget, monitorWidgetGridTemplate)
	default:
		return widget.renderTemplate(widget, monitorWidgetTemplate)
	}
}

func (widget *monitorWidget) RenderExpanded() template.HTML {
	return widget.renderTemplate(widget, monitorWidgetExpandedTemplate)
}

func statusCodeToText(status int, altStatusCodes []int) string {
	if status == 200 || slices.Contains(altStatusCodes, status) {
		return "OK"
	}
	if status == 404 {
		return "Not Found"
	}
	if status == 403 {
		return "Forbidden"
	}
	if status == 401 {
		return "Unauthorized"
	}
	if status >= 500 {
		return "Server Error"
	}
	if status >= 400 {
		return "Client Error"
	}

	return strconv.Itoa(status)
}

func statusCodeToStyle(status int, altStatusCodes []int) string {
	if status == 200 || slices.Contains(altStatusCodes, status) {
		return "ok"
	}

	return "error"
}

type SiteStatusRequest struct {
	DefaultURL    string            `yaml:"url" editor-semantic:"monitor-site-link" editor-help:"Change the browser link for a site whose health check uses a separately configured address."`
	CheckURL      string            `yaml:"check-url"`
	AllowInsecure bool              `yaml:"allow-insecure"`
	Timeout       durationField     `yaml:"timeout"`
	Headers       map[string]string `yaml:"headers"`
	BasicAuth     struct {
		Username string `yaml:"username"`
		Password string `yaml:"password"`
	} `yaml:"basic-auth"`
}

type siteStatus struct {
	Code         int
	TimedOut     bool
	ResponseTime time.Duration
	Error        error
}

func fetchStatusForSites(ctx context.Context, requests []*SiteStatusRequest) ([]siteStatus, error) {
	task := func(request *SiteStatusRequest) (siteStatus, error) {
		return fetchMonitorSiteResource(ctx, request)
	}

	job := newJob(task, requests).withWorkers(20).withContext(ctx)
	results, _, err := workerPoolDo(job)
	if err != nil {
		return nil, err
	}

	return results, nil
}

func (widget *monitorWidget) setDefaultTimeout(value durationField) {
	for i := range widget.Sites {
		if widget.Sites[i].SiteStatusRequest != nil && !widget.Sites[i].configuredFields["timeout"] {
			widget.Sites[i].Timeout = value
		}
	}
}

func (widget *monitorWidget) setDefaultAllowInsecure(value bool) {
	for i := range widget.Sites {
		if widget.Sites[i].SiteStatusRequest != nil && !widget.Sites[i].configuredFields["allow-insecure"] {
			widget.Sites[i].AllowInsecure = value
		}
	}
}

func (widget *monitorWidget) setDefaultHeaders(value map[string]string) {
	for i := range widget.Sites {
		site := &widget.Sites[i]
		if site.SiteStatusRequest == nil {
			continue
		}

		site.Headers = mergeStringMaps(value, site.Headers)
	}
}

func (widget *monitorWidget) setDefaultBasicAuth(value basicAuthDefaults) {
	for i := range widget.Sites {
		site := &widget.Sites[i]
		request := site.SiteStatusRequest

		if request == nil || site.configuredFields["basic-auth"] {
			continue
		}

		request.BasicAuth.Username = value.Username
		request.BasicAuth.Password = value.Password
	}
}

func (widget *monitorWidget) setDefaultNewTab(value bool) {
	widget.widgetBase.setDefaultNewTab(value)
	for i := range widget.Sites {
		site := &widget.Sites[i]

		if site.configuredFields["same-tab"] {
			continue
		}

		site.SameTab = !value
	}
}

func (widget *monitorWidget) MicroItems(open bool) []statusBarCompactItem {
	return monitorStatusBarCompactItems(widget, open)
}
