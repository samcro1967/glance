package glance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type refreshTestWidget struct {
	widgetBase

	updateCount atomic.Int32
	updateStart chan struct{}
	updateBlock chan struct{}
	startOnce   sync.Once
}

func newRefreshTestWidget() *refreshTestWidget {
	widget := &refreshTestWidget{
		updateStart: make(chan struct{}),
		updateBlock: make(chan struct{}),
	}

	widget.Type = "refresh-test"
	widget.withCacheDuration(time.Hour)

	return widget
}

func (widget *refreshTestWidget) initialize() error {
	return nil
}

func (widget *refreshTestWidget) update(ctx context.Context) {
	widget.updateCount.Add(1)
	widget.startOnce.Do(func() {
		close(widget.updateStart)
	})

	select {
	case <-widget.updateBlock:
	case <-ctx.Done():
		return
	}

	widget.scheduleNextUpdate()
}

func (widget *refreshTestWidget) Render() template.HTML {
	return ""
}

func TestPageContentRequestDoesNotRefreshWidgets(t *testing.T) {
	testWidget := newRefreshTestWidget()
	testPage := &page{
		Slug:        "home",
		HeadWidgets: []widget{testWidget},
	}
	app := &application{
		slugToPage: map[string]*page{"home": testPage},
	}

	request := httptest.NewRequest(http.MethodGet, "/api/pages/home/content/", nil)
	request.SetPathValue("page", "home")
	response := httptest.NewRecorder()
	beforeRendering := renderDiagnostics.snapshot()

	app.handlePageContentRequest(response, request)

	afterRendering := renderDiagnostics.snapshot()
	if afterRendering.PageExecutions != beforeRendering.PageExecutions+1 {
		t.Fatalf("page template executions = %d, want %d", afterRendering.PageExecutions, beforeRendering.PageExecutions+1)
	}
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if got := testWidget.updateCount.Load(); got != 0 {
		t.Fatalf("update count = %d, want 0; page-content requests must not own widget refreshes", got)
	}
}

func TestRefreshWidgetIfNeededSingleFlight(t *testing.T) {
	widget := newRefreshTestWidget()
	now := time.Now()

	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		refreshWidgetIfNeeded(context.Background(), widget, &now)
	}()

	select {
	case <-widget.updateStart:
	case <-time.After(time.Second):
		t.Fatal("first refresh did not start")
	}

	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		refreshWidgetIfNeeded(context.Background(), widget, &now)
	}()

	select {
	case <-secondDone:
		t.Fatal("second refresh completed while first refresh still held the widget lock")
	case <-time.After(25 * time.Millisecond):
	}

	close(widget.updateBlock)

	select {
	case <-firstDone:
	case <-time.After(time.Second):
		t.Fatal("first refresh did not complete")
	}

	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("second refresh did not complete")
	}

	if got := widget.updateCount.Load(); got != 1 {
		t.Fatalf("update count = %d, want 1", got)
	}
}

func TestRefreshWidgetIfNeededDoesNotSerializeDifferentWidgets(t *testing.T) {
	first := newRefreshTestWidget()
	second := newRefreshTestWidget()
	now := time.Now()

	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		refreshWidgetIfNeeded(context.Background(), first, &now)
	}()

	select {
	case <-first.updateStart:
	case <-time.After(time.Second):
		t.Fatal("first widget refresh did not start")
	}

	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		refreshWidgetIfNeeded(context.Background(), second, &now)
	}()

	select {
	case <-second.updateStart:
	case <-time.After(time.Second):
		t.Fatal("second widget refresh was blocked by first widget")
	}

	close(first.updateBlock)
	close(second.updateBlock)

	select {
	case <-firstDone:
	case <-time.After(time.Second):
		t.Fatal("first widget refresh did not complete")
	}

	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("second widget refresh did not complete")
	}

	if got := first.updateCount.Load(); got != 1 {
		t.Fatalf("first widget update count = %d, want 1", got)
	}

	if got := second.updateCount.Load(); got != 1 {
		t.Fatalf("second widget update count = %d, want 1", got)
	}
}

func TestWidgetRefreshFailureLogsTransitionOnce(t *testing.T) {
	widget := &widgetBase{
		ID:    42,
		Type:  "test-widget",
		Title: "Test Widget",
	}
	widget.withCacheDuration(time.Hour)

	var logOutput bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	err := errors.New("temporary failure")

	if widget.canContinueUpdateAfterHandlingErr(err) {
		t.Fatal("full refresh failure should not continue update")
	}

	if !widget.refreshDegraded {
		t.Fatal("widget should be marked degraded after refresh failure")
	}

	firstLog := logOutput.String()

	if !strings.Contains(firstLog, `level=WARN msg="Widget refresh failed"`) {
		t.Fatalf("missing refresh failure warning: %q", firstLog)
	}

	if !strings.Contains(firstLog, "widget_id=42") {
		t.Fatalf("missing widget ID: %q", firstLog)
	}

	if !strings.Contains(firstLog, "type=test-widget") {
		t.Fatalf("missing widget type: %q", firstLog)
	}

	if !strings.Contains(firstLog, `title="Test Widget"`) {
		t.Fatalf("missing widget title: %q", firstLog)
	}

	if !strings.Contains(firstLog, `cause="temporary failure"`) {
		t.Fatalf("missing refresh failure cause: %q", firstLog)
	}

	if !strings.Contains(firstLog, "retry_attempt=1") {
		t.Fatalf("missing retry attempt: %q", firstLog)
	}

	if !strings.Contains(firstLog, "next_update=") {
		t.Fatalf("missing next update: %q", firstLog)
	}

	if strings.Count(firstLog, err.Error()) != 1 {
		t.Fatalf("refresh failure cause should appear exactly once: %q", firstLog)
	}

	logOutput.Reset()

	if widget.canContinueUpdateAfterHandlingErr(err) {
		t.Fatal("repeated full refresh failure should not continue update")
	}

	if logOutput.Len() != 0 {
		t.Fatalf("repeated failure emitted another transition warning: %q", logOutput.String())
	}

	if widget.updateRetriedTimes != 2 {
		t.Fatalf("retry attempts = %d, want 2", widget.updateRetriedTimes)
	}
}

func TestWidgetRefreshRecoveryLogsTransition(t *testing.T) {
	widget := &widgetBase{
		ID:    43,
		Type:  "test-widget",
		Title: "Recovery Test",
	}
	widget.withCacheDuration(time.Hour)

	var logOutput bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	widget.canContinueUpdateAfterHandlingErr(errors.New("temporary failure"))
	logOutput.Reset()

	if !widget.canContinueUpdateAfterHandlingErr(nil) {
		t.Fatal("successful refresh should continue update")
	}

	if widget.refreshDegraded {
		t.Fatal("widget should no longer be degraded after recovery")
	}

	if widget.updateRetriedTimes != 0 {
		t.Fatalf("retry attempts = %d, want 0 after recovery", widget.updateRetriedTimes)
	}

	recoveryLog := logOutput.String()

	if !strings.Contains(recoveryLog, `level=INFO msg="Widget recovered"`) {
		t.Fatalf("missing recovery log: %q", recoveryLog)
	}

	if !strings.Contains(recoveryLog, "widget_id=43") {
		t.Fatalf("missing widget ID: %q", recoveryLog)
	}

	if !strings.Contains(recoveryLog, "type=test-widget") {
		t.Fatalf("missing widget type: %q", recoveryLog)
	}

	if !strings.Contains(recoveryLog, `title="Recovery Test"`) {
		t.Fatalf("missing widget title: %q", recoveryLog)
	}

	if strings.Contains(recoveryLog, "cause=") {
		t.Fatalf("recovery log should not contain a cause: %q", recoveryLog)
	}

	logOutput.Reset()

	if !widget.canContinueUpdateAfterHandlingErr(nil) {
		t.Fatal("subsequent successful refresh should continue update")
	}

	if logOutput.Len() != 0 {
		t.Fatalf("healthy refresh emitted transition log: %q", logOutput.String())
	}
}

func TestWidgetPartialRefreshLogsDegradedAndRecovery(t *testing.T) {
	widget := &widgetBase{
		ID:    44,
		Type:  "test-widget",
		Title: "Partial Test",
	}
	widget.withCacheDuration(time.Hour)

	var logOutput bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	partialErr := fmt.Errorf("%w: some content unavailable", errPartialContent)

	if !widget.canContinueUpdateAfterHandlingErr(partialErr) {
		t.Fatal("partial-content refresh should continue update")
	}

	if !widget.refreshDegraded {
		t.Fatal("widget should be marked degraded after partial refresh")
	}

	if widget.Error != nil {
		t.Fatalf("partial-content refresh should not set widget error: %v", widget.Error)
	}

	if widget.Notice == nil {
		t.Fatal("partial-content refresh should set widget notice")
	}

	degradedLog := logOutput.String()

	if !strings.Contains(degradedLog, `level=WARN msg="Widget refresh degraded"`) {
		t.Fatalf("missing degraded warning: %q", degradedLog)
	}

	if !strings.Contains(degradedLog, "widget_id=44") {
		t.Fatalf("missing widget ID: %q", degradedLog)
	}

	if !strings.Contains(degradedLog, "type=test-widget") {
		t.Fatalf("missing widget type: %q", degradedLog)
	}

	if !strings.Contains(degradedLog, `title="Partial Test"`) {
		t.Fatalf("missing widget title: %q", degradedLog)
	}

	expectedCause := fmt.Sprintf("cause=%q", partialErr.Error())
	if !strings.Contains(degradedLog, expectedCause) {
		t.Fatalf("missing partial refresh cause %q: %q", partialErr.Error(), degradedLog)
	}

	if strings.Count(degradedLog, partialErr.Error()) != 1 {
		t.Fatalf("partial refresh cause should appear exactly once: %q", degradedLog)
	}

	logOutput.Reset()

	if !widget.canContinueUpdateAfterHandlingErr(partialErr) {
		t.Fatal("repeated partial-content refresh should continue update")
	}

	if logOutput.Len() != 0 {
		t.Fatalf("repeated partial failure emitted another transition warning: %q", logOutput.String())
	}

	if widget.updateRetriedTimes != 2 {
		t.Fatalf("retry attempts = %d, want 2", widget.updateRetriedTimes)
	}

	if widget.Error != nil {
		t.Fatalf("repeated partial-content refresh should not set widget error: %v", widget.Error)
	}

	if widget.Notice == nil {
		t.Fatal("repeated partial-content refresh should retain widget notice")
	}

	if !errors.Is(widget.Notice, errPartialContent) {
		t.Fatalf("widget notice should preserve partial-content classification: %v", widget.Notice)
	}

	logOutput.Reset()

	if !widget.canContinueUpdateAfterHandlingErr(nil) {
		t.Fatal("successful refresh should continue update")
	}

	if widget.refreshDegraded {
		t.Fatal("widget should no longer be degraded after recovery")
	}

	if widget.Notice != nil {
		t.Fatalf("widget notice should clear after recovery: %v", widget.Notice)
	}

	if widget.updateRetriedTimes != 0 {
		t.Fatalf("retry attempts = %d, want 0 after recovery", widget.updateRetriedTimes)
	}

	recoveryLog := logOutput.String()

	if !strings.Contains(recoveryLog, `level=INFO msg="Widget recovered"`) {
		t.Fatalf("missing recovery log after partial-content failure: %q", recoveryLog)
	}

	if !strings.Contains(recoveryLog, "widget_id=44") {
		t.Fatalf("missing widget ID in recovery log: %q", recoveryLog)
	}

	if !strings.Contains(recoveryLog, "type=test-widget") {
		t.Fatalf("missing widget type in recovery log: %q", recoveryLog)
	}

	if !strings.Contains(recoveryLog, `title="Partial Test"`) {
		t.Fatalf("missing widget title in recovery log: %q", recoveryLog)
	}

	if strings.Contains(recoveryLog, "cause=") {
		t.Fatalf("recovery log should not contain a cause: %q", recoveryLog)
	}

	logOutput.Reset()

	if !widget.canContinueUpdateAfterHandlingErr(nil) {
		t.Fatal("subsequent successful refresh should continue update")
	}

	if logOutput.Len() != 0 {
		t.Fatalf("healthy refresh emitted transition log: %q", logOutput.String())
	}
}

type renderSynchronizationTestWidget struct {
	widgetBase

	updateStart chan struct{}
	updateBlock chan struct{}
	renderStart chan struct{}
	renderBlock chan struct{}

	updateOnce sync.Once
	renderOnce sync.Once
}

func newRenderSynchronizationTestWidget() *renderSynchronizationTestWidget {
	widget := &renderSynchronizationTestWidget{
		updateStart: make(chan struct{}),
		updateBlock: make(chan struct{}),
		renderStart: make(chan struct{}),
		renderBlock: make(chan struct{}),
	}

	widget.ContentAvailable = true
	widget.Type = "render-synchronization-test"
	widget.withCacheDuration(time.Hour)

	return widget
}

func (widget *renderSynchronizationTestWidget) initialize() error {
	return nil
}

func (widget *renderSynchronizationTestWidget) update(ctx context.Context) {
	widget.updateOnce.Do(func() {
		close(widget.updateStart)
	})

	select {
	case <-widget.updateBlock:
	case <-ctx.Done():
		return
	}

	widget.scheduleNextUpdate()
}

func (widget *renderSynchronizationTestWidget) Render() template.HTML {
	widget.renderOnce.Do(func() {
		close(widget.renderStart)
	})

	<-widget.renderBlock

	return ""
}

func TestRenderWidgetUsesCommittedSnapshotDuringActiveRefresh(t *testing.T) {
	widget := newRenderSynchronizationTestWidget()
	beforeRendering := renderDiagnostics.snapshot()

	initialRenderDone := make(chan template.HTML, 1)
	go func() {
		initialRenderDone <- renderWidget(widget)
	}()

	select {
	case <-widget.renderStart:
	case <-time.After(time.Second):
		t.Fatal("initial render did not start")
	}

	close(widget.renderBlock)

	select {
	case rendered := <-initialRenderDone:
		if rendered != "" {
			t.Fatalf("initial render = %q, want empty test content", rendered)
		}
	case <-time.After(time.Second):
		t.Fatal("initial render did not complete")
	}

	now := time.Now()
	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		refreshWidgetIfNeeded(context.Background(), widget, &now)
	}()

	select {
	case <-widget.updateStart:
	case <-time.After(time.Second):
		t.Fatal("refresh did not start")
	}

	renderDone := make(chan template.HTML, 1)
	go func() {
		renderDone <- renderWidget(widget)
	}()

	select {
	case rendered := <-renderDone:
		if rendered != "" {
			t.Fatalf("snapshot render = %q, want committed test content", rendered)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("render blocked behind active refresh instead of returning committed snapshot")
	}

	close(widget.updateBlock)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}

	afterRendering := renderDiagnostics.snapshot()
	if afterRendering.WidgetCalls != beforeRendering.WidgetCalls+2 ||
		afterRendering.WidgetRenders != beforeRendering.WidgetRenders+1 ||
		afterRendering.WidgetSnapshotHits != beforeRendering.WidgetSnapshotHits+1 {
		t.Fatalf("unexpected render diagnostics delta: before=%#v after=%#v", beforeRendering, afterRendering)
	}
}

func TestRenderWidgetShowsLoadingDuringFirstRefresh(t *testing.T) {
	widget := newRenderSynchronizationTestWidget()
	widget.ContentAvailable = false
	now := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		refreshWidgetIfNeeded(ctx, widget, &now)
	}()
	select {
	case <-widget.updateStart:
	case <-time.After(time.Second):
		t.Fatal("refresh did not start")
	}
	rendered := make(chan template.HTML, 1)
	go func() { rendered <- renderWidget(widget) }()
	select {
	case html := <-rendered:
		if !strings.Contains(string(html), "Loading…") || strings.Contains(string(html), "ERROR") {
			t.Fatalf("first render = %s", html)
		}
	case <-time.After(time.Second):
		t.Fatal("first render blocked behind fetch")
	}
	select {
	case <-widget.renderStart:
		t.Fatal("provider renderer ran before initial content existed")
	default:
	}
	close(widget.updateBlock)
	close(widget.renderBlock)
	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not finish")
	}
}

func TestRefreshWidgetWaitsForActiveRender(t *testing.T) {
	widget := newRenderSynchronizationTestWidget()
	now := time.Now()

	renderDone := make(chan struct{})
	go func() {
		defer close(renderDone)
		renderWidget(widget)
	}()

	select {
	case <-widget.renderStart:
	case <-time.After(time.Second):
		t.Fatal("render did not start")
	}

	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		refreshWidgetIfNeeded(context.Background(), widget, &now)
	}()

	select {
	case <-widget.updateStart:
		t.Fatal("refresh started while render still held the widget lock")
	case <-time.After(25 * time.Millisecond):
	}

	close(widget.renderBlock)

	select {
	case <-renderDone:
	case <-time.After(time.Second):
		t.Fatal("render did not complete")
	}

	select {
	case <-widget.updateStart:
	case <-time.After(time.Second):
		t.Fatal("refresh did not start after render completed")
	}

	close(widget.updateBlock)

	select {
	case <-refreshDone:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}
}

func TestWidgetRefreshRetryPolicyByFailureClass(t *testing.T) {
	tests := []struct {
		name           string
		err            error
		wantRetryCount int
		wantClass      refreshFailureClass
		wantRetryLog   string
	}{
		{
			name:           "transient server failure retries early",
			err:            unexpectedHTTPStatusError(&http.Response{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway"}),
			wantRetryCount: 1,
			wantClass:      refreshFailureTransient,
			wantRetryLog:   "retry=true",
		},
		{
			name:           "authentication failure uses normal schedule",
			err:            unexpectedHTTPStatusError(&http.Response{StatusCode: http.StatusUnauthorized, Status: "401 Unauthorized"}),
			wantRetryCount: 0,
			wantClass:      refreshFailureAuthentication,
			wantRetryLog:   "retry=false",
		},
		{
			name:           "authorization failure uses normal schedule",
			err:            unexpectedHTTPStatusError(&http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden"}),
			wantRetryCount: 0,
			wantClass:      refreshFailureAuthorization,
			wantRetryLog:   "retry=false",
		},
		{
			name:           "rate limit uses normal schedule",
			err:            unexpectedHTTPStatusError(&http.Response{StatusCode: http.StatusTooManyRequests, Status: "429 Too Many Requests"}),
			wantRetryCount: 0,
			wantClass:      refreshFailureRateLimited,
			wantRetryLog:   "retry=false",
		},
		{
			name:           "persistent request failure uses normal schedule",
			err:            unexpectedHTTPStatusError(&http.Response{StatusCode: http.StatusNotFound, Status: "404 Not Found"}),
			wantRetryCount: 0,
			wantClass:      refreshFailureRequest,
			wantRetryLog:   "retry=false",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			widget := &widgetBase{
				ID:    50,
				Type:  "test-widget",
				Title: "Retry Policy",
			}
			widget.withCacheDuration(time.Hour)

			var logOutput bytes.Buffer
			previousLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
			t.Cleanup(func() {
				slog.SetDefault(previousLogger)
			})

			if widget.canContinueUpdateAfterHandlingErr(test.err) {
				t.Fatal("full refresh failure should not continue update")
			}

			if widget.updateRetriedTimes != test.wantRetryCount {
				t.Fatalf(
					"retry attempts = %d, want %d",
					widget.updateRetriedTimes,
					test.wantRetryCount,
				)
			}

			if widget.refreshFailureClass != test.wantClass {
				t.Fatalf(
					"failure class = %q, want %q",
					widget.refreshFailureClass,
					test.wantClass,
				)
			}

			logged := logOutput.String()
			if !strings.Contains(logged, "failure_class="+string(test.wantClass)) {
				t.Fatalf("missing failure class in log: %q", logged)
			}

			if !strings.Contains(logged, test.wantRetryLog) {
				t.Fatalf("missing retry decision in log: %q", logged)
			}
		})
	}
}

func TestWidgetPartialRefreshRetryPolicy(t *testing.T) {
	tests := []struct {
		name           string
		cause          error
		wantRetryCount int
		wantRetryLog   string
	}{
		{
			name:           "transient partial failure retries early",
			cause:          unexpectedHTTPStatusError(&http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable"}),
			wantRetryCount: 1,
			wantRetryLog:   "retry=true",
		},
		{
			name:           "rate limited partial failure uses normal schedule",
			cause:          unexpectedHTTPStatusError(&http.Response{StatusCode: http.StatusTooManyRequests, Status: "429 Too Many Requests"}),
			wantRetryCount: 0,
			wantRetryLog:   "retry=false",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			widget := &widgetBase{
				ID:    51,
				Type:  "test-widget",
				Title: "Partial Retry Policy",
			}
			widget.withCacheDuration(time.Hour)

			var logOutput bytes.Buffer
			previousLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
			t.Cleanup(func() {
				slog.SetDefault(previousLogger)
			})

			err := contentFetchError(
				errPartialContent,
				1,
				2,
				"resources",
				test.cause,
			)

			if !widget.canContinueUpdateAfterHandlingErr(err) {
				t.Fatal("partial refresh should continue update")
			}

			if widget.updateRetriedTimes != test.wantRetryCount {
				t.Fatalf(
					"retry attempts = %d, want %d",
					widget.updateRetriedTimes,
					test.wantRetryCount,
				)
			}

			if widget.Error != nil {
				t.Fatalf("partial refresh set widget error: %v", widget.Error)
			}

			if !errors.Is(widget.Notice, errPartialContent) {
				t.Fatalf("partial refresh notice = %v, want errPartialContent", widget.Notice)
			}

			if !strings.Contains(logOutput.String(), test.wantRetryLog) {
				t.Fatalf("missing retry decision in log: %q", logOutput.String())
			}
		})
	}
}

func TestWidgetRefreshCancellationIsLifecycleNeutral(t *testing.T) {
	widget := &widgetBase{
		ID:    52,
		Type:  "test-widget",
		Title: "Cancellation",
	}
	widget.withCacheDuration(time.Hour)

	originalNextUpdate := time.Now().Add(30 * time.Minute)
	widget.nextUpdate = originalNextUpdate

	var logOutput bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	if widget.canContinueUpdateAfterHandlingErr(context.Canceled) {
		t.Fatal("cancelled refresh should not continue update")
	}

	if widget.refreshDegraded {
		t.Fatal("cancelled refresh should not mark widget degraded")
	}

	if widget.updateRetriedTimes != 0 {
		t.Fatalf("cancelled refresh retry attempts = %d, want 0", widget.updateRetriedTimes)
	}

	if widget.refreshFailureCount != 0 {
		t.Fatalf("cancelled refresh failure count = %d, want 0", widget.refreshFailureCount)
	}

	if !widget.nextUpdate.Equal(originalNextUpdate) {
		t.Fatalf(
			"cancelled refresh changed next update: got %v want %v",
			widget.nextUpdate,
			originalNextUpdate,
		)
	}

	if logOutput.Len() != 0 {
		t.Fatalf("cancelled refresh emitted operational log: %q", logOutput.String())
	}
}

func TestWidgetRecoveryLogsFailureContextOnce(t *testing.T) {
	widget := &widgetBase{
		ID:    53,
		Type:  "test-widget",
		Title: "Failure Context",
	}
	widget.withCacheDuration(time.Hour)

	var logOutput bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	failure := unexpectedHTTPStatusError(&http.Response{
		StatusCode: http.StatusBadGateway,
		Status:     "502 Bad Gateway",
	})

	widget.canContinueUpdateAfterHandlingErr(failure)
	widget.canContinueUpdateAfterHandlingErr(failure)

	if widget.refreshFailureCount != 2 {
		t.Fatalf("failure count = %d, want 2", widget.refreshFailureCount)
	}

	logOutput.Reset()

	if !widget.canContinueUpdateAfterHandlingErr(nil) {
		t.Fatal("successful refresh should continue update")
	}

	recoveryLog := logOutput.String()

	if !strings.Contains(recoveryLog, "previous_failure_class=transient") {
		t.Fatalf("missing previous failure class: %q", recoveryLog)
	}

	if !strings.Contains(recoveryLog, "previous_failures=2") {
		t.Fatalf("missing previous failure count: %q", recoveryLog)
	}

	if widget.refreshFailureCount != 0 {
		t.Fatalf("failure count = %d, want 0 after recovery", widget.refreshFailureCount)
	}

	if widget.refreshFailureClass != refreshFailureUnknown {
		t.Fatalf(
			"failure class = %q, want %q after recovery",
			widget.refreshFailureClass,
			refreshFailureUnknown,
		)
	}

	logOutput.Reset()

	widget.canContinueUpdateAfterHandlingErr(nil)

	if logOutput.Len() != 0 {
		t.Fatalf("subsequent healthy refresh emitted recovery log: %q", logOutput.String())
	}
}

func TestWidgetRefreshFailureLogsContentState(t *testing.T) {
	tests := []struct {
		name             string
		contentAvailable bool
		wantContent      string
	}{
		{
			name:             "first load has no content",
			contentAvailable: false,
			wantContent:      "no-content",
		},
		{
			name:             "failed refresh preserves stale content",
			contentAvailable: true,
			wantContent:      "stale",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			widget := &widgetBase{
				ID:               42,
				Type:             "test",
				Title:            "Test Widget",
				ContentAvailable: test.contentAvailable,
			}
			widget.withCacheDuration(time.Hour)

			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			previousLogger := slog.Default()
			slog.SetDefault(logger)
			t.Cleanup(func() {
				slog.SetDefault(previousLogger)
			})

			err := &httpStatusError{
				StatusCode: http.StatusBadGateway,
				Status:     "502 Bad Gateway",
			}

			if widget.canContinueUpdateAfterHandlingErr(err) {
				t.Fatal("complete refresh failure should stop update")
			}

			logged := logs.String()
			want := "content=" + test.wantContent
			if !strings.Contains(logged, want) {
				t.Fatalf("log = %q, want %q", logged, want)
			}
		})
	}
}

func TestWidgetRenderTemplateFallsBackToGenericError(t *testing.T) {
	widget := widgetBase{
		ID:               42,
		Type:             "broken-widget",
		Title:            "Broken Widget",
		ContentAvailable: true,
	}

	brokenTemplate := template.Must(template.New("broken").Funcs(template.FuncMap{
		"fail": func() (string, error) {
			return "", errors.New("deliberate render failure")
		},
	}).Parse(`<div class="partial">{{ fail }}</div>`))

	rendered := string(widget.renderTemplate(&widget, brokenTemplate))

	if rendered == "" {
		t.Fatal("generic error fallback rendered empty content")
	}
	if !strings.Contains(rendered, `class="widget widget-type-broken-widget"`) {
		t.Fatalf("generic error fallback missing widget container: %s", rendered)
	}
	if !strings.Contains(rendered, `class="widget-error-header"`) {
		t.Fatalf("generic error fallback missing error presentation: %s", rendered)
	}
	if !strings.Contains(rendered, "deliberate render failure") {
		t.Fatalf("generic error fallback missing original render error: %s", rendered)
	}
	if strings.Contains(rendered, `class="partial"`) {
		t.Fatalf("generic error fallback retained partial broken output: %s", rendered)
	}
	if widget.ContentAvailable {
		t.Fatal("render failure left content marked available")
	}
	if widget.Error == nil {
		t.Fatal("render failure did not preserve widget error")
	}
}

func TestWidgetBaseTitleIconRendering(t *testing.T) {
	tests := []struct {
		name        string
		widget      widgetBase
		contains    []string
		notContains []string
	}{
		{name: "no icon preserves title", widget: widgetBase{Title: "News"}, contains: []string{`<h2>News</h2>`}, notContains: []string{`widget-title-icon`}},
		{name: "icon decorates title", widget: widgetBase{Title: "News", Icon: newCustomIconField("https://example.com/news.svg")}, contains: []string{`class="widget-title-icon"`, `src="https://example.com/news.svg"`, `alt=""`, `loading="lazy"`, `News`}},
		{name: "auto invert icon", widget: widgetBase{Title: "News", Icon: newCustomIconField("auto-invert https://example.com/news.svg")}, contains: []string{`class="widget-title-icon flat-icon"`}},
		{name: "linked title wraps icon and title", widget: widgetBase{Title: "News", TitleURL: "https://example.com", Icon: newCustomIconField("https://example.com/news.svg")}, contains: []string{`<h2><a class="widget-title" href="https://example.com">`, `class="widget-title-icon"`, `News</a></h2>`}},
		{name: "blank title does not render icon", widget: widgetBase{Icon: newCustomIconField("https://example.com/news.svg")}, contains: []string{`<h2></h2>`}, notContains: []string{`widget-title-icon`}},
		{name: "hidden header suppresses title icon", widget: widgetBase{Title: "News", HideHeader: true, Icon: newCustomIconField("https://example.com/news.svg")}, notContains: []string{`widget-header`, `widget-title-icon`, `News`}},
	}

	for i := range tests {
		test := &tests[i]
		t.Run(test.name, func(t *testing.T) {
			test.widget.Type = "test-widget"
			tpl := mustParseTemplate("widget-base.html")
			rendered := string(test.widget.renderTemplate(&test.widget, tpl))
			for _, expected := range test.contains {
				if !strings.Contains(rendered, expected) {
					t.Errorf("rendered widget missing %q: %s", expected, rendered)
				}
			}
			for _, unexpected := range test.notContains {
				if strings.Contains(rendered, unexpected) {
					t.Errorf("rendered widget unexpectedly contains %q: %s", unexpected, rendered)
				}
			}
		})
	}
}

func TestStaticWidgetModesWithConfiguredCron(t *testing.T) {
	for _, scope := range []string{"global", "type", "instance"} {
		t.Run(scope, func(t *testing.T) {
			const cron = `cache-cron: "15 6 * * *"`
			var defaults, instance string
			switch scope {
			case "global":
				defaults = "widget-defaults:\n  global:\n    " + cron + "\n"
			case "type":
				defaults = "widget-defaults:\n  types:\n"
				for _, name := range []string{"clock", "calendar", "markdown", "html", "rss"} {
					defaults += "    " + name + ":\n      " + cron + "\n"
				}
			case "instance":
				instance = "            " + cron + "\n"
			}
			configuration := defaults + `pages:
  - name: Cache schedule
    columns:
      - size: full
        widgets:
`
			for _, widget := range []struct{ name, properties string }{
				{"markdown", "            source: Inline Markdown stays visible\n"},
				{"calendar", ""}, {"clock", ""}, {"html", "            source: Inline HTML stays visible\n"},
				{"markdown", "            file: /fixture/file.md\n"},
				{"calendar", "            sources:\n              - url: https://example.invalid/events.ics\n"},
				{"rss", "            feeds:\n              - url: https://example.invalid/feed.xml\n"},
			} {
				configuration += "          - type: " + widget.name + "\n" + instance + widget.properties
			}
			cfg, err := newConfigFromYAML([]byte(configuration))
			if err != nil {
				t.Fatal(err)
			}
			if diagnostics := configValidationIssues(cfg); len(diagnostics) != 0 {
				t.Fatal(diagnostics)
			}
			now := time.Date(2026, time.January, 5, 8, 0, 0, 0, time.UTC)
			for i, widget := range cfg.Pages[0].Columns[0].Widgets {
				base, _ := widgetBaseOf(widget)
				if i >= 4 {
					if !widget.requiresUpdate(&now) || base.cacheType != cacheTypeCron || base.cacheCronSchedule == nil {
						t.Errorf("refreshable %s lost the configured cron schedule", widget.GetType())
					}
					continue
				}
				before := widget.Render()
				if widget.requiresUpdate(&now) || base.cacheCronSchedule != nil {
					t.Errorf("static %s entered the configured refresh schedule", widget.GetType())
				}
				refreshWidgetIfNeeded(context.Background(), widget, &now)
				if base.Error != nil || base.refreshAttempts != 0 || widget.Render() != before {
					t.Errorf("static %s refresh unexpectedly altered its state: %v", widget.GetType(), base.Error)
				}
			}
		})
	}
}

func TestWidgetCacheCronParsingAndScheduling(t *testing.T) {
	tests := []struct {
		name       string
		expression string
		wantErr    string
	}{
		{name: "five field", expression: "15 6 * * *"},
		{name: "hourly descriptor", expression: "@hourly"},
		{name: "daily descriptor", expression: "@daily"},
		{name: "empty", expression: "   ", wantErr: "cannot be empty"},
		{name: "every descriptor", expression: "@every 5m", wantErr: "does not support @every"},
		{name: "seconds field", expression: "0 15 6 * * *", wantErr: "invalid cache-cron"},
		{name: "cron timezone", expression: "CRON_TZ=America/Chicago 15 6 * * *", wantErr: "does not support timezone prefixes"},
		{name: "timezone", expression: "TZ=America/Chicago 15 6 * * *", wantErr: "does not support timezone prefixes"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			widget := &widgetBase{}
			err := widget.withCacheCron(tt.expression)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("withCacheCron(%q) error = %v, want containing %q", tt.expression, err, tt.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("withCacheCron(%q): %v", tt.expression, err)
			}
			if widget.cacheType != cacheTypeCron {
				t.Fatalf("cache type = %v, want cron", widget.cacheType)
			}
			if widget.cacheCronSchedule == nil {
				t.Fatal("cron schedule was not parsed")
			}
		})
	}
}

func TestWidgetCacheCronNextOccurrence(t *testing.T) {
	widget := &widgetBase{}
	if err := widget.withCacheCron("15 6 * * *"); err != nil {
		t.Fatalf("withCacheCron: %v", err)
	}

	location := time.FixedZone("test", -5*60*60)
	from := time.Date(2026, time.September, 17, 6, 16, 0, 0, location)
	got := widget.cacheCronSchedule.Next(from)
	want := time.Date(2026, time.September, 18, 6, 15, 0, 0, location)

	if !got.Equal(want) {
		t.Fatalf("next occurrence = %v, want %v", got, want)
	}
}

func TestWidgetCacheCronCannotBeOverwrittenByCacheInitializers(t *testing.T) {
	widget := &widgetBase{}
	if err := widget.withCacheCron("@daily"); err != nil {
		t.Fatalf("withCacheCron: %v", err)
	}

	schedule := widget.cacheCronSchedule
	widget.withCacheDuration(time.Hour)
	widget.withCacheOnTheHour()

	if widget.cacheType != cacheTypeCron {
		t.Fatalf("cache type = %v, want cron", widget.cacheType)
	}
	if widget.cacheCronSchedule != schedule {
		t.Fatal("cache initializer replaced cron schedule")
	}
}

func TestWidgetCacheCronLifecycleScheduling(t *testing.T) {
	newWidget := func(t *testing.T) *widgetBase {
		t.Helper()
		widget := &widgetBase{
			ID:               60,
			Type:             "test-widget",
			Title:            "Cron lifecycle",
			ContentAvailable: true,
		}
		if err := widget.withCacheCron("* * * * *"); err != nil {
			t.Fatalf("withCacheCron: %v", err)
		}
		return widget
	}

	t.Run("zero next update remains immediately due", func(t *testing.T) {
		widget := newWidget(t)
		now := time.Now()
		if !widget.requiresUpdate(&now) {
			t.Fatal("new cron widget with zero nextUpdate should be immediately due")
		}
	})

	t.Run("success schedules next cron occurrence", func(t *testing.T) {
		widget := newWidget(t)
		before := time.Now()

		if !widget.canContinueUpdateAfterHandlingErr(nil) {
			t.Fatal("successful refresh should continue update")
		}

		if widget.nextUpdate.IsZero() {
			t.Fatal("successful refresh did not schedule next cron occurrence")
		}
		if widget.nextUpdate.Before(before) || widget.nextUpdate.After(before.Add(2*time.Minute)) {
			t.Fatalf("next update = %v, want next minute after %v", widget.nextUpdate, before)
		}
	})

	t.Run("nonretryable failure schedules next cron occurrence", func(t *testing.T) {
		widget := newWidget(t)
		before := time.Now()

		err := unexpectedHTTPStatusError(&http.Response{
			StatusCode: http.StatusNotFound,
			Status:     "404 Not Found",
		})
		if widget.canContinueUpdateAfterHandlingErr(err) {
			t.Fatal("full refresh failure should not continue update")
		}

		if widget.updateRetriedTimes != 0 {
			t.Fatalf("retry attempts = %d, want 0", widget.updateRetriedTimes)
		}
		if widget.nextUpdate.IsZero() {
			t.Fatal("nonretryable failure did not schedule next cron occurrence")
		}
		if widget.nextUpdate.Before(before) || widget.nextUpdate.After(before.Add(2*time.Minute)) {
			t.Fatalf("next update = %v, want next minute after %v", widget.nextUpdate, before)
		}
	})

	t.Run("retryable failure schedules early retry before cron", func(t *testing.T) {
		widget := newWidget(t)
		before := time.Now()

		err := unexpectedHTTPStatusError(&http.Response{
			StatusCode: http.StatusBadGateway,
			Status:     "502 Bad Gateway",
		})
		if widget.canContinueUpdateAfterHandlingErr(err) {
			t.Fatal("full refresh failure should not continue update")
		}

		if widget.updateRetriedTimes != 1 {
			t.Fatalf("retry attempts = %d, want 1", widget.updateRetriedTimes)
		}
		if widget.nextUpdate.IsZero() {
			t.Fatal("retryable failure did not schedule retry")
		}

		nextCron := widget.cacheCronSchedule.Next(before)
		if widget.nextUpdate.After(nextCron) {
			t.Fatalf("retry = %v, later than next cron = %v", widget.nextUpdate, nextCron)
		}
	})

	t.Run("cancellation does not reschedule", func(t *testing.T) {
		widget := newWidget(t)
		original := time.Now().Add(30 * time.Second)
		widget.nextUpdate = original

		if widget.canContinueUpdateAfterHandlingErr(context.Canceled) {
			t.Fatal("cancelled refresh should not continue update")
		}
		if !widget.nextUpdate.Equal(original) {
			t.Fatalf("cancelled refresh changed next update: got %v want %v", widget.nextUpdate, original)
		}
	})
}
