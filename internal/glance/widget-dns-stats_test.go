package glance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type dnsStatsRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f dnsStatsRoundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestFetchAdguardStatsZeroGraphMaximum(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/control/stats" {
			t.Fatalf("unexpected request path: %q", request.URL.Path)
		}

		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{
			"num_dns_queries": 100,
			"dns_queries": [],
			"num_blocked_filtering": 0,
			"blocked_filtering": [],
			"avg_processing_time": 0.00021,
			"top_blocked_domains": []
		}`)
	}))
	defer server.Close()

	stats, err := fetchAdguardStats(
		context.Background(),
		server.URL,
		false,
		0,
		"username",
		"password",
		false,
	)
	if err != nil {
		t.Fatalf("fetchAdguardStats returned error: %v", err)
	}

	if stats.TotalQueries != 100 {
		t.Fatalf("unexpected total queries: got %d, want 100", stats.TotalQueries)
	}

	if diff := stats.ResponseTime - 0.21; diff < -0.000001 || diff > 0.000001 {
		t.Fatalf("unexpected response time: got %vms, want approximately 0.21ms", stats.ResponseTime)
	}

	widget := &dnsStatsWidget{
		Service:    dnsServiceAdguard,
		URL:        server.URL,
		HourFormat: "24h",
		HideGraph:  true,
	}
	if err := widget.initialize(); err != nil {
		t.Fatalf("initialize AdGuard widget: %v", err)
	}
	widget.update(context.Background())

	if widget.Stats == nil {
		t.Fatal("AdGuard widget stats were not populated")
	}

	rendered := string(widget.Render())

	if !strings.Contains(rendered, "0.21ms") {
		t.Fatalf("rendered AdGuard latency missing 0.21ms: %s", rendered)
	}
	if !strings.Contains(rendered, "LATENCY") {
		t.Fatalf("rendered AdGuard latency missing LATENCY label: %s", rendered)
	}
	if strings.Contains(rendered, "DOMAINS") {
		t.Fatalf("rendered AdGuard latency unexpectedly fell back to DOMAINS: %s", rendered)
	}

	for i := range stats.Series {
		if stats.Series[i].PercentTotal != 0 {
			t.Fatalf(
				"series %d has unexpected percent total: got %d, want 0",
				i,
				stats.Series[i].PercentTotal,
			)
		}
	}
}

func TestDNSStatsFormattedResponseTime(t *testing.T) {
	tests := []struct {
		name string
		ms   float64
		want string
	}{
		{name: "sub-millisecond", ms: 0.21, want: "0.21"},
		{name: "whole millisecond", ms: 1, want: "1"},
		{name: "fractional milliseconds preserve truncation", ms: 1.9, want: "1"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stats := &dnsStats{ResponseTime: test.ms}
			if got := stats.FormattedResponseTime(); got != test.want {
				t.Fatalf("formatted response time: got %q, want %q", got, test.want)
			}
		})
	}
}

func TestFetchPihole5StatsZeroGraphMaximum(t *testing.T) {
	queries := make([]string, 0, 144)
	blocked := make([]string, 0, 144)

	for i := range 144 {
		timestamp := int64(1_700_000_000 + i*600)
		queries = append(queries, fmt.Sprintf("%q:0", fmt.Sprint(timestamp)))
		blocked = append(blocked, fmt.Sprintf("%q:0", fmt.Sprint(timestamp)))
	}

	responseBody := fmt.Sprintf(`{
		"dns_queries_today": 100,
		"domains_over_time": {%s},
		"ads_blocked_today": 0,
		"ads_over_time": {%s},
		"ads_percentage_today": 0,
		"top_ads": {},
		"domains_being_blocked": 1000
	}`, strings.Join(queries, ","), strings.Join(blocked, ","))

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/admin/api.php" {
			t.Fatalf("unexpected request path: %q", request.URL.Path)
		}

		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, responseBody)
	}))
	defer server.Close()

	stats, err := fetchPihole5Stats(
		context.Background(),
		server.URL,
		false,
		0,
		"test-token",
		false,
	)
	if err != nil {
		t.Fatalf("fetchPihole5Stats returned error: %v", err)
	}

	if stats.TotalQueries != 100 {
		t.Fatalf("unexpected total queries: got %d, want 100", stats.TotalQueries)
	}

	for i := range stats.Series {
		if stats.Series[i].PercentTotal != 0 {
			t.Fatalf(
				"series %d has unexpected percent total: got %d, want 0",
				i,
				stats.Series[i].PercentTotal,
			)
		}
	}
}

func TestFetchPihole5StatsZeroBlockedQueriesTopDomains(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/admin/api.php" {
			t.Fatalf("unexpected request path: %q", request.URL.Path)
		}

		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{
			"dns_queries_today": 100,
			"domains_over_time": {},
			"ads_blocked_today": 0,
			"ads_over_time": {},
			"ads_percentage_today": 0,
			"top_ads": {
				"example.test": 10
			},
			"domains_being_blocked": 1000
		}`)
	}))
	defer server.Close()

	stats, err := fetchPihole5Stats(
		context.Background(),
		server.URL,
		false,
		0,
		"test-token",
		true,
	)
	if err != nil {
		t.Fatalf("fetchPihole5Stats returned error: %v", err)
	}

	if len(stats.TopBlockedDomains) != 1 {
		t.Fatalf(
			"unexpected top blocked domain count: got %d, want 1",
			len(stats.TopBlockedDomains),
		)
	}

	if stats.TopBlockedDomains[0].Domain != "example.test" {
		t.Fatalf(
			"unexpected top blocked domain: got %q, want %q",
			stats.TopBlockedDomains[0].Domain,
			"example.test",
		)
	}

	if stats.TopBlockedDomains[0].PercentBlocked != 0 {
		t.Fatalf(
			"unexpected blocked percentage: got %d, want 0",
			stats.TopBlockedDomains[0].PercentBlocked,
		)
	}
}

func TestFetchPiholeStatsZeroGraphMaximum(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")

		switch request.URL.Path {
		case "/api/auth":
			if request.Method != http.MethodGet {
				t.Fatalf("unexpected authentication request method: %q", request.Method)
			}

			if request.Header.Get("x-ftl-sid") != "test-session" {
				t.Fatalf(
					"unexpected Pi-hole session header: got %q, want %q",
					request.Header.Get("x-ftl-sid"),
					"test-session",
				)
			}

			_, _ = io.WriteString(writer, `{}`)

		case "/api/stats/summary":
			if request.Header.Get("x-ftl-sid") != "test-session" {
				t.Fatalf(
					"unexpected Pi-hole session header: got %q, want %q",
					request.Header.Get("x-ftl-sid"),
					"test-session",
				)
			}

			_, _ = io.WriteString(writer, `{
				"queries": {
					"total": 100,
					"blocked": 0,
					"percent_blocked": 0
				},
				"gravity": {
					"domains_being_blocked": 1000
				}
			}`)

		case "/api/history":
			if request.Header.Get("x-ftl-sid") != "test-session" {
				t.Fatalf(
					"unexpected Pi-hole session header: got %q, want %q",
					request.Header.Get("x-ftl-sid"),
					"test-session",
				)
			}

			_, _ = io.WriteString(writer, `{"history":[`)

			for i := range 145 {
				if i > 0 {
					_, _ = io.WriteString(writer, ",")
				}

				_, _ = fmt.Fprintf(
					writer,
					`{"timestamp":%d,"total":0,"blocked":0}`,
					1_700_000_000+i*600,
				)
			}

			_, _ = io.WriteString(writer, `]}`)

		default:
			t.Fatalf("unexpected request path: %q", request.URL.Path)
		}
	}))
	defer server.Close()

	stats, sessionID, err := fetchPiholeStats(
		context.Background(),
		server.URL,
		false,
		0,
		"password",
		"test-session",
		true,
		false,
	)
	if err != nil {
		t.Fatalf("fetchPiholeStats returned error: %v", err)
	}

	if sessionID != "test-session" {
		t.Fatalf(
			"unexpected session ID: got %q, want %q",
			sessionID,
			"test-session",
		)
	}

	if stats.TotalQueries != 100 {
		t.Fatalf("unexpected total queries: got %d, want 100", stats.TotalQueries)
	}

	for i := range stats.Series {
		if stats.Series[i].PercentTotal != 0 {
			t.Fatalf(
				"series %d has unexpected percent total: got %d, want 0",
				i,
				stats.Series[i].PercentTotal,
			)
		}
	}
}

func TestFetchPiholeStatsZeroBlockedQueriesTopDomains(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")

		switch request.URL.Path {
		case "/api/auth":
			if request.Method != http.MethodGet {
				t.Fatalf("unexpected authentication request method: %q", request.Method)
			}

			if request.Header.Get("x-ftl-sid") != "test-session" {
				t.Fatalf(
					"unexpected Pi-hole session header: got %q, want %q",
					request.Header.Get("x-ftl-sid"),
					"test-session",
				)
			}

			_, _ = io.WriteString(writer, `{}`)

		case "/api/stats/summary":
			if request.Header.Get("x-ftl-sid") != "test-session" {
				t.Fatalf(
					"unexpected Pi-hole session header: got %q, want %q",
					request.Header.Get("x-ftl-sid"),
					"test-session",
				)
			}

			_, _ = io.WriteString(writer, `{
				"queries": {
					"total": 100,
					"blocked": 0,
					"percent_blocked": 0
				},
				"gravity": {
					"domains_being_blocked": 1000
				}
			}`)

		case "/api/stats/top_domains":
			if request.URL.Query().Get("blocked") != "true" {
				t.Fatalf(
					"unexpected blocked query parameter: got %q, want %q",
					request.URL.Query().Get("blocked"),
					"true",
				)
			}

			if request.Header.Get("x-ftl-sid") != "test-session" {
				t.Fatalf(
					"unexpected Pi-hole session header: got %q, want %q",
					request.Header.Get("x-ftl-sid"),
					"test-session",
				)
			}

			_, _ = io.WriteString(writer, `{
				"domains": [
					{
						"domain": "example.test",
						"count": 10
					}
				],
				"total_queries": 100,
				"blocked_queries": 0,
				"took": 0
			}`)

		default:
			t.Fatalf("unexpected request path: %q", request.URL.Path)
		}
	}))
	defer server.Close()

	stats, sessionID, err := fetchPiholeStats(
		context.Background(),
		server.URL,
		false,
		0,
		"password",
		"test-session",
		false,
		true,
	)
	if err != nil {
		t.Fatalf("fetchPiholeStats returned error: %v", err)
	}

	if sessionID != "test-session" {
		t.Fatalf(
			"unexpected session ID: got %q, want %q",
			sessionID,
			"test-session",
		)
	}

	if len(stats.TopBlockedDomains) != 1 {
		t.Fatalf(
			"unexpected top blocked domain count: got %d, want 1",
			len(stats.TopBlockedDomains),
		)
	}

	if stats.TopBlockedDomains[0].Domain != "example.test" {
		t.Fatalf(
			"unexpected top blocked domain: got %q, want %q",
			stats.TopBlockedDomains[0].Domain,
			"example.test",
		)
	}

	if stats.TopBlockedDomains[0].PercentBlocked != 0 {
		t.Fatalf(
			"unexpected blocked percentage: got %d, want 0",
			stats.TopBlockedDomains[0].PercentBlocked,
		)
	}
}

func TestFetchTechnitiumStatsZeroGraphMaximum(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/dashboard/stats/get" {
			t.Fatalf("unexpected request path: %q", request.URL.Path)
		}

		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{
			"response": {
				"stats": {
					"totalQueries": 100,
					"totalBlocked": 0,
					"blockedZones": 10,
					"blockListZones": 20
				},
				"mainChartData": {
					"datasets": [
						{
							"label": "Total",
							"data": []
						},
						{
							"label": "Blocked",
							"data": []
						}
					]
				},
				"topBlockedDomains": []
			}
		}`)
	}))
	defer server.Close()

	stats, err := fetchTechnitiumStats(
		context.Background(),
		server.URL,
		false,
		0,
		"test-token",
		false,
	)
	if err != nil {
		t.Fatalf("fetchTechnitiumStats returned error: %v", err)
	}

	if stats.TotalQueries != 100 {
		t.Fatalf("unexpected total queries: got %d, want 100", stats.TotalQueries)
	}

	for i := range stats.Series {
		if stats.Series[i].PercentTotal != 0 {
			t.Fatalf(
				"series %d has unexpected percent total: got %d, want 0",
				i,
				stats.Series[i].PercentTotal,
			)
		}
	}
}

func TestFetchPiholeSessionIDTransportErrorDoesNotExposeRequestURL(t *testing.T) {
	const (
		password = "super-secret-password"
		baseURL  = "https://example.com"
	)

	client := &http.Client{
		Transport: dnsStatsRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return nil, &url.Error{
				Op:  "Post",
				URL: request.URL.String() + "?token=super-secret-token",
				Err: errors.New("connection refused"),
			}
		}),
	}

	_, err := fetchPiholeSessionID(context.Background(), baseURL, client, password)
	if err == nil {
		t.Fatal("expected error")
	}

	message := err.Error()

	if strings.Contains(message, "super-secret-token") {
		t.Fatalf("error exposed sensitive query token: %q", message)
	}

	if strings.Contains(message, baseURL) {
		t.Fatalf("error exposed request URL: %q", message)
	}

	if strings.Contains(message, password) {
		t.Fatalf("error exposed authentication password: %q", message)
	}

	if !strings.Contains(message, "connection refused") {
		t.Fatalf("error did not preserve useful transport cause: %q", message)
	}
}

func TestFetchPiholeSessionIDAuthenticationFailureDoesNotExposeResponseMessage(t *testing.T) {
	const (
		password         = "super-secret-password"
		sensitiveMessage = "internal authentication detail that must not be logged"
	)

	client := &http.Client{
		Transport: dnsStatsRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Status:     "401 Unauthorized",
				Header:     make(http.Header),
				Body: io.NopCloser(strings.NewReader(
					`{"session":{"valid":false,"message":"` + sensitiveMessage + `"}}`,
				)),
				Request: request,
			}, nil
		}),
	}

	_, err := fetchPiholeSessionID(
		context.Background(),
		"https://example.com",
		client,
		password,
	)
	if err == nil {
		t.Fatal("expected error")
	}

	message := err.Error()

	if strings.Contains(message, sensitiveMessage) {
		t.Fatalf("error exposed authentication response message: %q", message)
	}

	if strings.Contains(message, password) {
		t.Fatalf("error exposed authentication password: %q", message)
	}

	const expected = "unexpected HTTP status 401 Unauthorized"
	if message != expected {
		t.Fatalf(
			"unexpected sanitized authentication error: got %q, want %q",
			message,
			expected,
		)
	}
}

func TestFetchPiholeSessionIDEmptySessionDoesNotExposeResponseMessage(t *testing.T) {
	const (
		password         = "super-secret-password"
		sensitiveMessage = "sensitive server-side authentication detail"
	)

	client := &http.Client{
		Transport: dnsStatsRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body: io.NopCloser(strings.NewReader(
					`{"session":{"sid":"","message":"` + sensitiveMessage + `"}}`,
				)),
				Request: request,
			}, nil
		}),
	}

	_, err := fetchPiholeSessionID(
		context.Background(),
		"https://example.com",
		client,
		password,
	)
	if err == nil {
		t.Fatal("expected error")
	}

	message := err.Error()

	if strings.Contains(message, sensitiveMessage) {
		t.Fatalf("error exposed authentication response message: %q", message)
	}

	if strings.Contains(message, password) {
		t.Fatalf("error exposed authentication password: %q", message)
	}

	if classifyRefreshFailure(err) != refreshFailureAuthentication || refreshFailureRetryable(err) {
		t.Fatalf("empty session classification: %s retryable=%t", classifyRefreshFailure(err), refreshFailureRetryable(err))
	}

	const expected = "authentication response returned empty session ID"
	if message != expected {
		t.Fatalf(
			"unexpected empty-session error: got %q, want %q",
			message,
			expected,
		)
	}
}

func TestFetchPiholeSessionIDCancellation(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCanceled := make(chan struct{})

	client := &http.Client{
		Transport: dnsStatsRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
			close(requestStarted)
			<-request.Context().Done()
			close(requestCanceled)
			return nil, request.Context().Err()
		}),
	}

	ctx, cancel := context.WithCancel(context.Background())

	result := make(chan error, 1)
	go func() {
		_, err := fetchPiholeSessionID(ctx, "https://example.com", client, "password")
		result <- err
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("Pi-hole authentication request did not start")
	}

	cancel()

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("expected canceled Pi-hole authentication request to return an error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation error, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Pi-hole authentication request did not stop after context cancellation")
	}

	select {
	case <-requestCanceled:
	case <-time.After(time.Second):
		t.Fatal("Pi-hole authentication transport did not observe cancellation")
	}
}

func TestCheckPiholeSessionIDIsValidCancellation(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCanceled := make(chan struct{})

	client := &http.Client{
		Transport: dnsStatsRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
			close(requestStarted)
			<-request.Context().Done()
			close(requestCanceled)
			return nil, request.Context().Err()
		}),
	}

	ctx, cancel := context.WithCancel(context.Background())

	result := make(chan error, 1)
	go func() {
		_, err := checkPiholeSessionIDIsValid(ctx, "https://example.com", client, "session-id")
		result <- err
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("Pi-hole session validation request did not start")
	}

	cancel()

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("expected canceled Pi-hole session validation request to return an error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation error, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Pi-hole session validation request did not stop after context cancellation")
	}

	select {
	case <-requestCanceled:
	case <-time.After(time.Second):
		t.Fatal("Pi-hole session validation transport did not observe cancellation")
	}
}

func TestDNSStatsHTTPClientTimeout(t *testing.T) {
	requestStarted := make(chan struct{})
	releaseRequest := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		close(requestStarted)
		<-releaseRequest
	}))
	defer server.Close()
	defer close(releaseRequest)

	timeout := durationField(50 * time.Millisecond)

	start := time.Now()
	_, err := fetchAdguardStats(
		context.Background(),
		server.URL,
		false,
		timeout,
		"username",
		"password",
		true,
	)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected DNS request to time out")
	}

	select {
	case <-requestStarted:
	default:
		t.Fatal("DNS timeout test request never reached server")
	}

	if elapsed >= time.Second {
		t.Fatalf("DNS timeout took %v, expected configured timeout to terminate request promptly", elapsed)
	}
}

func TestFetchPiholeSessionIDHTTPStatusPreservesIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth" {
			t.Fatalf("request path = %q, want /api/auth", r.URL.Path)
		}

		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"session":{"sid":""}}`))
	}))
	defer server.Close()

	_, err := fetchPiholeSessionID(
		context.Background(),
		server.URL,
		server.Client(),
		"password",
	)
	if err == nil {
		t.Fatal("expected authentication failure")
	}

	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected structured HTTP status error, got %T: %v", err, err)
	}

	if statusErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf(
			"status code = %d, want %d",
			statusErr.StatusCode,
			http.StatusUnauthorized,
		)
	}

	if classifyRefreshFailure(err) != refreshFailureAuthentication {
		t.Fatalf(
			"failure class = %q, want %q",
			classifyRefreshFailure(err),
			refreshFailureAuthentication,
		)
	}
}

func TestCheckPiholeSessionIDIsValidUnauthorizedIsProtocolResult(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth" {
			t.Fatalf("request path = %q, want /api/auth", r.URL.Path)
		}

		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	valid, err := checkPiholeSessionIDIsValid(
		context.Background(),
		server.URL,
		server.Client(),
		"expired-session",
	)
	if err != nil {
		t.Fatalf("401 session validation should be a protocol result: %v", err)
	}

	if valid {
		t.Fatal("401 session validation unexpectedly reported valid session")
	}
}

func TestCheckPiholeSessionIDIsValidUnexpectedStatusPreservesIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth" {
			t.Fatalf("request path = %q, want /api/auth", r.URL.Path)
		}

		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	_, err := checkPiholeSessionIDIsValid(
		context.Background(),
		server.URL,
		server.Client(),
		"session-id",
	)
	if err == nil {
		t.Fatal("expected unexpected session validation status to fail")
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

func TestParseBlockyMetrics(t *testing.T) {
	metrics := `# HELP blocky_query_total queries
blocky_query_total{client="a"} 80
blocky_query_total{client="b"} 20
blocky_response_total{reason="BLOCKED (CACHED)"} 25
blocky_request_duration_seconds_sum 5
blocky_denylist_cache_entries{group="default"} 1200
`
	totals, err := parseBlockyMetrics(metrics)
	if err != nil {
		t.Fatal(err)
	}
	if totals.TotalQueries != 100 || totals.BlockedQueries != 25 || totals.DurationSeconds != 5 || totals.DomainsBlocked != 1200 {
		t.Fatalf("unexpected totals: %+v", totals)
	}
}

func TestFetchBlockyStatsZeroQueries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "blocky_query_total 0\nblocky_request_duration_seconds_sum 0\n")
	}))
	defer server.Close()

	stats, err := fetchBlockyStats(context.Background(), server.URL, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if stats.BlockedPercent != 0 || stats.ResponseTime != 0 {
		t.Fatalf("zero-query stats must not divide by zero: %+v", stats)
	}
}

func TestFetchControldStatsZeroQueries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "time-series") {
			_, _ = io.WriteString(w, `{"success":true,"body":{"queries":[]}}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"body":{"queries":{}}}`)
	}))
	defer server.Close()

	stats, err := fetchControldStats(context.Background(), server.URL, false, 0, "test-token", false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalQueries != 0 || stats.BlockedPercent != 0 {
		t.Fatalf("unexpected zero-query stats: %+v", stats)
	}
}

func TestFetchControldStatsPopulated(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}

		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "time-series") {
			_, _ = io.WriteString(w, `{"success":true,"body":{"queries":[
				{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},
				{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}},
				{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},
				{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}},
				{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},
				{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}},
				{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},{"count":{"0":1,"1":3}},
				{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}},{"count":{"0":2,"1":2}}
			]}}`)
			return
		}

		_, _ = io.WriteString(w, `{"success":true,"body":{"queries":{
			"second.example":9,
			"first.example":18,
			"third.example":3
		}}}`)
	}))
	defer server.Close()

	stats, err := fetchControldStats(context.Background(), server.URL, false, 0, "test-token", false)
	if err != nil {
		t.Fatal(err)
	}

	if stats.TotalQueries != 96 || stats.BlockedQueries != 36 || stats.BlockedPercent != 37 {
		t.Fatalf("unexpected totals: %+v", stats)
	}

	if len(stats.TopBlockedDomains) != 3 {
		t.Fatalf("top blocked domains length = %d, want 3", len(stats.TopBlockedDomains))
	}
	if stats.TopBlockedDomains[0].Domain != "first.example" || stats.TopBlockedDomains[0].PercentBlocked != 50 {
		t.Fatalf("first top blocked domain = %+v", stats.TopBlockedDomains[0])
	}
	if stats.TopBlockedDomains[1].Domain != "second.example" || stats.TopBlockedDomains[1].PercentBlocked != 25 {
		t.Fatalf("second top blocked domain = %+v", stats.TopBlockedDomains[1])
	}

	for i := range dnsStatsBars {
		if stats.Series[i].Queries != 12 {
			t.Fatalf("series[%d].Queries = %d, want 12", i, stats.Series[i].Queries)
		}

		wantBlocked := 3
		if i%2 == 1 {
			wantBlocked = 6
		}
		if stats.Series[i].Blocked != wantBlocked {
			t.Fatalf("series[%d].Blocked = %d, want %d", i, stats.Series[i].Blocked, wantBlocked)
		}
		if stats.Series[i].PercentTotal != 100 {
			t.Fatalf("series[%d].PercentTotal = %d, want 100", i, stats.Series[i].PercentTotal)
		}
	}
}

func TestAdguardGraphTimeUnits(t *testing.T) {
	var response atomic.Value

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, response.Load().(string))
	}))
	defer server.Close()

	widget := &dnsStatsWidget{
		Service:    dnsServiceAdguard,
		URL:        server.URL,
		HourFormat: "24h",
	}
	if err := widget.initialize(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		units     string
		points    int
		queries   int
		blocked   int
		hideGraph bool
		wantGraph bool
	}{
		{"initial-hourly", "hours", 24, 10, 1, false, true},
		{"daily", "days", 30, 10, 1, false, false},
		{"hourly-recovery", "hours", 24, 10, 1, false, true},
		{"legacy-no-time-units", "", 24, 10, 1, false, true},
		{"daily-zero-queries", "days", 30, 0, 0, false, false},
		{"hourly-zero-queries", "hours", 24, 0, 0, false, true},
		{"explicitly-hidden", "hours", 24, 10, 1, true, false},
		{"explicitly-hidden-daily", "days", 30, 10, 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timeUnits := ""
			if tc.units != "" {
				timeUnits = fmt.Sprintf(`"time_units": %q,`, tc.units)
			}

			queries := strings.TrimSuffix(strings.Repeat(fmt.Sprintf("%d,", tc.queries), tc.points), ",")
			blocked := strings.TrimSuffix(strings.Repeat(fmt.Sprintf("%d,", tc.blocked), tc.points), ",")

			response.Store(fmt.Sprintf(`{
				%s
				"num_dns_queries": %d,
				"num_blocked_filtering": %d,
				"dns_queries": [%s],
				"blocked_filtering": [%s],
				"avg_processing_time": 0.00021,
				"top_blocked_domains": [{"ads.example": %d}]
			}`, timeUnits, tc.queries*tc.points, tc.blocked*tc.points, queries, blocked, tc.blocked*tc.points))

			widget.HideGraph = tc.hideGraph
			widget.update(context.Background())

			if widget.Stats == nil || widget.Error != nil {
				t.Fatalf("unexpected refresh result: %v", widget.Error)
			}

			if widget.HideGraph != tc.hideGraph {
				t.Fatal("refresh modified the configured hide-graph option")
			}

			stats := widget.Stats
			if stats.TotalQueries != tc.queries*tc.points ||
				stats.BlockedQueries != tc.blocked*tc.points ||
				stats.FormattedResponseTime() != "0.21" {
				t.Errorf("summary metrics changed: %+v", stats)
			}

			if tc.queries > 0 {
				if stats.BlockedPercent != 10 ||
					len(stats.TopBlockedDomains) != 1 ||
					stats.TopBlockedDomains[0].Domain != "ads.example" ||
					stats.TopBlockedDomains[0].PercentBlocked != 100 {
					t.Errorf("blocked statistics changed: %+v", stats)
				}
			}

			wantQueries, wantBlocked := 0, 0
			if tc.wantGraph {
				wantQueries = tc.queries * dnsStatsHoursPerBar
				wantBlocked = tc.blocked * dnsStatsHoursPerBar
			}

			for i, bar := range stats.Series {
				if bar.Queries != wantQueries || bar.Blocked != wantBlocked {
					t.Errorf("bar %d: queries=%d blocked=%d, want %d/%d", i, bar.Queries, bar.Blocked, wantQueries, wantBlocked)
				}
			}

			standard := string(widget.Render())
			expanded := string(widget.RenderExpanded())

			if strings.Contains(standard, `class="dns-stats-graph `) != tc.wantGraph {
				t.Errorf("standard graph visibility: want %t", tc.wantGraph)
			}

			if strings.Contains(expanded, `class="widget-expanded-dns-bars"`) != tc.wantGraph {
				t.Errorf("expanded graph visibility: want %t", tc.wantGraph)
			}

			wantNotice := tc.units == "days" && !tc.hideGraph
			for _, html := range []string{standard, expanded} {
				if strings.Contains(html, "AdGuard returned daily statistics") != wantNotice {
					t.Errorf("graph availability notice: want %t", wantNotice)
				}
			}

			if tc.queries > 0 {
				for _, html := range []string{standard, expanded} {
					if !strings.Contains(html, "ads.example") || !strings.Contains(html, "0.21ms") {
						t.Error("summary or blocked domains missing from rendered output")
					}
				}
			}
		})
	}
}

func TestFetchPiholeSessionIDPasswordJSONEncoding(t *testing.T) {
	for _, tc := range []struct {
		name     string
		password string
	}{
		{"ordinary", "ordinary-password"},
		{"quotes", `my"password`},
		{"backslashes", `my\password`},
		{"literal escape sequence", `my\npassword`},
		{"control characters", "my\npass\tword"},
		{"unicode", "pässwörd🔒"},
		{"empty", ""},
		{"JSON-like content", `pass","unexpected":"value`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/auth" {
					t.Error("unexpected authentication request method or path")
					w.WriteHeader(http.StatusBadRequest)
					return
				}

				if r.Header.Get("Content-Type") != "application/json" {
					t.Error("authentication request must use JSON")
					w.WriteHeader(http.StatusBadRequest)
					return
				}

				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error("could not read authentication request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}

				var payload map[string]string
				if err := json.Unmarshal(body, &payload); err != nil {
					t.Error("authentication request contains invalid JSON")
					w.WriteHeader(http.StatusBadRequest)
					return
				}

				password, exists := payload["password"]
				if !exists || len(payload) != 1 || password != tc.password {
					t.Error("authentication request did not preserve the exact password")
					w.WriteHeader(http.StatusBadRequest)
					return
				}

				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"session":{"sid":"fixture-session"}}`)
			}))
			defer server.Close()

			sid, err := fetchPiholeSessionID(
				context.Background(),
				server.URL,
				server.Client(),
				tc.password,
			)
			if err != nil {
				t.Fatalf("authentication failed: %v", err)
			}
			if sid != "fixture-session" {
				t.Fatal("unexpected authentication session ID")
			}
		})
	}
}

func TestFetchPiholeStatsHistoryLength(t *testing.T) {
	for _, tc := range []struct {
		name   string
		points int
		want   [dnsStatsBars]int
	}{
		{"empty", 0, [dnsStatsBars]int{}},
		{"single", 1, [dnsStatsBars]int{0, 0, 0, 0, 0, 0, 0, 10}},
		{"short", 24, [dnsStatsBars]int{0, 0, 0, 0, 0, 0, 60, 180}},
		{"complete", 144, [dnsStatsBars]int{180, 180, 180, 180, 180, 180, 180, 180}},
		{"normal-v6", 145, [dnsStatsBars]int{180, 180, 180, 180, 180, 180, 180, 180}},
		{"oversized", 150, [dnsStatsBars]int{180, 180, 180, 180, 180, 180, 180, 180}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")

				switch r.URL.Path {
				case "/api/stats/summary":
					_, _ = io.WriteString(w, `{"queries":{"total":100,"blocked":20,"percent_blocked":20},"gravity":{"domains_being_blocked":1000}}`)

				case "/api/history":
					type entry struct {
						Timestamp int64 `json:"timestamp"`
						Total     int   `json:"total"`
						Blocked   int   `json:"blocked"`
					}

					history := make([]entry, tc.points)
					for i := range history {
						history[i] = entry{
							Timestamp: 1700000000 + int64(i)*600,
							Total:     10,
							Blocked:   2,
						}

						// Old samples must not influence the displayed graph.
						if i < tc.points-144 {
							history[i].Total = 1000000
							history[i].Blocked = 1000000
						}
					}

					if err := json.NewEncoder(w).Encode(map[string]any{"history": history}); err != nil {
						t.Errorf("encoding history: %v", err)
					}

				default:
					t.Errorf("unexpected request path: %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			stats, _, err := fetchPiholeStats(
				context.Background(), server.URL, false, 0,
				"", "", true, false,
			)
			if err != nil {
				t.Fatalf("fetchPiholeStats: %v", err)
			}

			if stats.TotalQueries != 100 || stats.BlockedQueries != 20 {
				t.Fatal("summary metrics changed")
			}

			maximum := 0
			for _, queries := range tc.want {
				maximum = max(maximum, queries)
			}

			for i, queries := range tc.want {
				want := dnsStatsSeries{
					Queries: queries,
					Blocked: queries / 5,
				}
				if queries > 0 {
					want.PercentBlocked = 20
				}
				if maximum > 0 {
					want.PercentTotal = queries * 100 / maximum
				}

				if got := stats.Series[i]; got != want {
					t.Errorf("bar %d = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

func TestFetchPiholeStatsHistoryFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"missing", http.StatusOK, `{}`},
		{"null", http.StatusOK, `{"history":null}`},
		{"invalid-json", http.StatusOK, `{`},
		{"http-failure", http.StatusServiceUnavailable, `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/stats/summary":
					_, _ = io.WriteString(w, `{"queries":{"total":100},"gravity":{"domains_being_blocked":1000}}`)
				case "/api/history":
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			stats, _, err := fetchPiholeStats(
				context.Background(), server.URL, false, 0,
				"", "", true, false,
			)
			if !errors.Is(err, errPartialContent) {
				t.Fatalf("expected partial-content error, got %v", err)
			}
			if stats == nil || stats.TotalQueries != 100 {
				t.Fatal("valid summary metrics were lost")
			}
		})
	}
}
