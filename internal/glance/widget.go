package glance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/robfig/cron/v3"
)

var widgetIDCounter atomic.Uint64

var widgetErrorFallbackTemplate = mustParseTemplate("widget-base.html")

func newWidget(widgetType string) (widget, error) {
	if widgetType == "" {
		return nil, errors.New("widget 'type' property is empty or not specified")
	}

	descriptor, ok := widgetRegistry[widgetType]
	if !ok {
		return nil, fmt.Errorf("unknown widget type: %s", widgetType)
	}

	w := descriptor.constructor()
	w.setID(widgetIDCounter.Add(1))

	if base, ok := widgetBaseOf(w); ok {
		_, base.ExpandedView = w.(expandedWidget)
		base.OpenLinksInNewTab = true
	}

	return w, nil
}

type widgets []widget

// invalidConfiguredWidget preserves the layout position of a widget whose
// YAML is structurally valid but whose widget-specific configuration cannot
// be decoded or initialized. The runtime renders the normal widget error
// presentation while valid sibling widgets continue to load.
type invalidConfiguredWidget struct {
	widgetBase
	configError error
}

func newInvalidConfiguredWidget(candidate widget, widgetType string, generatedLine int, err error) *invalidConfiguredWidget {
	invalid := &invalidConfiguredWidget{configError: err}
	invalid.Type = widgetType
	invalid.ContentAvailable = false
	invalid.Error = err
	invalid.configLine = generatedLine
	invalid.OpenLinksInNewTab = true

	if candidate != nil {
		if base, ok := widgetBaseOf(candidate); ok {
			// Copy only configuration/presentation state. widgetBase also owns
			// mutexes and runtime telemetry, which must never be copied.
			invalid.ID = base.ID
			invalid.Type = base.Type
			invalid.Title = base.Title
			invalid.Icon = base.Icon
			invalid.TitleURL = base.TitleURL
			invalid.HideHeader = base.HideHeader
			invalid.CSSClass = base.CSSClass
			invalid.OpenLinksInNewTab = base.OpenLinksInNewTab
			invalid.configuredFields = base.configuredFields
			invalid.EditorProviderPolicy = base.EditorProviderPolicy
			invalid.WIP = base.WIP
			invalid.ContentAvailable = false
			invalid.Error = err
			invalid.configLine = generatedLine
		}
	}

	if invalid.Type == "" {
		invalid.Type = "config-error"
	}
	if invalid.ID == 0 {
		invalid.ID = widgetIDCounter.Add(1)
	}

	return invalid
}

func (w *invalidConfiguredWidget) Render() template.HTML {
	return w.renderTemplate(w, widgetErrorFallbackTemplate)
}

func (w *invalidConfiguredWidget) initialize() error {
	return nil
}

func (w *invalidConfiguredWidget) requiresUpdate(*time.Time) bool {
	return false
}

func widgetConfigErrorLine(err error, fallback int) int {
	if err == nil {
		return fallback
	}

	if typeErr, ok := err.(*yaml.TypeError); ok {
		for _, message := range typeErr.Errors {
			if line, _, ok := parseYAMLLinePrefix(message); ok {
				return line
			}
		}
	}

	if line, _, ok := parseYAMLLinePrefix(err.Error()); ok {
		return line
	}

	return fallback
}

func (w *widgets) UnmarshalYAML(node *yaml.Node) error {
	var nodes []yaml.Node

	if err := node.Decode(&nodes); err != nil {
		return err
	}

	for _, node := range nodes {
		meta := struct {
			Type string `yaml:"type"`
		}{}

		if err := node.Decode(&meta); err != nil {
			*w = append(*w, newInvalidConfiguredWidget(nil, "", widgetConfigErrorLine(err, node.Line), err))
			continue
		}

		if meta.Type == retiredRedditType {
			*w = append(*w, newInvalidConfiguredWidget(nil, meta.Type, node.Line, errRetiredRedditWidget))
			continue
		}

		candidate, err := newWidget(meta.Type)
		if err != nil {
			*w = append(*w, newInvalidConfiguredWidget(nil, meta.Type, node.Line, err))
			continue
		}

		if err = node.Decode(candidate); err != nil {
			*w = append(*w, newInvalidConfiguredWidget(candidate, meta.Type, widgetConfigErrorLine(err, node.Line), err))
			continue
		}

		if base, ok := widgetBaseOf(candidate); ok {
			base.configuredFields = yamlMappingFields(&node)
			base.configLine = node.Line
			if err := base.configureEditorProviderPolicy(&node); err != nil {
				*w = append(*w, newInvalidConfiguredWidget(candidate, meta.Type, node.Line, err))
				continue
			}
		}

		*w = append(*w, candidate)
	}

	return nil
}

type yamlConfiguredFields map[string]bool

func yamlMappingFields(node *yaml.Node) yamlConfiguredFields {
	fields := make(yamlConfiguredFields)
	// Use the same effective keys as YAML decoding and property diagnostics.
	// Explicit false/zero values from aliases and merges still override defaults.
	for _, property := range configYAMLProperties(node, make(map[*yaml.Node]bool)) {
		fields[property.key.Value] = true
	}
	return fields
}

type expandedWidget interface {
	RenderExpanded() template.HTML
}

type widget interface {
	// These need to be exported because they get called in templates
	Render() template.HTML
	GetType() string
	GetID() uint64

	initialize() error
	requiresUpdate(*time.Time) bool
	setProviders(*widgetProviders)
	update(context.Context)
	setID(uint64)
	handleRequest(w http.ResponseWriter, r *http.Request)
	setHideHeader(bool)
	lockRefresh()
	tryLockRefresh() bool
	unlockRefresh()
}

func refreshWidgetIfNeeded(ctx context.Context, widget widget, now *time.Time) {
	widget.lockRefresh()
	defer widget.unlockRefresh()

	if !widget.requiresUpdate(now) {
		return
	}

	refreshWidget(ctx, widget, nil)
}

func refreshWidget(ctx context.Context, widget widget, schedulerNow *time.Time) bool {
	pageStatusChanged := false
	base, hasBase := widgetBaseOf(widget)
	if hasBase {
		captureWidgetPresentation(widget, base)
		if base.editorProviderNetwork != nil {
			ctx = context.WithValue(ctx, editorProviderContextKey{}, base.editorProviderNetwork)
		}
	}
	started := time.Now()

	if hasBase {
		base.refreshTelemetryMu.Lock()
		base.lastRefreshAttempt = started
		base.refreshStartedAt = started
		base.refreshAttempts++

		if schedulerNow != nil && !base.nextUpdate.IsZero() {
			lag := started.Sub(base.nextUpdate)
			if lag < 0 {
				lag = 0
			}
			base.lastSchedulerLag = lag
			if lag > base.maxSchedulerLag {
				base.maxSchedulerLag = lag
			}
		}
		base.refreshTelemetryMu.Unlock()
	}

	widget.update(ctx)

	if hasBase {
		if ctx.Err() == nil {
			base.initialRefreshCompleted = true
		}
		base.renderSnapshotMu.Lock()
		base.renderSnapshotCurrent = false
		base.renderSnapshotMu.Unlock()
		finished := time.Now()

		base.refreshTelemetryMu.Lock()
		base.lastRefreshDuration = finished.Sub(started)
		base.refreshStartedAt = time.Time{}

		if ctx.Err() == nil {
			degraded := base.Critical || base.refreshDegraded || base.Error != nil
			pageStatusChanged = base.pageDegraded != degraded
			base.pageDegraded = degraded
			if base.refreshDegraded {
				base.refreshFailures++
				base.lastRefreshFailure = finished
			} else {
				base.refreshSuccesses++
				base.lastRefreshSuccess = finished
			}
		}

		base.refreshTelemetryMu.Unlock()
	}
	return pageStatusChanged
}

func renderWidget(widget widget) template.HTML {
	base, hasBase := widgetBaseOf(widget)
	attribution := renderWidgetAttribution{
		ID:   widget.GetID(),
		Type: widget.GetType(),
	}
	if hasBase && !widget.tryLockRefresh() {
		base.renderSnapshotMu.RLock()
		snapshot := base.renderSnapshot
		hasSnapshot := base.renderSnapshotReady
		base.renderSnapshotMu.RUnlock()

		if hasSnapshot {
			renderDiagnostics.recordWidgetSnapshotHit()
			return snapshot
		}

		waitStarted := time.Now()
		widget.lockRefresh()
		renderDiagnostics.recordWidgetRefreshLockWait(time.Since(waitStarted), attribution)
	} else if !hasBase {
		widget.lockRefresh()
	}

	defer widget.unlockRefresh()

	if hasBase {
		attribution.Title = base.Title
	}
	renderStarted := time.Now()
	rendered := renderCommittedWidget(widget)
	renderDiagnostics.recordWidgetRender(time.Since(renderStarted), attribution)

	if hasBase {
		base.renderSnapshotMu.Lock()
		base.renderSnapshot = rendered
		base.renderSnapshotReady = true
		base.renderSnapshotCurrent = true
		base.snapshotLoading = base.IsLoading()
		base.renderSnapshotMu.Unlock()
	}

	return rendered
}

type cacheType int

const (
	cacheTypeInfinite cacheType = iota
	cacheTypeDuration
	cacheTypeCron
	cacheTypeOnTheHour
)

type widgetBase struct {
	ID                      uint64                 `yaml:"-"`
	Providers               *widgetProviders       `yaml:"-"`
	Type                    string                 `yaml:"type"`
	Title                   string                 `yaml:"title"`
	Icon                    customIconField        `yaml:"icon"`
	TitleURL                string                 `yaml:"title-url" editor-semantic:"navigation-url"`
	HideHeader              bool                   `yaml:"hide-header"`
	CSSClass                string                 `yaml:"css-class"`
	CustomCacheDuration     durationField          `yaml:"cache"`
	CustomCacheCron         string                 `yaml:"cache-cron" editor-semantic:"cache-schedule"`
	EditorProviderPolicy    string                 `yaml:"editor-provider-policy" editor:"protected"`
	editorProviderNetwork   *editorProviderNetwork `yaml:"-"`
	OpenLinksInNewTab       bool                   `yaml:"-"`
	ContentAvailable        bool                   `yaml:"-"`
	Critical                bool                   `yaml:"-"`
	configuredFields        yamlConfiguredFields   `yaml:"-"`
	configLine              int                    `yaml:"-"`
	WIP                     bool                   `yaml:"-"`
	ExpandedView            bool                   `yaml:"-"`
	Error                   error                  `yaml:"-"`
	Notice                  error                  `yaml:"-"`
	templateBuffer          bytes.Buffer           `yaml:"-"`
	cachedTemplateRenderer  func() template.HTML   `yaml:"-"`
	cachedTemplateHTML      *template.HTML         `yaml:"-"`
	cachedTemplateDirty     bool                   `yaml:"-"`
	cacheDuration           time.Duration          `yaml:"-"`
	cacheCronSchedule       cron.Schedule          `yaml:"-"`
	cacheType               cacheType              `yaml:"-"`
	nextUpdate              time.Time              `yaml:"-"`
	updateRetriedTimes      int                    `yaml:"-"`
	pageDegraded            bool                   `yaml:"-"`
	refreshDegraded         bool                   `yaml:"-"`
	refreshFailureClass     refreshFailureClass    `yaml:"-"`
	refreshFailureCount     int                    `yaml:"-"`
	lastRefreshError        string                 `yaml:"-"`
	lastRefreshAttempt      time.Time              `yaml:"-"`
	lastRefreshSuccess      time.Time              `yaml:"-"`
	lastRefreshFailure      time.Time              `yaml:"-"`
	lastRefreshDuration     time.Duration          `yaml:"-"`
	refreshStartedAt        time.Time              `yaml:"-"`
	refreshAttempts         uint64                 `yaml:"-"`
	refreshSuccesses        uint64                 `yaml:"-"`
	refreshFailures         uint64                 `yaml:"-"`
	refreshLockSkips        uint64                 `yaml:"-"`
	lastSchedulerLag        time.Duration          `yaml:"-"`
	maxSchedulerLag         time.Duration          `yaml:"-"`
	refreshTelemetryMu      sync.Mutex             `yaml:"-"`
	renderSnapshotMu        sync.RWMutex           `yaml:"-"`
	renderSnapshot          template.HTML          `yaml:"-"`
	snapshotLoading         bool                   `yaml:"-"`
	initialRefreshCompleted bool                   `yaml:"-"`
	renderSnapshotCurrent   bool                   `yaml:"-"`
	compactSnapshot         []statusBarCompactItem `yaml:"-"`
	expandedSnapshot        template.HTML          `yaml:"-"`
	renderSnapshotReady     bool                   `yaml:"-"`
	refreshMu               sync.Mutex             `yaml:"-"`
}

type widgetProviders struct {
	assetResolver    func(string) string
	resourceProxyURL func(string) (string, error)
	fileProfileRoot  string
	fileProfiles     map[string]configEditorFileProfile
}

func (w *widgetBase) requiresUpdate(now *time.Time) bool {
	if w.cacheType == cacheTypeInfinite {
		return false
	}

	nextUpdate := w.nextUpdateTime()
	if nextUpdate.IsZero() {
		return true
	}

	return now.After(nextUpdate)
}

func (w *widgetBase) nextUpdateTime() time.Time {
	w.refreshTelemetryMu.Lock()
	defer w.refreshTelemetryMu.Unlock()

	return w.nextUpdate
}

func (w *widgetBase) setNextUpdateTime(nextUpdate time.Time) {
	w.refreshTelemetryMu.Lock()
	w.nextUpdate = nextUpdate
	w.refreshTelemetryMu.Unlock()
}

func (w *widgetBase) lockRefresh() {
	w.refreshMu.Lock()
}

func (w *widgetBase) tryLockRefresh() bool {
	return w.refreshMu.TryLock()
}

func (w *widgetBase) unlockRefresh() {
	w.refreshMu.Unlock()
}

func (w *widgetBase) IsWIP() bool {
	return w.WIP
}

func (w *widgetBase) HasExpandedView() bool {
	return w.ExpandedView
}

func (w *widgetBase) update(ctx context.Context) {

}

func (w *widgetBase) GetID() uint64 {
	return w.ID
}

func (w *widgetBase) setID(id uint64) {
	w.ID = id
}

func (w *widgetBase) setHideHeader(value bool) {
	w.HideHeader = value
}

func (w *widgetBase) setDefaultNewTab(value bool) {
	w.OpenLinksInNewTab = value
}

func (widget *widgetBase) handleRequest(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}

func (w *widgetBase) GetType() string {
	return w.Type
}

func (w *widgetBase) getWidgetBase() *widgetBase {
	return w
}

func (w *widgetBase) setProviders(providers *widgetProviders) {
	w.Providers = providers
	w.cachedTemplateDirty = true
	if providers != nil {
		w.Icon.resolveResourceProxy(providers.resourceProxyURL)
	}
}

// Static widgets are initialized before their application providers exist.
// Defer rebinding their cached presentation until Render, after all child icons
// have been resolved too. This also handles compatible widget reuse on reload.
func (w *widgetBase) cacheStaticTemplate(data any, t *template.Template, output *template.HTML) {
	w.withoutRefresh()
	w.cachedTemplateRenderer = func() template.HTML { return w.renderTemplate(data, t) }
	w.cachedTemplateHTML = output
	*output = w.cachedTemplateRenderer()
	w.cachedTemplateDirty = false
}

func (w *widgetBase) renderCachedTemplate() template.HTML {
	if w.cachedTemplateHTML == nil {
		return ""
	}
	if w.cachedTemplateDirty && w.cachedTemplateRenderer != nil {
		*w.cachedTemplateHTML = w.cachedTemplateRenderer()
		w.cachedTemplateDirty = false
	}
	return *w.cachedTemplateHTML
}

func resolveBrowserImageURL(rawURL string, resolver func(string) (string, error)) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", nil
	}

	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.User != nil {
		return "", nil
	}

	switch strings.ToLower(parsed.Scheme) {
	case "":
		if strings.HasPrefix(rawURL, "//") {
			return "", nil
		}
		return rawURL, nil
	case "https":
		return rawURL, nil
	case "http":
		if resolver == nil {
			return "", nil
		}

		resolved, err := resolver(rawURL)
		if err != nil {
			return "", err
		}
		if resolved == rawURL {
			return "", nil
		}
		return resolved, nil
	default:
		return "", nil
	}
}

func (w *widgetBase) resolveResourceProxyImageURL(rawURL string) string {
	var resolver func(string) (string, error)
	if w.Providers != nil {
		resolver = w.Providers.resourceProxyURL
	}

	resolved, err := resolveBrowserImageURL(rawURL, resolver)
	if err != nil {
		// Keep a failed proxy registration out of rendered HTML so an HTTPS
		// dashboard does not fall back to a mixed-content request.
		slog.Warn("Image resource proxy registration failed", "widget_id", w.ID, "type", w.Type, "error", err)
		return ""
	}

	return resolved
}

func (w *widgetBase) renderTemplate(data any, t *template.Template) template.HTML {
	w.templateBuffer.Reset()
	err := t.Execute(&w.templateBuffer, data)
	if err != nil {
		w.ContentAvailable = false
		w.Error = err

		slog.Error("Failed to render template", "widget_id", w.ID, "type", w.Type, "title", w.Title, "error", err)

		// need to immediately re-render with the error,
		// otherwise risk breaking the page since the widget
		// will likely be partially rendered with tags not closed.
		w.templateBuffer.Reset()
		err2 := t.Execute(&w.templateBuffer, data)

		if err2 != nil {
			slog.Error("Failed to render error within widget", "widget_id", w.ID, "type", w.Type, "title", w.Title, "error", err2, "initial_error", err)
			w.templateBuffer.Reset()
			if fallbackErr := widgetErrorFallbackTemplate.Execute(&w.templateBuffer, data); fallbackErr != nil {
				slog.Error("Failed to render generic widget error", "widget_id", w.ID, "type", w.Type, "title", w.Title, "error", fallbackErr, "initial_error", err)
				w.templateBuffer.Reset()
			}
		}
	}

	return template.HTML(w.templateBuffer.String())
}

func (w *widgetBase) withTitle(title string) *widgetBase {
	if w.Title == "" {
		w.Title = title
	}

	return w
}

func (w *widgetBase) withTitleURL(titleURL string) *widgetBase {
	if w.TitleURL == "" {
		w.TitleURL = titleURL
	}

	return w
}

func (w *widgetBase) withCacheCron(expression string) error {
	expression = strings.TrimSpace(expression)
	if expression == "" {
		return fmt.Errorf("cache-cron cannot be empty")
	}

	lowerExpression := strings.ToLower(expression)
	if strings.HasPrefix(lowerExpression, "@every") {
		return fmt.Errorf("cache-cron does not support @every; use cache for duration-based scheduling")
	}

	if strings.HasPrefix(expression, "CRON_TZ=") || strings.HasPrefix(expression, "TZ=") {
		return fmt.Errorf("cache-cron does not support timezone prefixes; schedules use the Glance process timezone")
	}

	parser := cron.NewParser(
		cron.Minute |
			cron.Hour |
			cron.Dom |
			cron.Month |
			cron.Dow |
			cron.Descriptor,
	)

	schedule, err := parser.Parse(expression)
	if err != nil {
		return fmt.Errorf("invalid cache-cron %q: %w", expression, err)
	}

	w.cacheType = cacheTypeCron
	w.cacheCronSchedule = schedule
	return nil
}

func (w *widgetBase) withCacheDuration(duration time.Duration) *widgetBase {
	if w.cacheType == cacheTypeCron {
		return w
	}

	w.cacheType = cacheTypeDuration

	if duration == -1 || w.CustomCacheDuration == 0 {
		w.cacheDuration = duration
	} else {
		w.cacheDuration = time.Duration(w.CustomCacheDuration)
	}

	return w
}

func (w *widgetBase) withCacheOnTheHour() *widgetBase {
	if w.cacheType == cacheTypeCron {
		return w
	}

	w.cacheType = cacheTypeOnTheHour

	return w
}

func (w *widgetBase) withoutRefresh() {
	w.cacheType = cacheTypeInfinite
	w.cacheCronSchedule = nil
}

func (w *widgetBase) withNotice(err error) *widgetBase {
	w.Notice = err

	return w
}

func (w *widgetBase) withError(err error) *widgetBase {
	if err == nil && !w.ContentAvailable {
		w.ContentAvailable = true
	}

	w.Error = err

	return w
}

func (w *widgetBase) canContinueUpdateAfterHandlingErr(err error) bool {
	err = safeHTTPTransportError(err)
	if err != nil {
		failureClass := classifyRefreshFailure(err)

		if failureClass == refreshFailureCancelled {
			return false
		}

		partialContent := errors.Is(err, errPartialContent)
		retry := refreshFailureRetryable(err)

		if retry {
			w.scheduleEarlyUpdate()
		} else {
			w.scheduleNextUpdate()
		}

		w.refreshTelemetryMu.Lock()
		firstDegraded := !w.refreshDegraded
		w.refreshFailureCount++
		w.refreshFailureClass = failureClass
		w.lastRefreshError = safeHTTPTransportError(err).Error()
		w.refreshDegraded = true
		w.refreshTelemetryMu.Unlock()

		if firstDegraded {
			message := "Widget refresh failed"
			content := "no-content"
			if partialContent {
				message = "Widget refresh degraded"
				content = "partial"
			} else if w.ContentAvailable {
				content = "stale"
			}

			args := []any{
				"widget_id", w.ID,
				"type", w.Type,
				"title", w.Title,
				"failure_class", failureClass,
				"cause", err,
				"content", content,
				"retry", retry,
			}

			if retry {
				args = append(args, "retry_attempt", w.updateRetriedTimes)
			}

			args = append(args, "next_update", w.nextUpdateTime())

			slog.Warn(message, args...)
		}

		if !partialContent {
			w.withError(err)
			w.withNotice(nil)
			return false
		}

		w.withError(nil)
		w.withNotice(err)
		return true
	}

	w.withNotice(nil)
	w.withError(nil)
	w.scheduleNextUpdate()

	w.refreshTelemetryMu.Lock()
	wasDegraded := w.refreshDegraded
	previousFailureClass := w.refreshFailureClass
	previousFailures := w.refreshFailureCount
	w.refreshDegraded = false
	w.refreshFailureClass = refreshFailureUnknown
	w.refreshFailureCount = 0
	w.lastRefreshError = ""
	w.refreshTelemetryMu.Unlock()

	if wasDegraded {
		slog.Info(
			"Widget recovered",
			"widget_id", w.ID,
			"type", w.Type,
			"title", w.Title,
			"previous_failure_class", previousFailureClass,
			"previous_failures", previousFailures,
		)
	}

	return true
}

func (w *widgetBase) getNextUpdateTime() time.Time {
	now := time.Now()

	if w.cacheType == cacheTypeDuration {
		return now.Add(w.cacheDuration)
	}

	if w.cacheType == cacheTypeOnTheHour {
		return now.Add(time.Duration(
			((60-now.Minute())*60)-now.Second(),
		) * time.Second)
	}

	if w.cacheType == cacheTypeCron && w.cacheCronSchedule != nil {
		return w.cacheCronSchedule.Next(now)
	}

	return time.Time{}
}

func (w *widgetBase) scheduleNextUpdate() *widgetBase {
	w.setNextUpdateTime(w.getNextUpdateTime())
	w.updateRetriedTimes = 0

	return w
}

func (w *widgetBase) scheduleEarlyUpdate() *widgetBase {
	w.updateRetriedTimes++

	if w.updateRetriedTimes > 5 {
		w.updateRetriedTimes = 5
	}

	nextEarlyUpdate := time.Now().Add(time.Duration(math.Pow(float64(w.updateRetriedTimes), 2)) * time.Minute)
	nextUsualUpdate := w.getNextUpdateTime()

	if nextEarlyUpdate.After(nextUsualUpdate) {
		w.setNextUpdateTime(nextUsualUpdate)
	} else {
		w.setNextUpdateTime(nextEarlyUpdate)
	}

	return w
}
