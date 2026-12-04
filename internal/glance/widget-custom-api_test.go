package glance

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

type customAPIRoundTripperFunc func(*http.Request) (*http.Response, error)

func TestCustomAPIRequestRedirectPolicyPreservesOriginalMethod(t *testing.T) {
	targetRequests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			targetRequests <- r.Method
			_, _ = io.WriteString(w, `{"target":true}`)
			return
		}
		if r.Method != http.MethodPost {
			t.Errorf("original request method = %q", r.Method)
		}
		w.Header().Set("Location", "/target")
		w.WriteHeader(http.StatusFound)
		_, _ = io.WriteString(w, `{"redirect":true}`)
	}))
	defer server.Close()
	policy := false
	for _, configured := range []*bool{&policy, nil} {
		request := &CustomAPIRequest{URL: server.URL + "/initial", Method: http.MethodPost, Body: map[string]string{"input": "fixture"}, FollowRedirects: configured}
		if err := request.initialize(); err != nil {
			t.Fatal(err)
		}
		data, err := fetchCustomAPIResponse(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		if configured != nil {
			if data.Response.StatusCode != http.StatusFound || len(targetRequests) != 0 {
				t.Fatal("disabled redirect did not retain the original response")
			}
		} else if data.Response.StatusCode != http.StatusOK || len(targetRequests) != 1 || <-targetRequests != http.MethodGet {
			t.Fatal("legacy request did not follow its standard redirected method")
		}
	}
}

func (f customAPIRoundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func newTestCustomAPIRequest(t *testing.T, url string) *CustomAPIRequest {
	t.Helper()

	req := &CustomAPIRequest{
		URL: url,
	}

	if err := req.initialize(); err != nil {
		t.Fatalf("initialize request: %v", err)
	}

	return req
}

func TestFetchCustomAPIResponseEmptyNon2xxIsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	req := newTestCustomAPIRequest(t, server.URL)

	_, err := fetchCustomAPIResponse(context.Background(), req)
	if err == nil {
		t.Fatal("expected empty 404 response to return an error")
	}

	if !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("expected 404 Not Found error, got %q", err)
	}
}

func TestFetchCustomAPIResponseNon2xxJSONRemainsAvailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
	}))
	defer server.Close()

	req := newTestCustomAPIRequest(t, server.URL)

	data, err := fetchCustomAPIResponse(context.Background(), req)
	if err != nil {
		t.Fatalf("expected non-2xx JSON response to remain available, got error: %v", err)
	}

	if data.Response.StatusCode != http.StatusNotFound {
		t.Fatalf("expected status 404, got %d", data.Response.StatusCode)
	}

	if got := data.JSON.String("message"); got != "not found" {
		t.Fatalf("expected JSON body to remain available, got %q", got)
	}
}

func TestFetchCustomAPIResponseSanitizesTransportErrorURL(t *testing.T) {
	const (
		requestURL = "https://example.invalid/data?token=fake-secret-value"
		secret     = "fake-secret-value"
	)

	originalTransport := defaultHTTPClient.Transport
	defaultHTTPClient.Transport = customAPIRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		return nil, &url.Error{
			Op:  "Get",
			URL: request.URL.String(),
			Err: errors.New("synthetic transport failure"),
		}
	})
	t.Cleanup(func() {
		defaultHTTPClient.Transport = originalTransport
	})

	req := newTestCustomAPIRequest(t, requestURL)

	_, err := fetchCustomAPIResponse(context.Background(), req)
	if err == nil {
		t.Fatal("expected transport failure")
	}

	if !strings.Contains(err.Error(), "synthetic transport failure") {
		t.Fatalf("expected actionable transport cause, got %q", err)
	}

	if strings.Contains(err.Error(), secret) {
		t.Fatalf("transport error exposed secret query value: %q", err)
	}

	if strings.Contains(err.Error(), requestURL) {
		t.Fatalf("transport error exposed request URL: %q", err)
	}

	if strings.Contains(err.Error(), "token=") {
		t.Fatalf("transport error exposed sensitive query parameter: %q", err)
	}
}

func TestCustomAPIWidgetStaleFallbackAndRecovery(t *testing.T) {
	responseBody := `{"value":"first"}`
	statusCode := http.StatusOK

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(statusCode)

		if responseBody != "" {
			_, _ = w.Write([]byte(responseBody))
		}
	}))
	defer server.Close()

	req := newTestCustomAPIRequest(t, server.URL)

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`<div>{{ .JSON.String "value" }}</div>`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	widget := &customAPIWidget{
		CustomAPIRequest: req,
		compiledTemplate: compiledTemplate,
	}

	// Initial successful refresh establishes the last-known-good content.
	widget.update(context.Background())

	if widget.Stale {
		t.Fatal("widget should not be stale after successful refresh")
	}

	if widget.LastSuccessfulUpdate.IsZero() {
		t.Fatal("expected successful refresh timestamp")
	}

	if !strings.Contains(string(widget.CompiledHTML), "first") {
		t.Fatalf("expected initial content, got %q", widget.CompiledHTML)
	}

	firstHTML := widget.CompiledHTML
	firstSuccessfulUpdate := widget.LastSuccessfulUpdate

	// A later empty 404 must preserve the last-known-good content.
	statusCode = http.StatusNotFound
	responseBody = ""

	widget.update(context.Background())

	if !widget.Stale {
		t.Fatal("expected widget to be stale after failed refresh")
	}

	if widget.CompiledHTML != firstHTML {
		t.Fatalf(
			"failed refresh replaced last-known-good content: got %q, want %q",
			widget.CompiledHTML,
			firstHTML,
		)
	}

	if !widget.LastSuccessfulUpdate.Equal(firstSuccessfulUpdate) {
		t.Fatalf(
			"failed refresh changed last successful timestamp: got %v, want %v",
			widget.LastSuccessfulUpdate,
			firstSuccessfulUpdate,
		)
	}

	if widget.Error == nil {
		t.Fatal("expected widget error after failed refresh")
	}

	// A successful retry replaces the content and clears stale/error state.
	time.Sleep(time.Millisecond)

	statusCode = http.StatusOK
	responseBody = `{"value":"second"}`

	widget.update(context.Background())

	if widget.Stale {
		t.Fatal("expected stale state to clear after successful refresh")
	}

	if widget.Error != nil {
		t.Fatalf("expected error to clear after recovery, got %v", widget.Error)
	}

	if !strings.Contains(string(widget.CompiledHTML), "second") {
		t.Fatalf("expected recovered content, got %q", widget.CompiledHTML)
	}

	if !widget.LastSuccessfulUpdate.After(firstSuccessfulUpdate) {
		t.Fatalf(
			"expected successful timestamp to advance: first=%v recovered=%v",
			firstSuccessfulUpdate,
			widget.LastSuccessfulUpdate,
		)
	}
}

func TestCustomAPIWidgetExpandedRefreshSharesSnapshotAndCommitsAtomically(t *testing.T) {
	primaryValue := "first"
	subrequestValue := "sub-first"
	primaryRequests := 0
	subrequestRequests := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/primary":
			primaryRequests++
			_, _ = fmt.Fprintf(w, `{"value":%q}`, primaryValue)
		case "/subrequest":
			subrequestRequests++
			_, _ = fmt.Fprintf(w, `{"value":%q}`, subrequestValue)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	widget := &customAPIWidget{
		CustomAPIRequest: newTestCustomAPIRequest(t, server.URL+"/primary"),
		Subrequests: customAPISubrequests{
			"other": newTestCustomAPIRequest(t, server.URL+"/subrequest"),
		},
		Options: customAPIOptions{
			"label": "shared",
		},
		Template:         `<div>compact:{{ .JSON.String "value" }}:{{ (.Subrequest "other").JSON.String "value" }}:{{ .Options.StringOr "label" "" }}</div>`,
		ExpandedTemplate: `<div>expanded:{{ .JSON.String "value" }}:{{ (.Subrequest "other").JSON.String "value" }}:{{ .Options.StringOr "label" "" }}</div>`,
	}

	if err := widget.initialize(); err != nil {
		t.Fatalf("initialize widget: %v", err)
	}

	widget.update(context.Background())

	if widget.Error != nil {
		t.Fatalf("initial expanded refresh error: %v", widget.Error)
	}
	if primaryRequests != 1 {
		t.Fatalf("primary requests = %d, want 1", primaryRequests)
	}
	if subrequestRequests != 1 {
		t.Fatalf("subrequest requests = %d, want 1", subrequestRequests)
	}

	const wantCompact = `<div>compact:first:sub-first:shared</div>`
	const wantExpanded = `<div>expanded:first:sub-first:shared</div>`
	if got := string(widget.CompiledHTML); got != wantCompact {
		t.Fatalf("compact HTML = %q, want %q", got, wantCompact)
	}
	if got := string(widget.CompiledExpandedHTML); got != wantExpanded {
		t.Fatalf("expanded HTML = %q, want %q", got, wantExpanded)
	}

	firstCompact := widget.CompiledHTML
	firstExpanded := widget.CompiledExpandedHTML
	firstSuccessfulUpdate := widget.LastSuccessfulUpdate

	primaryValue = "second"
	subrequestValue = "sub-second"

	brokenExpandedTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ .Subrequest "missing" }}`,
	)
	if err != nil {
		t.Fatalf("compile failing expanded template: %v", err)
	}
	widget.compiledExpandedTemplate = brokenExpandedTemplate

	widget.update(context.Background())

	if widget.Error == nil {
		t.Fatal("expected expanded render failure")
	}
	if !widget.Stale {
		t.Fatal("expected widget to be stale after expanded render failure")
	}
	if widget.CompiledHTML != firstCompact {
		t.Fatalf("compact HTML changed after failed atomic refresh: got %q want %q", widget.CompiledHTML, firstCompact)
	}
	if widget.CompiledExpandedHTML != firstExpanded {
		t.Fatalf("expanded HTML changed after failed atomic refresh: got %q want %q", widget.CompiledExpandedHTML, firstExpanded)
	}
	if !widget.LastSuccessfulUpdate.Equal(firstSuccessfulUpdate) {
		t.Fatalf(
			"successful timestamp changed after failed atomic refresh: got %v want %v",
			widget.LastSuccessfulUpdate,
			firstSuccessfulUpdate,
		)
	}
	if primaryRequests != 2 {
		t.Fatalf("primary requests after failed refresh = %d, want 2", primaryRequests)
	}
	if subrequestRequests != 2 {
		t.Fatalf("subrequest requests after failed refresh = %d, want 2", subrequestRequests)
	}
}

func TestCustomAPIWidgetInitialFailureHasNoStaleFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	req := newTestCustomAPIRequest(t, server.URL)

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`<div>{{ .JSON.String "value" }}</div>`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	widget := &customAPIWidget{
		CustomAPIRequest: req,
		compiledTemplate: compiledTemplate,
	}

	widget.update(context.Background())

	if widget.Stale {
		t.Fatal("initial failure must not be marked stale without last-known-good content")
	}

	if !widget.LastSuccessfulUpdate.IsZero() {
		t.Fatalf(
			"initial failure unexpectedly recorded successful timestamp: %v",
			widget.LastSuccessfulUpdate,
		)
	}

	if widget.Error == nil {
		t.Fatal("expected widget error after initial failure")
	}
}

func TestFetchCustomAPIResponseCancellationStopsInFlightRequest(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCancelled := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)

		select {
		case <-r.Context().Done():
			close(requestCancelled)
		case <-time.After(time.Second):
			t.Error("server request context was not cancelled")
		}
	}))
	defer server.Close()

	req := newTestCustomAPIRequest(t, server.URL)

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		_, err := fetchCustomAPIResponse(ctx, req)
		done <- err
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("request did not start")
	}

	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancelled request to return an error")
		}

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("fetchCustomAPIResponse did not return after cancellation")
	}

	select {
	case <-requestCancelled:
	case <-time.After(time.Second):
		t.Fatal("server did not observe request cancellation")
	}
}

func TestFetchAndRenderCustomAPIRequestCancellationStopsSubrequests(t *testing.T) {
	const requestCount = 3

	requestStarted := make(chan struct{}, requestCount)
	requestCancelled := make(chan struct{}, requestCount)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestStarted <- struct{}{}

		select {
		case <-r.Context().Done():
			requestCancelled <- struct{}{}
		case <-time.After(time.Second):
			t.Error("server request context was not cancelled")
		}
	}))
	defer server.Close()

	primaryReq := newTestCustomAPIRequest(t, server.URL+"/primary")
	subReqs := map[string]*CustomAPIRequest{
		"first":  newTestCustomAPIRequest(t, server.URL+"/first"),
		"second": newTestCustomAPIRequest(t, server.URL+"/second"),
	}

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ .JSON.String "value" }}`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		_, err := fetchAndRenderCustomAPIRequest(
			ctx,
			primaryReq,
			subReqs,
			nil,
			compiledTemplate,
		)
		done <- err
	}()

	for range requestCount {
		select {
		case <-requestStarted:
		case <-time.After(time.Second):
			t.Fatal("not all custom API requests started")
		}
	}

	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancelled refresh to return an error")
		}

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("fetchAndRenderCustomAPIRequest did not return after cancellation")
	}

	for range requestCount {
		select {
		case <-requestCancelled:
		case <-time.After(time.Second):
			t.Fatal("server did not observe cancellation for every request")
		}
	}
}

func TestFetchAndRenderCustomAPIRequestCancellationStopsDynamicRequest(t *testing.T) {
	dynamicRequestStarted := make(chan struct{})
	dynamicRequestCancelled := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/primary":
			_, _ = w.Write([]byte(`{"value":"primary"}`))
		case "/dynamic":
			close(dynamicRequestStarted)

			select {
			case <-r.Context().Done():
				close(dynamicRequestCancelled)
			case <-time.After(time.Second):
				t.Error("dynamic custom API request context was not cancelled")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	primaryReq := newTestCustomAPIRequest(t, server.URL+"/primary")

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ $response := getResponse (newRequest "` + server.URL + `/dynamic") }}{{ $response.Body }}`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		_, err := fetchAndRenderCustomAPIRequest(
			ctx,
			primaryReq,
			nil,
			nil,
			compiledTemplate,
		)
		done <- err
	}()

	select {
	case <-dynamicRequestStarted:
	case <-time.After(time.Second):
		t.Fatal("dynamic custom API request did not start")
	}

	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancelled dynamic request to fail template refresh")
		}

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("custom API refresh did not return after dynamic request cancellation")
	}

	select {
	case <-dynamicRequestCancelled:
	case <-time.After(time.Second):
		t.Fatal("server did not observe dynamic request cancellation")
	}
}

func TestFetchAndRenderCustomAPIRequestDynamicTransportFailurePropagates(t *testing.T) {
	primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value":"primary"}`))
	}))
	defer primaryServer.Close()

	primaryReq := newTestCustomAPIRequest(t, primaryServer.URL)

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ $response := getResponse (newRequest "http://127.0.0.1:1/unreachable") }}{{ $response.Body }}`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	_, err = fetchAndRenderCustomAPIRequest(
		context.Background(),
		primaryReq,
		nil,
		nil,
		compiledTemplate,
	)
	if err == nil {
		t.Fatal("expected dynamic transport failure to fail custom API refresh")
	}

	if !strings.Contains(err.Error(), "fetching response within custom API template") {
		t.Fatalf("expected dynamic request failure context, got %v", err)
	}
}

func TestFetchAndRenderCustomAPIRequestDynamicNon2xxBodyRemainsInspectable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/primary":
			_, _ = w.Write([]byte(`{"value":"primary"}`))
		case "/dynamic":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	primaryReq := newTestCustomAPIRequest(t, server.URL+"/primary")

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ $response := getResponse (newRequest "` + server.URL + `/dynamic") }}{{ $response.JSON.String "message" }}`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	rendered, err := fetchAndRenderCustomAPIRequest(
		context.Background(),
		primaryReq,
		nil,
		nil,
		compiledTemplate,
	)
	if err != nil {
		t.Fatalf("expected dynamic non-2xx body to remain inspectable, got %v", err)
	}

	if !strings.Contains(string(rendered), "not found") {
		t.Fatalf("expected rendered non-2xx response body, got %q", rendered)
	}
}

func TestParseCustomAPITemplateErrorLine(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    int
	}{
		{
			name:    "first line",
			message: "template: :1: unclosed action",
			want:    1,
		},
		{
			name:    "later line",
			message: "template: :17: function \"missing\" not defined",
			want:    17,
		},
		{
			name:    "unrecognized format",
			message: "some other template error",
			want:    0,
		},
		{
			name:    "zero line",
			message: "template: :0: invalid",
			want:    0,
		},
		{
			name:    "negative line",
			message: "template: :-1: invalid",
			want:    0,
		},
		{
			name:    "missing detail",
			message: "template: :3:",
			want:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseCustomAPITemplateErrorLine(tt.message); got != tt.want {
				t.Fatalf(
					"parseCustomAPITemplateErrorLine(%q) = %d, want %d",
					tt.message,
					got,
					tt.want,
				)
			}
		})
	}
}

func TestCustomAPIWidgetTemplateParseErrorCarriesLineAndCause(t *testing.T) {
	widget := &customAPIWidget{
		CustomAPIRequest: &CustomAPIRequest{},
		Template:         "first line\nsecond line\n{{ doesNotExist }}",
	}

	err := widget.initialize()
	if err == nil {
		t.Fatal("expected invalid custom API template to fail initialization")
	}

	var parseErr *customAPITemplateParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("expected customAPITemplateParseError, got %T: %v", err, err)
	}

	if parseErr.line != 3 {
		t.Fatalf("template error line = %d, want 3", parseErr.line)
	}

	if parseErr.Unwrap() == nil {
		t.Fatal("expected template parse error to preserve underlying cause")
	}

	if !strings.HasPrefix(err.Error(), "parsing template: template: :3:") {
		t.Fatalf("unexpected error text: %q", err)
	}
}

func TestCustomAPIWidgetExpandedTemplateInitialization(t *testing.T) {
	tests := []struct {
		name             string
		expandedTemplate string
		wantExpanded     bool
		wantParseLine    int
	}{
		{
			name: "omitted remains non-expandable",
		},
		{
			name:             "configured enables expanded view",
			expandedTemplate: `{{ .JSON.String "details" }}`,
			wantExpanded:     true,
		},
		{
			name:             "invalid expanded template preserves parse error",
			expandedTemplate: "first line\nsecond line\n{{ doesNotExist }}",
			wantParseLine:    3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			widget := &customAPIWidget{
				CustomAPIRequest: &CustomAPIRequest{URL: "https://example.com"},
				Template:         `{{ .JSON.String "summary" }}`,
				ExpandedTemplate: tt.expandedTemplate,
			}

			err := widget.initialize()
			if tt.wantParseLine != 0 {
				if err == nil {
					t.Fatal("initialize() error = nil, want expanded template parse error")
				}

				var parseErr *customAPITemplateParseError
				if !errors.As(err, &parseErr) {
					t.Fatalf("expected customAPITemplateParseError, got %T: %v", err, err)
				}
				if parseErr.line != tt.wantParseLine {
					t.Fatalf("expanded template error line = %d, want %d", parseErr.line, tt.wantParseLine)
				}
				if parseErr.Unwrap() == nil {
					t.Fatal("expected expanded template parse error to preserve underlying cause")
				}
				return
			}

			if err != nil {
				t.Fatalf("initialize() error = %v", err)
			}
			if widget.HasExpandedView() != tt.wantExpanded {
				t.Fatalf("HasExpandedView() = %t, want %t", widget.HasExpandedView(), tt.wantExpanded)
			}
			if tt.wantExpanded && widget.compiledExpandedTemplate == nil {
				t.Fatal("compiledExpandedTemplate = nil, want compiled expanded template")
			}
			if !tt.wantExpanded && widget.compiledExpandedTemplate != nil {
				t.Fatal("compiledExpandedTemplate != nil without expanded-template")
			}
		})
	}
}

func TestCustomAPIStringTemplateFunctions(t *testing.T) {
	tests := []struct {
		name     string
		template string
		want     string
	}{
		{name: "toLower", template: `{{ toLower "HELLO Über" }}`, want: "hello über"},
		{name: "toUpper", template: `{{ toUpper "hello über" }}`, want: "HELLO ÜBER"},
		{name: "equalFold", template: `{{ equalFold "Go" "gO" }}`, want: "true"},
		{name: "equalFold unicode", template: `{{ equalFold "ÜBER" "über" }}`, want: "true"},
		{name: "contains pipeline", template: `{{ "sports-feed" | contains "sports" }}`, want: "true"},
		{name: "hasPrefix pipeline", template: `{{ "sports-feed" | hasPrefix "sports" }}`, want: "true"},
		{name: "hasSuffix pipeline", template: `{{ "sports-feed" | hasSuffix "feed" }}`, want: "true"},
		{name: "split and index", template: `{{ index ("one,two,three" | split ",") 1 }}`, want: "two"},
		{name: "split and join pipeline", template: `{{ "one,two,three" | split "," | join " / " }}`, want: "one / two / three"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := template.New("").Funcs(customAPITemplateFuncs).Parse(tt.template)
			if err != nil {
				t.Fatalf("parse template: %v", err)
			}

			var output strings.Builder
			if err := compiled.Execute(&output, nil); err != nil {
				t.Fatalf("execute template: %v", err)
			}

			if got := output.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCustomAPISafeHTMLEscapingBoundary(t *testing.T) {
	tests := []struct {
		name     string
		template string
		want     string
	}{
		{
			name:     "HTML is escaped by default",
			template: `{{ "<script>alert(1)</script><strong>trusted</strong>" }}`,
			want:     `&lt;script&gt;alert(1)&lt;/script&gt;&lt;strong&gt;trusted&lt;/strong&gt;`,
		},
		{
			name:     "safeHTML preserves trusted HTML",
			template: `{{ "<script>alert(1)</script><strong>trusted</strong>" | safeHTML }}`,
			want:     `<script>alert(1)</script><strong>trusted</strong>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := template.New("").Funcs(customAPITemplateFuncs).Parse(tt.template)
			if err != nil {
				t.Fatalf("parse template: %v", err)
			}

			var output strings.Builder
			if err := compiled.Execute(&output, nil); err != nil {
				t.Fatalf("execute template: %v", err)
			}

			if got := output.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCustomAPIDynamicRequestMethodAndBody(t *testing.T) {
	newRequest := customAPITemplateFuncs["newRequest"].(func(string) *CustomAPIRequest)
	withMethod := customAPITemplateFuncs["withMethod"].(func(string, *CustomAPIRequest) *CustomAPIRequest)
	withStringBody := customAPITemplateFuncs["withStringBody"].(func(string, *CustomAPIRequest) *CustomAPIRequest)

	tests := []struct {
		name       string
		build      func() *CustomAPIRequest
		wantMethod string
		wantBody   string
	}{
		{
			name: "default get",
			build: func() *CustomAPIRequest {
				return newRequest("https://example.com")
			},
			wantMethod: http.MethodGet,
		},
		{
			name: "string body defaults to post",
			build: func() *CustomAPIRequest {
				return withStringBody("payload", newRequest("https://example.com"))
			},
			wantMethod: http.MethodPost,
			wantBody:   "payload",
		},
		{
			name: "explicit put with body",
			build: func() *CustomAPIRequest {
				req := newRequest("https://example.com")
				req = withMethod("PUT", req)
				return withStringBody("payload", req)
			},
			wantMethod: http.MethodPut,
			wantBody:   "payload",
		},
		{
			name: "explicit delete without body",
			build: func() *CustomAPIRequest {
				return withMethod("DELETE", newRequest("https://example.com"))
			},
			wantMethod: http.MethodDelete,
		},
		{
			name: "lowercase method normalized",
			build: func() *CustomAPIRequest {
				return withMethod("patch", newRequest("https://example.com"))
			},
			wantMethod: http.MethodPatch,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := tt.build()
			if err := req.initialize(); err != nil {
				t.Fatalf("initialize request: %v", err)
			}

			if got := req.httpRequest.Method; got != tt.wantMethod {
				t.Fatalf("method = %q, want %q", got, tt.wantMethod)
			}

			if tt.wantBody != "" {
				body, err := io.ReadAll(req.httpRequest.Body)
				if err != nil {
					t.Fatalf("read body: %v", err)
				}
				if got := string(body); got != tt.wantBody {
					t.Fatalf("body = %q, want %q", got, tt.wantBody)
				}
			}
		})
	}
}

func TestCustomAPIWithMethodTemplatePipeline(t *testing.T) {
	compiled, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ $request := newRequest "https://example.com" | withMethod "PUT" | withStringBody "payload" }}{{ $request.Method }}`,
	)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}

	var output strings.Builder
	if err := compiled.Execute(&output, nil); err != nil {
		t.Fatalf("execute template: %v", err)
	}

	if got := output.String(); got != "PUT" {
		t.Fatalf("method = %q, want %q", got, "PUT")
	}
}

func TestFetchAndRenderCustomAPINon2xxEmptyRenderedContentIsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"code":"server_error","message":"internal upstream detail"}`))
	}))
	defer server.Close()

	req := newTestCustomAPIRequest(t, server.URL)

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`<p>{{ .JSON.String "text" }}</p>`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	rendered, err := fetchAndRenderCustomAPIRequest(
		context.Background(),
		req,
		nil,
		nil,
		compiledTemplate,
	)
	if err == nil {
		t.Fatal("expected unhandled 500 response to return an error")
	}

	if rendered != "" {
		t.Fatalf("expected no rendered content, got %q", rendered)
	}

	if got := err.Error(); got != "unexpected HTTP status 500 Internal Server Error" {
		t.Fatalf("unexpected error: %q", got)
	}

	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected structured HTTP status error, got %T: %v", err, err)
	}

	if statusErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status code = %d, want %d", statusErr.StatusCode, http.StatusInternalServerError)
	}

	if got := classifyRefreshFailure(err); got != refreshFailureTransient {
		t.Fatalf("failure class = %q, want %q", got, refreshFailureTransient)
	}

	if strings.Contains(err.Error(), "internal upstream detail") {
		t.Fatalf("upstream response body leaked into error: %q", err)
	}
}

func TestFetchAndRenderCustomAPINon2xxVisibleRenderedContentRemainsAvailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
	}))
	defer server.Close()

	req := newTestCustomAPIRequest(t, server.URL)

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`<p>{{ .Response.StatusCode }}: {{ .JSON.String "message" }}</p>`,
	)
	if err != nil {
		t.Fatalf("compile template: %v", err)
	}

	rendered, err := fetchAndRenderCustomAPIRequest(
		context.Background(),
		req,
		nil,
		nil,
		compiledTemplate,
	)
	if err != nil {
		t.Fatalf("expected explicitly rendered non-2xx response to remain available: %v", err)
	}

	if !strings.Contains(string(rendered), "404: not found") {
		t.Fatalf("unexpected rendered content: %q", rendered)
	}
}

func TestCustomAPIHTMLHasVisibleText(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "empty", value: "", want: false},
		{name: "whitespace", value: " \n\t ", want: false},
		{name: "empty markup", value: `<p class="size-h4"></p>`, want: false},
		{name: "nested empty markup", value: `<div><span> </span></div>`, want: false},
		{name: "visible text", value: `<p>Provider unavailable</p>`, want: true},
		{name: "nested visible text", value: `<div><span>HTTP 500</span></div>`, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := customAPIHTMLHasVisibleText(tt.value); got != tt.want {
				t.Fatalf("customAPIHTMLHasVisibleText(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestFetchCustomAPIResponseEmptyNon2xxPreservesStatusIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	req := &CustomAPIRequest{URL: server.URL}
	if err := req.initialize(); err != nil {
		t.Fatalf("initialize request: %v", err)
	}

	_, err := fetchCustomAPIResponse(context.Background(), req)
	if err == nil {
		t.Fatal("expected empty non-2xx response to fail")
	}

	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected structured HTTP status error, got %T: %v", err, err)
	}

	if statusErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf(
			"status code = %d, want %d",
			statusErr.StatusCode,
			http.StatusTooManyRequests,
		)
	}

	if classifyRefreshFailure(err) != refreshFailureRateLimited {
		t.Fatalf(
			"failure class = %q, want %q",
			classifyRefreshFailure(err),
			refreshFailureRateLimited,
		)
	}
}

func TestFetchCustomAPIResponseInvalidJSONNon2xxPreservesStatusIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer server.Close()

	req := &CustomAPIRequest{URL: server.URL}
	if err := req.initialize(); err != nil {
		t.Fatalf("initialize request: %v", err)
	}

	_, err := fetchCustomAPIResponse(context.Background(), req)
	if err == nil {
		t.Fatal("expected invalid JSON non-2xx response to fail")
	}

	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected structured HTTP status error, got %T: %v", err, err)
	}

	if statusErr.StatusCode != http.StatusBadGateway {
		t.Fatalf(
			"status code = %d, want %d",
			statusErr.StatusCode,
			http.StatusBadGateway,
		)
	}

	if classifyRefreshFailure(err) != refreshFailureTransient {
		t.Fatalf(
			"failure class = %q, want %q",
			classifyRefreshFailure(err),
			refreshFailureTransient,
		)
	}
}

func TestStatusBarCustomAPIContract(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantItems []statusBarCustomAPIItem
		wantErr   string
	}{
		{
			name: "complete item",
			body: `{"items":[{"icon1":"away.png","url":"https://example.com/game","line1":"UNT 13 · IU 24","line2":"11:40 - 3rd Quarter","icon2":"home.png"}]}`,
			wantItems: []statusBarCustomAPIItem{
				{
					Icon1: "away.png",
					URL:   "https://example.com/game",
					Line1: "UNT 13 · IU 24",
					Line2: "11:40 - 3rd Quarter",
					Icon2: "home.png",
				},
			},
		},
		{
			name:      "empty items",
			body:      `{"items":[]}`,
			wantItems: []statusBarCustomAPIItem{},
		},
		{
			name: "minimal item",
			body: `{"items":[{"line1":"OSU 28 · MICH 0"}]}`,
			wantItems: []statusBarCustomAPIItem{
				{Line1: "OSU 28 · MICH 0"},
			},
		},
		{
			name: "preserves order",
			body: `{"items":[{"line1":"first"},{"line1":"second"},{"line1":"third"}]}`,
			wantItems: []statusBarCustomAPIItem{
				{Line1: "first"},
				{Line1: "second"},
				{Line1: "third"},
			},
		},
		{
			name:    "missing items",
			body:    `{}`,
			wantErr: "status-bar custom API response must contain only the items field",
		},
		{
			name:    "unknown root field",
			body:    `{"items":[],"generated_at":"now"}`,
			wantErr: "status-bar custom API response must contain only the items field",
		},
		{
			name:    "items not array",
			body:    `{"items":{}}`,
			wantErr: "status-bar custom API items must be an array",
		},
		{
			name:    "missing line1",
			body:    `{"items":[{"line2":"Live"}]}`,
			wantErr: "status-bar custom API item 0 is missing required field line1",
		},
		{
			name:    "blank line1",
			body:    `{"items":[{"line1":"   "}]}`,
			wantErr: "status-bar custom API item 0 field line1 must not be empty",
		},
		{
			name:    "null line1",
			body:    `{"items":[{"line1":null}]}`,
			wantErr: "status-bar custom API item 0 field line1 must be a string",
		},
		{
			name:    "numeric line1",
			body:    `{"items":[{"line1":123}]}`,
			wantErr: "status-bar custom API item 0 field line1 must be a string",
		},
		{
			name:    "null optional string",
			body:    `{"items":[{"line1":"game","icon1":null}]}`,
			wantErr: "status-bar custom API item 0 field icon1 must be a string",
		},
		{
			name:    "numeric optional string",
			body:    `{"items":[{"line1":"game","line2":42}]}`,
			wantErr: "status-bar custom API item 0 field line2 must be a string",
		},
		{
			name:    "unknown item field",
			body:    `{"items":[{"line1":"game","league":"ncaaf"}]}`,
			wantErr: `status-bar custom API item 0 contains unsupported field "league"`,
		},
		{
			name:    "trailing JSON",
			body:    `{"items":[]}{"items":[]}`,
			wantErr: "invalid response JSON",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()

			request := &CustomAPIRequest{
				URL: server.URL,
			}

			if err := request.initialize(); err != nil {
				t.Fatalf("request.initialize() error = %v", err)
			}

			items, err := fetchStatusBarCustomAPIItems(context.Background(), request)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("fetchStatusBarCustomAPIItems() error = nil, want %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf(
						"fetchStatusBarCustomAPIItems() error = %q, want containing %q",
						err.Error(),
						tt.wantErr,
					)
				}
				return
			}

			if err != nil {
				t.Fatalf("fetchStatusBarCustomAPIItems() error = %v", err)
			}

			if !reflect.DeepEqual(items, tt.wantItems) {
				t.Fatalf(
					"fetchStatusBarCustomAPIItems() items = %#v, want %#v",
					items,
					tt.wantItems,
				)
			}
		})
	}
}

func TestStatusBarCustomAPICompactStaleFallbackAndRecovery(t *testing.T) {
	responseBody := `{"items":[{"line1":"first"}]}`
	statusCode := http.StatusOK

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(statusCode)

		if responseBody != "" {
			_, _ = w.Write([]byte(responseBody))
		}
	}))
	defer server.Close()

	widget := &customAPIWidget{
		CustomAPIRequest:     newTestCustomAPIRequest(t, server.URL),
		statusBarCompactMode: true,
	}

	widget.update(context.Background())

	if widget.Stale {
		t.Fatal("compact widget should not be stale after successful refresh")
	}
	if widget.LastSuccessfulUpdate.IsZero() {
		t.Fatal("expected compact successful refresh timestamp")
	}
	if len(widget.StatusBarCompactItems) != 1 {
		t.Fatalf("compact item count = %d, want 1", len(widget.StatusBarCompactItems))
	}

	firstItems := append([]statusBarCustomAPIItem(nil), widget.StatusBarCompactItems...)
	firstSuccessfulUpdate := widget.LastSuccessfulUpdate

	statusCode = http.StatusNotFound
	responseBody = ""

	widget.update(context.Background())

	if !widget.Stale {
		t.Fatal("expected compact widget to be stale after failed refresh")
	}
	if !reflect.DeepEqual(widget.StatusBarCompactItems, firstItems) {
		t.Fatalf("failed compact refresh replaced last-known-good items: got %#v, want %#v", widget.StatusBarCompactItems, firstItems)
	}
	if !widget.LastSuccessfulUpdate.Equal(firstSuccessfulUpdate) {
		t.Fatalf("failed compact refresh changed last successful timestamp: got %v, want %v", widget.LastSuccessfulUpdate, firstSuccessfulUpdate)
	}
	if widget.Error == nil {
		t.Fatal("expected compact widget error after failed refresh")
	}
	if !widget.refreshDegraded {
		t.Fatal("expected compact widget to enter degraded refresh state")
	}
	if widget.refreshFailureClass != refreshFailureRequest {
		t.Fatalf("compact failure class = %q, want %q", widget.refreshFailureClass, refreshFailureRequest)
	}
	if widget.refreshFailureCount != 1 {
		t.Fatalf("compact failure count = %d, want 1", widget.refreshFailureCount)
	}

	time.Sleep(time.Millisecond)

	statusCode = http.StatusOK
	responseBody = `{"items":[{"line1":"second"}]}`

	widget.update(context.Background())

	if widget.Stale {
		t.Fatal("expected compact stale state to clear after recovery")
	}
	if widget.Error != nil {
		t.Fatalf("expected compact error to clear after recovery, got %v", widget.Error)
	}
	if widget.refreshDegraded {
		t.Fatal("expected compact degraded state to clear after recovery")
	}
	if widget.refreshFailureCount != 0 {
		t.Fatalf("compact failure count = %d, want 0 after recovery", widget.refreshFailureCount)
	}
	if widget.refreshFailureClass != refreshFailureUnknown {
		t.Fatalf("compact failure class = %q, want %q after recovery", widget.refreshFailureClass, refreshFailureUnknown)
	}
	if !widget.LastSuccessfulUpdate.After(firstSuccessfulUpdate) {
		t.Fatalf("expected compact successful timestamp to advance: first=%v recovered=%v", firstSuccessfulUpdate, widget.LastSuccessfulUpdate)
	}
	if reflect.DeepEqual(widget.StatusBarCompactItems, firstItems) {
		t.Fatal("expected recovered compact refresh to replace last-known-good items")
	}
}

func TestStatusBarCustomAPICompactInitialFailureHasNoStaleFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	widget := &customAPIWidget{
		CustomAPIRequest:     newTestCustomAPIRequest(t, server.URL),
		statusBarCompactMode: true,
	}

	widget.update(context.Background())

	if widget.Stale {
		t.Fatal("initial compact failure must not be stale without last-known-good content")
	}
	if !widget.LastSuccessfulUpdate.IsZero() {
		t.Fatalf("initial compact failure unexpectedly recorded successful timestamp: %v", widget.LastSuccessfulUpdate)
	}
	if widget.Error == nil {
		t.Fatal("expected compact widget error after initial failure")
	}
	if !widget.refreshDegraded {
		t.Fatal("expected initial compact failure to enter degraded refresh state")
	}
	if widget.refreshFailureClass != refreshFailureRequest {
		t.Fatalf("compact failure class = %q, want %q", widget.refreshFailureClass, refreshFailureRequest)
	}
	if widget.refreshFailureCount != 1 {
		t.Fatalf("compact failure count = %d, want 1", widget.refreshFailureCount)
	}
}

func TestStatusBarCustomAPICompactInitialization(t *testing.T) {
	tests := []struct {
		name      string
		configure func(*customAPIWidget)
		wantErr   string
	}{
		{
			name: "minimal configuration accepted",
		},
		{
			name:      "omitted primary request rejected",
			configure: func(widget *customAPIWidget) { widget.CustomAPIRequest = nil },
			wantErr:   "url is required for compact custom-api",
		},
		{
			name:      "empty primary URL rejected",
			configure: func(widget *customAPIWidget) { widget.CustomAPIRequest.URL = "" },
			wantErr:   "url is required for compact custom-api",
		},
		{
			name: "subrequests rejected",
			configure: func(widget *customAPIWidget) {
				widget.Subrequests = customAPISubrequests{
					"other": &CustomAPIRequest{URL: "https://example.com"},
				}
			},
			wantErr: "subrequests are not supported inside a status-bar",
		},
		{
			name: "options rejected",
			configure: func(widget *customAPIWidget) {
				widget.Options = customAPIOptions{
					"key": "value",
				}
			},
			wantErr: "options are not supported inside a status-bar",
		},
		{
			name: "template rejected",
			configure: func(widget *customAPIWidget) {
				widget.Template = "{{ .JSON.String \"name\" }}"
			},
			wantErr: "template is not supported inside a status-bar",
		},
		{
			name: "expanded template rejected",
			configure: func(widget *customAPIWidget) {
				widget.ExpandedTemplate = `{{ .JSON.String "details" }}`
			},
			wantErr: "expanded-template is not supported inside a status-bar",
		},
		{
			name: "skip json validation rejected",
			configure: func(widget *customAPIWidget) {
				widget.SkipJSONValidation = true
			},
			wantErr: "skip-json-validation is not supported inside a status-bar",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			widget := &customAPIWidget{
				CustomAPIRequest: &CustomAPIRequest{
					URL: "https://example.com",
				},
				statusBarCompactMode: true,
			}

			if tt.configure != nil {
				tt.configure(widget)
			}

			err := widget.initialize()

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("initialize() error = %v, want nil", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("initialize() error = nil, want %q", tt.wantErr)
			}

			if err.Error() != tt.wantErr {
				t.Fatalf("initialize() error = %q, want %q", err.Error(), tt.wantErr)
			}
		})
	}
}

// Missing compact requests must become widget-local configuration diagnostics,
// including when HTTP defaults are applied before initialization. Ordinary
// template-only Custom API widgets deliberately retain their optional URL.
func TestConfigCustomAPIMissingRequest(t *testing.T) {
	const defaults = "widget-defaults:\n  global:\n    timeout: 9s\n    allow-insecure: true\n    headers:\n      X-Test: fixture\n"
	const pages = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: custom-api\n            template: Static content\n"
	if _, err := newConfigFromYAML([]byte(defaults + pages)); err != nil {
		t.Fatalf("ordinary template-only widget rejected: %v", err)
	}
	for _, fixture := range []struct {
		name, source string
		line         int
	}{
		{"footer", "footer-micro-widgets:\n  left:\n    - type: custom-api\n      position: 1\n    - type: clock\n      position: 2\n" + pages, 9},
		{"status-bar", "pages:\n  - name: Home\n    head-widgets:\n      - type: status-bar\n        widgets:\n          - type: custom-api\n          - type: clock\n    columns:\n      - size: full\n", 12},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "glance.yml")
			writeConfigTestFile(t, path, defaults+fixture.source)
			parsed, err := parseYAMLIncludesWithSources(path)
			if err != nil {
				t.Fatal(err)
			}
			compiled, err := newConfigFromParsedYAML(parsed)
			if err != nil {
				t.Fatalf("invalid child must be recoverable: %v", err)
			}
			if len(compiled.recoverableErrors) != 1 || !strings.Contains(compiled.recoverableErrors[0].Error(), "url is required for compact custom-api") {
				t.Fatalf("expected one compact URL diagnostic, got %v", compiled.recoverableErrors)
			}
			issues := configValidationIssues(compiled)
			var diagnostic *configDiagnostic
			if len(issues) != 1 || !errors.As(issues[0], &diagnostic) || diagnostic.Line != fixture.line {
				t.Fatalf("strict validation lost the child source diagnostic: %v", issues)
			}
			children := compiled.FooterMicroWidgets.Left
			if fixture.name == "status-bar" {
				bar, ok := compiled.Pages[0].HeadWidgets[0].(*statusBarWidget)
				if !ok {
					t.Fatal("status bar did not survive invalid child")
				}
				children = bar.Widgets
			}
			if len(children) != 2 {
				t.Fatalf("children = %d, want 2", len(children))
			}
			if _, ok := children[0].(*invalidConfiguredMicroWidget); !ok {
				t.Fatalf("invalid child type = %T", children[0])
			}
			if _, ok := children[1].(*microClock); !ok {
				t.Fatalf("valid clock sibling type = %T", children[1])
			}
		})
	}
}

func TestFetchAndRenderCustomAPIRequestProxyURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":"ok"}`))
	}))
	defer server.Close()

	primaryReq := newTestCustomAPIRequest(t, server.URL)
	const rawURL = "http://media.internal:8080/image.jpg?token=fake-secret"

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ proxyURL "` + rawURL + `" }}`,
	)
	if err != nil {
		t.Fatalf("compile template with proxyURL: %v", err)
	}

	t.Run("provider replaces URL at runtime", func(t *testing.T) {
		var received string
		providers := &widgetProviders{
			resourceProxyURL: func(value string) (string, error) {
				received = value
				return "/glance/api/resource-proxy/opaque-id", nil
			},
		}

		rendered, err := fetchAndRenderCustomAPIRequest(
			context.Background(),
			primaryReq,
			nil,
			nil,
			compiledTemplate,
			providers,
		)
		if err != nil {
			t.Fatalf("fetchAndRenderCustomAPIRequest() error = %v", err)
		}
		if received != rawURL {
			t.Fatalf("resource proxy resolver received %q, want %q", received, rawURL)
		}
		if got := string(rendered); got != "/glance/api/resource-proxy/opaque-id" {
			t.Fatalf("rendered proxy URL = %q", got)
		}
	})

	t.Run("missing provider preserves URL", func(t *testing.T) {
		rendered, err := fetchAndRenderCustomAPIRequest(
			context.Background(),
			primaryReq,
			nil,
			nil,
			compiledTemplate,
		)
		if err != nil {
			t.Fatalf("fetchAndRenderCustomAPIRequest() error = %v", err)
		}
		if got := string(rendered); got != rawURL {
			t.Fatalf("rendered URL = %q, want unchanged %q", got, rawURL)
		}
	})
}

func TestCustomAPINumericConversions(t *testing.T) {
	tests := []struct {
		name      string
		value     any
		wantFloat float64
		wantInt   int
	}{
		{"int", 12, 12, 12},
		{"int64", int64(13), 13, 13},
		{"uint", uint(14), 14, 14},
		{"uint64", uint64(15), 15, 15},
		{"float32", float32(12.5), 12.5, 12},
		{"float64", 12.75, 12.75, 12},
		{"negative truncates toward zero", -12.75, -12.75, -12},
		{"numeric string", " 12.75 ", 12.75, 12},
		{"percentage", "82.5%", 82.5, 82},
		{"percentage whitespace", " 82.5% ", 82.5, 82},
		{"negative percentage", "-82.5%", -82.5, -82},
		{"gjson number", gjson.Parse(`42.5`), 42.5, 42},
		{"gjson string", gjson.Parse(`"42.5%"`), 42.5, 42},
		{"decorated gjson", decoratedGJSONResult{gjson.Parse(`"42.5%"`)}, 42.5, 42},
		{"decorated gjson pointer", &decoratedGJSONResult{gjson.Parse(`"42.5%"`)}, 42.5, 42},
		{"invalid", "nope", 0, 0},
		{"empty", "", 0, 0},
		{"nil", nil, 0, 0},
		{"nil decorated gjson pointer", (*decoratedGJSONResult)(nil), 0, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := customAPIToFloat(tt.value); got != tt.wantFloat {
				t.Fatalf("customAPIToFloat(%#v)=%v want=%v", tt.value, got, tt.wantFloat)
			}
			if got := customAPIToInt(tt.value); got != tt.wantInt {
				t.Fatalf("customAPIToInt(%#v)=%v want=%v", tt.value, got, tt.wantInt)
			}
		})
	}
}

func TestDecoratedGJSONNumericConversions(t *testing.T) {
	r := decoratedGJSONResult{gjson.Parse(`{"usage":"82.5%","negative":"-12.75","number":42.5}`)}

	tests := []struct {
		key       string
		wantFloat float64
		wantInt   int
	}{
		{"usage", 82.5, 82},
		{"negative", -12.75, -12},
		{"number", 42.5, 42},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			if got := r.Float(tt.key); got != tt.wantFloat {
				t.Fatalf("Float(%q)=%v want=%v", tt.key, got, tt.wantFloat)
			}
			if got := r.Int(tt.key); got != tt.wantInt {
				t.Fatalf("Int(%q)=%v want=%v", tt.key, got, tt.wantInt)
			}
		})
	}
}

func TestCustomAPINumericConversionsThroughTemplateSurface(t *testing.T) {
	compiled, err := template.New("").Funcs(customAPITemplateFuncs).Parse(
		`{{ toFloat "82.5%" }}|{{ toInt "-12.75" }}|{{ .JSON.Float "usage" }}|{{ .JSON.Int "negative" }}`,
	)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}

	data := struct {
		JSON decoratedGJSONResult
	}{
		JSON: decoratedGJSONResult{gjson.Parse(`{"usage":"42.5%","negative":"-8.75"}`)},
	}

	var output strings.Builder
	if err := compiled.Execute(&output, data); err != nil {
		t.Fatalf("execute template: %v", err)
	}

	if got, want := output.String(), "82.5|-12|42.5|-8"; got != want {
		t.Fatalf("output=%q want=%q", got, want)
	}
}
