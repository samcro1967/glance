package glance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var dnsStatsWidgetTemplate = mustParseTemplate("dns-stats.html", "widget-base.html")
var dnsStatsWidgetExpandedTemplate = mustParseTemplate("dns-stats-expanded.html")

const (
	dnsStatsBars            = 8
	dnsStatsHoursSpan       = 24
	dnsStatsHoursPerBar int = dnsStatsHoursSpan / dnsStatsBars
)

type dnsStatsWidget struct {
	widgetBase `yaml:",inline"`

	TimeLabels      [8]string `yaml:"-"`
	Stats           *dnsStats `yaml:"-"`
	piholeSessionID string    `yaml:"-"`

	HourFormat     string        `yaml:"hour-format"`
	HideGraph      bool          `yaml:"hide-graph"`
	HideTopDomains bool          `yaml:"hide-top-domains"`
	Service        string        `yaml:"service" editor-required:"true"`
	AllowInsecure  bool          `yaml:"allow-insecure"`
	Timeout        durationField `yaml:"timeout"`
	URL            string        `yaml:"url"`
	Token          string        `yaml:"token"`
	Username       string        `yaml:"username"`
	Password       string        `yaml:"password"`
}

const (
	dnsServiceAdguard    = "adguard"
	dnsServiceBlocky     = "blocky"
	dnsServiceControld   = "controld"
	dnsServicePihole     = "pihole"
	dnsServiceTechnitium = "technitium"
	dnsServicePiholeV6   = "pihole-v6"
)

func makeDNSWidgetTimeLabels(format string) [8]string {
	now := time.Now()
	var labels [dnsStatsBars]string

	for h := dnsStatsHoursSpan; h > 0; h -= dnsStatsHoursPerBar {
		labels[7-(h/3-1)] = strings.ToLower(now.Add(-time.Duration(h) * time.Hour).Format(format))
	}

	return labels
}

func (widget *dnsStatsWidget) initialize() error {
	titleURL := strings.TrimRight(widget.URL, "/")
	switch widget.Service {
	case dnsServicePihole, dnsServicePiholeV6:
		titleURL = titleURL + "/admin"
	}

	widget.
		withTitle("DNS Stats").
		withTitleURL(titleURL).
		withCacheDuration(10 * time.Minute)

	switch widget.Service {
	case dnsServiceAdguard:
	case dnsServiceBlocky:
		widget.HideGraph = true
		widget.HideTopDomains = true
	case dnsServiceControld:
	case dnsServicePiholeV6:
	case dnsServicePihole:
	case dnsServiceTechnitium:
	default:
		return fmt.Errorf("service must be one of: %s, %s, %s, %s, %s, %s", dnsServiceAdguard, dnsServiceBlocky, dnsServiceControld, dnsServicePihole, dnsServicePiholeV6, dnsServiceTechnitium)
	}

	return nil
}

func (widget *dnsStatsWidget) update(ctx context.Context) {
	var stats *dnsStats
	var err error

	switch widget.Service {
	case dnsServiceAdguard:
		stats, err = fetchAdguardStats(ctx, widget.URL, widget.AllowInsecure, widget.Timeout, widget.Username, widget.Password, widget.HideGraph)
	case dnsServiceBlocky:
		stats, err = fetchBlockyStats(ctx, widget.URL, widget.AllowInsecure, widget.Timeout)
	case dnsServiceControld:
		stats, err = fetchControldStats(ctx, widget.URL, widget.AllowInsecure, widget.Timeout, widget.Token, widget.HideGraph)
	case dnsServicePihole:
		stats, err = fetchPihole5Stats(ctx, widget.URL, widget.AllowInsecure, widget.Timeout, widget.Token, widget.HideGraph)
	case dnsServiceTechnitium:
		stats, err = fetchTechnitiumStats(ctx, widget.URL, widget.AllowInsecure, widget.Timeout, widget.Token, widget.HideGraph)
	case dnsServicePiholeV6:
		var newSessionID string
		stats, newSessionID, err = fetchPiholeStats(
			ctx,
			widget.URL,
			widget.AllowInsecure,
			widget.Timeout,
			widget.Password,
			widget.piholeSessionID,
			!widget.HideGraph,
			!widget.HideTopDomains,
		)
		if err == nil {
			widget.piholeSessionID = newSessionID
		}
	}

	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	if widget.HourFormat == "24h" {
		widget.TimeLabels = makeDNSWidgetTimeLabels("15:00")
	} else {
		widget.TimeLabels = makeDNSWidgetTimeLabels("3PM")
	}

	widget.Stats = stats
}

func (widget *dnsStatsWidget) ShowGraph() bool {
	return !widget.HideGraph && widget.Stats != nil && widget.Stats.GraphUnavailableReason == ""
}

func (widget *dnsStatsWidget) GraphNotice() string {
	if widget.HideGraph || widget.Stats == nil {
		return ""
	}
	return widget.Stats.GraphUnavailableReason
}

func (widget *dnsStatsWidget) Render() template.HTML {
	return widget.renderTemplate(widget, dnsStatsWidgetTemplate)
}

func (widget *dnsStatsWidget) RenderExpanded() template.HTML {
	return widget.renderTemplate(widget, dnsStatsWidgetExpandedTemplate)
}

type dnsStats struct {
	TotalQueries           int
	BlockedQueries         int
	BlockedPercent         int
	ResponseTime           float64
	DomainsBlocked         int
	Series                 [dnsStatsBars]dnsStatsSeries
	GraphUnavailableReason string
	TopBlockedDomains      []dnsStatsBlockedDomain
}

func (stats *dnsStats) FormattedResponseTime() string {
	if stats.ResponseTime < 1 {
		return fmt.Sprintf("%.2f", stats.ResponseTime)
	}

	return fmt.Sprintf("%d", int(stats.ResponseTime))
}

type dnsStatsSeries struct {
	Queries        int
	Blocked        int
	PercentTotal   int
	PercentBlocked int
}

type dnsStatsBlockedDomain struct {
	Domain         string
	PercentBlocked int
}

type adguardStatsResponse struct {
	TimeUnits         string           `json:"time_units"`
	TotalQueries      int              `json:"num_dns_queries"`
	QueriesSeries     []int            `json:"dns_queries"`
	BlockedQueries    int              `json:"num_blocked_filtering"`
	BlockedSeries     []int            `json:"blocked_filtering"`
	ResponseTime      float64          `json:"avg_processing_time"`
	TopBlockedDomains []map[string]int `json:"top_blocked_domains"`
}

func fetchAdguardStats(ctx context.Context, instanceURL string, allowInsecure bool, timeout durationField, username, password string, noGraph bool) (*dnsStats, error) {
	requestURL := strings.TrimRight(instanceURL, "/") + "/control/stats"

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating AdGuard stats request: %w", err)
	}

	request.SetBasicAuth(username, password)

	client := newHTTPClient(timeout, allowInsecure)
	responseJson, err := decodeJsonFromRequest[adguardStatsResponse](client, request)
	if err != nil {
		return nil, fmt.Errorf("fetching AdGuard stats: %w", err)
	}

	var topBlockedDomainsCount = min(len(responseJson.TopBlockedDomains), 5)

	stats := &dnsStats{
		TotalQueries:      responseJson.TotalQueries,
		BlockedQueries:    responseJson.BlockedQueries,
		ResponseTime:      responseJson.ResponseTime * 1000,
		TopBlockedDomains: make([]dnsStatsBlockedDomain, 0, topBlockedDomainsCount),
	}

	// AdGuard returns daily rather than hourly data with longer retention.
	// Record the limitation even when the provider reports zero queries.
	if responseJson.TimeUnits == "days" {
		stats.GraphUnavailableReason = "Hourly graph unavailable: AdGuard returned daily statistics."
	}

	if stats.TotalQueries <= 0 {
		return stats, nil
	}

	stats.BlockedPercent = int(float64(responseJson.BlockedQueries) / float64(responseJson.TotalQueries) * 100)

	for i := range topBlockedDomainsCount {
		domain := responseJson.TopBlockedDomains[i]
		var firstDomain string

		for k := range domain {
			firstDomain = k
			break
		}

		if firstDomain == "" {
			continue
		}

		blockedDomain := dnsStatsBlockedDomain{Domain: firstDomain}
		if stats.BlockedQueries > 0 {
			blockedDomain.PercentBlocked = int(float64(domain[firstDomain]) / float64(responseJson.BlockedQueries) * 100)
		}
		stats.TopBlockedDomains = append(stats.TopBlockedDomains, blockedDomain)
	}

	if noGraph || stats.GraphUnavailableReason != "" {
		return stats, nil
	}

	queriesSeries := responseJson.QueriesSeries
	blockedSeries := responseJson.BlockedSeries

	if len(queriesSeries) > dnsStatsHoursSpan {
		queriesSeries = queriesSeries[len(queriesSeries)-dnsStatsHoursSpan:]
	} else if len(queriesSeries) < dnsStatsHoursSpan {
		queriesSeries = append(make([]int, dnsStatsHoursSpan-len(queriesSeries)), queriesSeries...)
	}

	if len(blockedSeries) > dnsStatsHoursSpan {
		blockedSeries = blockedSeries[len(blockedSeries)-dnsStatsHoursSpan:]
	} else if len(blockedSeries) < dnsStatsHoursSpan {
		blockedSeries = append(make([]int, dnsStatsHoursSpan-len(blockedSeries)), blockedSeries...)
	}

	maxQueriesInSeries := 0

	for i := range dnsStatsBars {
		queries := 0
		blocked := 0

		for j := range dnsStatsHoursPerBar {
			queries += queriesSeries[i*dnsStatsHoursPerBar+j]
			blocked += blockedSeries[i*dnsStatsHoursPerBar+j]
		}

		stats.Series[i] = dnsStatsSeries{
			Queries: queries,
			Blocked: blocked,
		}

		if queries > 0 {
			stats.Series[i].PercentBlocked = int(float64(blocked) / float64(queries) * 100)
		}

		if queries > maxQueriesInSeries {
			maxQueriesInSeries = queries
		}
	}

	if maxQueriesInSeries > 0 {
		for i := range dnsStatsBars {
			stats.Series[i].PercentTotal = int(float64(stats.Series[i].Queries) / float64(maxQueriesInSeries) * 100)
		}
	}

	return stats, nil
}

type blockyMetricTotals struct {
	TotalQueries    float64
	BlockedQueries  float64
	DurationSeconds float64
	DomainsBlocked  float64
}

func parseBlockyMetrics(body string) (blockyMetricTotals, error) {
	var totals blockyMetricTotals

	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		metric := fields[0]
		name := metric
		if index := strings.IndexByte(name, '{'); index >= 0 {
			name = name[:index]
		}

		var target *float64
		switch name {
		case "blocky_query_total":
			target = &totals.TotalQueries
		case "blocky_request_duration_seconds_sum":
			target = &totals.DurationSeconds
		case "blocky_denylist_cache_entries":
			target = &totals.DomainsBlocked
		case "blocky_response_total":
			if !strings.Contains(metric, `reason="BLOCKED`) {
				continue
			}
			target = &totals.BlockedQueries
		default:
			continue
		}

		value, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err != nil {
			return blockyMetricTotals{}, fmt.Errorf("parsing Blocky metric %s: %w", name, err)
		}
		*target += value
	}

	return totals, nil
}

func fetchBlockyStats(ctx context.Context, instanceURL string, allowInsecure bool, timeout durationField) (*dnsStats, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(instanceURL, "/"), nil)
	if err != nil {
		return nil, fmt.Errorf("creating Blocky metrics request: %w", err)
	}

	client := newHTTPClient(timeout, allowInsecure)
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetching Blocky metrics: %w", safeHTTPTransportError(err))
	}
	defer func() { _ = response.Body.Close() }()

	body, err := readHTTPResponseBody(response.Body, 2*1024*1024)
	if err != nil {
		return nil, fmt.Errorf("reading Blocky metrics: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, unexpectedHTTPStatusError(response)
	}

	totals, err := parseBlockyMetrics(string(body))
	if err != nil {
		return nil, err
	}

	stats := &dnsStats{
		TotalQueries:   int(totals.TotalQueries),
		BlockedQueries: int(totals.BlockedQueries),
		DomainsBlocked: int(totals.DomainsBlocked),
	}
	if totals.TotalQueries > 0 {
		stats.BlockedPercent = int(totals.BlockedQueries / totals.TotalQueries * 100)
		stats.ResponseTime = totals.DurationSeconds / totals.TotalQueries * 1000
	}

	return stats, nil
}

type controldDomainsResponse struct {
	Success bool `json:"success"`
	Body    struct {
		Queries map[string]int `json:"queries"`
	} `json:"body"`
}

type controldTimeSeriesEntry struct {
	Count struct {
		Blocked int `json:"0"`
		Allowed int `json:"1"`
	} `json:"count"`
}

type controldTimeSeriesResponse struct {
	Success bool `json:"success"`
	Body    struct {
		Queries []controldTimeSeriesEntry `json:"queries"`
	} `json:"body"`
}

func fetchControldStats(ctx context.Context, instanceURL string, allowInsecure bool, timeout durationField, token string, noGraph bool) (*dnsStats, error) {
	startTs := time.Now().Add(-24 * time.Hour).UnixMilli()
	baseURL := strings.TrimRight(instanceURL, "/")
	client := newHTTPClient(timeout, allowInsecure)

	fetch := func(requestURL string, destination any) error {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := client.Do(request)
		if err != nil {
			return safeHTTPTransportError(err)
		}
		defer func() { _ = response.Body.Close() }()
		body, err := readHTTPResponseBody(response.Body, 2*1024*1024)
		if err != nil {
			return err
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return unexpectedHTTPStatusError(response)
		}
		if err := json.Unmarshal(body, destination); err != nil {
			return fmt.Errorf("decoding response: %w", err)
		}
		return nil
	}

	var timeSeries controldTimeSeriesResponse
	timeSeriesURL := fmt.Sprintf("%s/reports/dns-queries/all-by-verdict/time-series?granularity=hour&startTs=%d", baseURL, startTs)
	if err := fetch(timeSeriesURL, &timeSeries); err != nil {
		return nil, fmt.Errorf("fetching ControlD time series: %w", err)
	}
	if !timeSeries.Success {
		return nil, errors.New("ControlD time-series request was not successful")
	}

	var domains controldDomainsResponse
	domainsURL := fmt.Sprintf("%s/reports/dns-queries/blocked-by-domain/pie-chart?startTs=%d", baseURL, startTs)
	if err := fetch(domainsURL, &domains); err != nil {
		return nil, fmt.Errorf("fetching ControlD blocked domains: %w", err)
	}
	if !domains.Success {
		return nil, errors.New("ControlD blocked-domains request was not successful")
	}

	stats := &dnsStats{TopBlockedDomains: make([]dnsStatsBlockedDomain, 0, min(len(domains.Body.Queries), 5))}
	for _, entry := range timeSeries.Body.Queries {
		stats.BlockedQueries += entry.Count.Blocked
		stats.TotalQueries += entry.Count.Blocked + entry.Count.Allowed
	}
	if stats.TotalQueries > 0 {
		stats.BlockedPercent = int(float64(stats.BlockedQueries) / float64(stats.TotalQueries) * 100)
	}

	domainNames := make([]string, 0, len(domains.Body.Queries))
	for domain := range domains.Body.Queries {
		domainNames = append(domainNames, domain)
	}
	sort.SliceStable(domainNames, func(i, j int) bool {
		return domains.Body.Queries[domainNames[i]] > domains.Body.Queries[domainNames[j]]
	})
	for _, domain := range domainNames[:min(len(domainNames), 5)] {
		item := dnsStatsBlockedDomain{Domain: domain}
		if stats.BlockedQueries > 0 {
			item.PercentBlocked = int(float64(domains.Body.Queries[domain]) / float64(stats.BlockedQueries) * 100)
		}
		stats.TopBlockedDomains = append(stats.TopBlockedDomains, item)
	}

	if noGraph {
		return stats, nil
	}

	series := timeSeries.Body.Queries
	if len(series) > dnsStatsHoursSpan {
		series = series[len(series)-dnsStatsHoursSpan:]
	} else if len(series) < dnsStatsHoursSpan {
		series = append(make([]controldTimeSeriesEntry, dnsStatsHoursSpan-len(series)), series...)
	}

	maxQueries := 0
	for i := range dnsStatsBars {
		queries, blocked := 0, 0
		for j := range dnsStatsHoursPerBar {
			entry := series[i*dnsStatsHoursPerBar+j]
			blocked += entry.Count.Blocked
			queries += entry.Count.Blocked + entry.Count.Allowed
		}
		stats.Series[i] = dnsStatsSeries{Queries: queries, Blocked: blocked}
		if queries > 0 {
			stats.Series[i].PercentBlocked = int(float64(blocked) / float64(queries) * 100)
		}
		maxQueries = max(maxQueries, queries)
	}
	if maxQueries > 0 {
		for i := range dnsStatsBars {
			stats.Series[i].PercentTotal = int(float64(stats.Series[i].Queries) / float64(maxQueries) * 100)
		}
	}

	return stats, nil
}

// Legacy Pi-hole stats response (before v6)
type pihole5StatsResponse struct {
	TotalQueries      int                      `json:"dns_queries_today"`
	QueriesSeries     pihole5QueriesSeries     `json:"domains_over_time"`
	BlockedQueries    int                      `json:"ads_blocked_today"`
	BlockedSeries     map[int64]int            `json:"ads_over_time"`
	BlockedPercentage float64                  `json:"ads_percentage_today"`
	TopBlockedDomains pihole5TopBlockedDomains `json:"top_ads"`
	DomainsBlocked    int                      `json:"domains_being_blocked"`
}

// If the user has query logging disabled it's possible for domains_over_time to be returned as an
// empty array rather than a map which will prevent unmashalling the rest of the data so we use
// custom unmarshal behavior to fallback to an empty map.
// See https://github.com/glanceapp/glance/issues/289
type pihole5QueriesSeries map[int64]int

func (p *pihole5QueriesSeries) UnmarshalJSON(data []byte) error {
	temp := make(map[int64]int)

	err := json.Unmarshal(data, &temp)
	if err != nil {
		*p = make(pihole5QueriesSeries)
	} else {
		*p = temp
	}

	return nil
}

// If user has some level of privacy enabled on Pihole, `json:"top_ads"` is an empty array
// Use custom unmarshal behavior to avoid not getting the rest of the valid data when unmarshalling
type pihole5TopBlockedDomains map[string]int

func (p *pihole5TopBlockedDomains) UnmarshalJSON(data []byte) error {
	// NOTE: do not change to piholeTopBlockedDomains type here or it will cause a stack overflow
	// because of the UnmarshalJSON method getting called recursively
	temp := make(map[string]int)

	err := json.Unmarshal(data, &temp)
	if err != nil {
		*p = make(pihole5TopBlockedDomains)
	} else {
		*p = temp
	}

	return nil
}

func fetchPihole5Stats(ctx context.Context, instanceURL string, allowInsecure bool, timeout durationField, token string, noGraph bool) (*dnsStats, error) {
	if token == "" {
		return nil, errors.New("missing API token")
	}

	requestURL := strings.TrimRight(instanceURL, "/") +
		"/admin/api.php?summaryRaw&topItems&overTimeData10mins&auth=" + token

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating Pi-hole stats request: %w", err)
	}

	client := newHTTPClient(timeout, allowInsecure)
	responseJson, err := decodeJsonFromRequest[pihole5StatsResponse](client, request)
	if err != nil {
		return nil, fmt.Errorf("fetching Pi-hole stats: %w", err)
	}

	stats := &dnsStats{
		TotalQueries:   responseJson.TotalQueries,
		BlockedQueries: responseJson.BlockedQueries,
		BlockedPercent: int(responseJson.BlockedPercentage),
		DomainsBlocked: responseJson.DomainsBlocked,
	}

	if len(responseJson.TopBlockedDomains) > 0 {
		domains := make([]string, 0, len(responseJson.TopBlockedDomains))
		for domain := range responseJson.TopBlockedDomains {
			domains = append(domains, domain)
		}
		sort.Slice(domains, func(a, b int) bool {
			countA := responseJson.TopBlockedDomains[domains[a]]
			countB := responseJson.TopBlockedDomains[domains[b]]
			if countA == countB {
				return domains[a] < domains[b]
			}
			return countA > countB
		})

		for _, domain := range domains[:min(len(domains), 5)] {
			blockedDomain := dnsStatsBlockedDomain{Domain: domain}
			if stats.BlockedQueries > 0 {
				blockedDomain.PercentBlocked = int(float64(responseJson.TopBlockedDomains[domain]) / float64(stats.BlockedQueries) * 100)
			}
			stats.TopBlockedDomains = append(stats.TopBlockedDomains, blockedDomain)
		}
	}

	if noGraph {
		return stats, nil
	}

	// Pihole _should_ return data for the last 24 hours in a 10 minute interval, 6*24 = 144
	if len(responseJson.QueriesSeries) != 144 || len(responseJson.BlockedSeries) != 144 {
		slog.Warn(
			"DNS stats for pihole: did not get expected 144 data points",
			"len(queries)", len(responseJson.QueriesSeries),
			"len(blocked)", len(responseJson.BlockedSeries),
		)
		return stats, nil
	}

	var lowestTimestamp int64 = 0
	for timestamp := range responseJson.QueriesSeries {
		if lowestTimestamp == 0 || timestamp < lowestTimestamp {
			lowestTimestamp = timestamp
		}
	}

	maxQueriesInSeries := 0

	for i := range dnsStatsBars {
		queries := 0
		blocked := 0

		for j := range 18 {
			index := lowestTimestamp + int64(i*10800+j*600)

			queries += responseJson.QueriesSeries[index]
			blocked += responseJson.BlockedSeries[index]
		}

		if queries > maxQueriesInSeries {
			maxQueriesInSeries = queries
		}

		stats.Series[i] = dnsStatsSeries{
			Queries: queries,
			Blocked: blocked,
		}

		if queries > 0 {
			stats.Series[i].PercentBlocked = int(float64(blocked) / float64(queries) * 100)
		}
	}

	if maxQueriesInSeries > 0 {
		for i := range dnsStatsBars {
			stats.Series[i].PercentTotal = int(float64(stats.Series[i].Queries) / float64(maxQueriesInSeries) * 100)
		}
	}

	return stats, nil
}

func fetchPiholeStats(
	ctx context.Context,
	instanceURL string,
	allowInsecure bool,
	timeout durationField,
	password string,
	sessionID string,
	includeGraph bool,
	includeTopDomains bool,
) (*dnsStats, string, error) {
	instanceURL = strings.TrimRight(instanceURL, "/")
	client := newHTTPClient(timeout, allowInsecure)

	fetchNewSessionID := func() error {
		newSessionID, err := fetchPiholeSessionID(ctx, instanceURL, client, password)
		if err != nil {
			return err
		}
		sessionID = newSessionID
		return nil
	}

	if password != "" {
		if sessionID == "" {
			if err := fetchNewSessionID(); err != nil {
				return nil, "", fmt.Errorf("fetching session ID: %w", err)
			}
		} else {
			isValid, err := checkPiholeSessionIDIsValid(ctx, instanceURL, client, sessionID)
			if err != nil {
				return nil, "", fmt.Errorf("checking session ID: %w", err)
			}

			if !isValid {
				if err := fetchNewSessionID(); err != nil {
					return nil, "", fmt.Errorf("renewing session ID: %w", err)
				}
			}
		}
	}

	var wg sync.WaitGroup
	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type statsResponseJson struct {
		Queries struct {
			Total          int     `json:"total"`
			Blocked        int     `json:"blocked"`
			PercentBlocked float64 `json:"percent_blocked"`
		} `json:"queries"`
		Gravity struct {
			DomainsBlocked int `json:"domains_being_blocked"`
		} `json:"gravity"`
	}

	statsRequest, err := http.NewRequestWithContext(requestCtx, http.MethodGet, instanceURL+"/api/stats/summary", nil)
	if err != nil {
		return nil, "", fmt.Errorf("creating stats request: %w", err)
	}
	statsRequest.Header.Set("x-ftl-sid", sessionID)

	var statsResponse statsResponseJson
	var statsErr error

	wg.Add(1)
	go func() {
		defer wg.Done()
		statsResponse, statsErr = decodeJsonFromRequest[statsResponseJson](client, statsRequest)
		if statsErr != nil {
			cancel()
		}
	}()

	type historyEntry struct {
		Timestamp int64 `json:"timestamp"`
		Total     int   `json:"total"`
		Blocked   int   `json:"blocked"`
	}

	type seriesResponseJson struct {
		History []historyEntry `json:"history"`
	}

	var seriesResponse seriesResponseJson
	var seriesErr error

	if includeGraph {
		seriesRequest, err := http.NewRequestWithContext(requestCtx, http.MethodGet, instanceURL+"/api/history", nil)
		if err != nil {
			return nil, "", fmt.Errorf("creating graph request: %w", err)
		}
		seriesRequest.Header.Set("x-ftl-sid", sessionID)

		wg.Add(1)
		go func() {
			defer wg.Done()
			seriesResponse, seriesErr = decodeJsonFromRequest[seriesResponseJson](client, seriesRequest)
		}()
	}

	type topDomainsResponseJson struct {
		Domains []struct {
			Domain string `json:"domain"`
			Count  int    `json:"count"`
		} `json:"domains"`
		TotalQueries   int     `json:"total_queries"`
		BlockedQueries int     `json:"blocked_queries"`
		Took           float64 `json:"took"`
	}

	var topDomainsResponse topDomainsResponseJson
	var topDomainsErr error

	if includeTopDomains {
		topDomainsRequest, err := http.NewRequestWithContext(requestCtx, http.MethodGet, instanceURL+"/api/stats/top_domains?blocked=true", nil)
		if err != nil {
			return nil, "", fmt.Errorf("creating top domains request: %w", err)
		}
		topDomainsRequest.Header.Set("x-ftl-sid", sessionID)

		wg.Add(1)
		go func() {
			defer wg.Done()
			topDomainsResponse, topDomainsErr = decodeJsonFromRequest[topDomainsResponseJson](client, topDomainsRequest)
		}()
	}

	wg.Wait()

	if statsErr != nil {
		return nil, "", fmt.Errorf("fetching stats: %w", statsErr)
	}

	partialFailures := 0
	partialTotal := 0
	var firstPartialFailure error

	if includeGraph {
		partialTotal++

		if seriesErr != nil {
			partialFailures++
			firstPartialFailure = fmt.Errorf("fetching graph data: %w", seriesErr)
		}
	}

	if includeTopDomains {
		partialTotal++

		if topDomainsErr != nil {
			partialFailures++

			if firstPartialFailure == nil {
				firstPartialFailure = fmt.Errorf("fetching top domains: %w", topDomainsErr)
			}
		}
	}

	stats := &dnsStats{
		TotalQueries:   statsResponse.Queries.Total,
		BlockedQueries: statsResponse.Queries.Blocked,
		BlockedPercent: int(statsResponse.Queries.PercentBlocked),
		DomainsBlocked: statsResponse.Gravity.DomainsBlocked,
	}

	if includeGraph && seriesErr == nil {
		if seriesResponse.History == nil {
			partialFailures++

			if firstPartialFailure == nil {
				firstPartialFailure = errors.New("graph data missing history array")
			}
		} else {
			const interval = 10
			const dataPointsPerBar = dnsStatsHoursPerBar * (60 / interval)
			const historyPoints = dnsStatsBars * dataPointsPerBar

			// Preserve the latest 24 hours of ten-minute samples.
			// Short histories are left-padded so recent activity remains
			// aligned to the right. Longer histories discard oldest samples.
			history := seriesResponse.History
			if len(history) > historyPoints {
				history = history[len(history)-historyPoints:]
			} else if len(history) < historyPoints {
				history = append(make([]historyEntry, historyPoints-len(history)), history...)
			}

			maxQueriesInSeries := 0

			for i := range dnsStatsBars {
				queries := 0
				blocked := 0

				for j := range dataPointsPerBar {
					index := i*dataPointsPerBar + j
					queries += history[index].Total
					blocked += history[index].Blocked
				}

				if queries > maxQueriesInSeries {
					maxQueriesInSeries = queries
				}

				stats.Series[i] = dnsStatsSeries{
					Queries: queries,
					Blocked: blocked,
				}

				if queries > 0 {
					stats.Series[i].PercentBlocked = int(float64(blocked) / float64(queries) * 100)
				}
			}

			if maxQueriesInSeries > 0 {
				for i := range dnsStatsBars {
					stats.Series[i].PercentTotal = int(float64(stats.Series[i].Queries) / float64(maxQueriesInSeries) * 100)
				}
			}
		}
	}

	if includeTopDomains && topDomainsErr == nil && len(topDomainsResponse.Domains) > 0 {
		domains := make([]dnsStatsBlockedDomain, 0, len(topDomainsResponse.Domains))

		for i := range topDomainsResponse.Domains {
			d := &topDomainsResponse.Domains[i]
			blockedDomain := dnsStatsBlockedDomain{
				Domain: d.Domain,
			}

			if statsResponse.Queries.Blocked > 0 {
				blockedDomain.PercentBlocked = int(float64(d.Count) / float64(statsResponse.Queries.Blocked) * 100)
			}

			domains = append(domains, blockedDomain)
		}

		sort.Slice(domains, func(a, b int) bool {
			return domains[a].PercentBlocked > domains[b].PercentBlocked
		})

		stats.TopBlockedDomains = domains[:min(len(domains), 5)]
	}

	if partialFailures > 0 {
		return stats, sessionID, contentFetchError(
			errPartialContent,
			partialFailures,
			partialTotal,
			"Pi-hole optional sections",
			firstPartialFailure,
		)
	}

	return stats, sessionID, nil
}

func fetchPiholeSessionID(ctx context.Context, instanceURL string, client *http.Client, password string) (string, error) {
	requestBody, err := json.Marshal(struct {
		Password string `json:"password"`
	}{Password: password})
	if err != nil {
		return "", fmt.Errorf("encoding authentication request: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, instanceURL+"/api/auth", bytes.NewBuffer(requestBody))
	if err != nil {
		return "", fmt.Errorf("creating authentication request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("sending authentication request: %w", safeHTTPTransportError(err))
	}
	defer func() { _ = response.Body.Close() }()

	body, err := readDefaultHTTPResponseBody(response.Body)
	if err != nil {
		return "", fmt.Errorf("reading authentication response: %w", err)
	}

	var jsonResponse struct {
		Session struct {
			SID string `json:"sid"`
		} `json:"session"`
	}

	if err := json.Unmarshal(body, &jsonResponse); err != nil {
		return "", fmt.Errorf("parsing authentication response: %w", err)
	}

	if response.StatusCode != http.StatusOK {
		return "", unexpectedHTTPStatusError(response)
	}

	if jsonResponse.Session.SID == "" {
		return "", &providerAuthenticationError{Message: "authentication response returned empty session ID"}
	}

	return jsonResponse.Session.SID, nil
}

func checkPiholeSessionIDIsValid(ctx context.Context, instanceURL string, client *http.Client, sessionID string) (bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, instanceURL+"/api/auth", nil)
	if err != nil {
		return false, fmt.Errorf("creating session ID check request: %w", err)
	}
	request.Header.Set("x-ftl-sid", sessionID)

	response, err := client.Do(request)
	if err != nil {
		return false, fmt.Errorf("sending session ID check request: %w", safeHTTPTransportError(err))
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusUnauthorized {
		return false, unexpectedHTTPStatusError(response)
	}

	return response.StatusCode == http.StatusOK, nil
}

type technitiumStatsResponse struct {
	Response struct {
		Stats struct {
			TotalQueries   int `json:"totalQueries"`
			BlockedQueries int `json:"totalBlocked"`
			BlockedZones   int `json:"blockedZones"`
			BlockListZones int `json:"blockListZones"`
		} `json:"stats"`
		MainChartData struct {
			Datasets []struct {
				Label string `json:"label"`
				Data  []int  `json:"data"`
			} `json:"datasets"`
		} `json:"mainChartData"`
		TopBlockedDomains []struct {
			Domain string `json:"name"`
			Count  int    `json:"hits"`
		}
	} `json:"response"`
}

func fetchTechnitiumStats(ctx context.Context, instanceUrl string, allowInsecure bool, timeout durationField, token string, noGraph bool) (*dnsStats, error) {
	if token == "" {
		return nil, errors.New("missing API token")
	}

	requestURL := strings.TrimRight(instanceUrl, "/") + "/api/dashboard/stats/get?token=" + token + "&type=LastDay"

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating Technitium stats request: %w", err)
	}

	client := newHTTPClient(timeout, allowInsecure)

	responseJson, err := decodeJsonFromRequest[technitiumStatsResponse](client, request)
	if err != nil {
		return nil, fmt.Errorf("fetching Technitium stats: %w", err)
	}

	var topBlockedDomainsCount = min(len(responseJson.Response.TopBlockedDomains), 5)

	stats := &dnsStats{
		TotalQueries:      responseJson.Response.Stats.TotalQueries,
		BlockedQueries:    responseJson.Response.Stats.BlockedQueries,
		TopBlockedDomains: make([]dnsStatsBlockedDomain, 0, topBlockedDomainsCount),
		DomainsBlocked:    responseJson.Response.Stats.BlockedZones + responseJson.Response.Stats.BlockListZones,
	}

	if stats.TotalQueries <= 0 {
		return stats, nil
	}

	stats.BlockedPercent = int(float64(responseJson.Response.Stats.BlockedQueries) / float64(responseJson.Response.Stats.TotalQueries) * 100)

	for i := 0; i < topBlockedDomainsCount; i++ {
		domain := responseJson.Response.TopBlockedDomains[i]
		firstDomain := domain.Domain

		if firstDomain == "" {
			continue
		}

		blockedDomain := dnsStatsBlockedDomain{Domain: firstDomain}
		if stats.BlockedQueries > 0 {
			blockedDomain.PercentBlocked = int(float64(domain.Count) / float64(responseJson.Response.Stats.BlockedQueries) * 100)
		}
		stats.TopBlockedDomains = append(stats.TopBlockedDomains, blockedDomain)
	}

	if noGraph {
		return stats, nil
	}

	var queriesSeries, blockedSeries []int

	for _, label := range responseJson.Response.MainChartData.Datasets {
		switch label.Label {
		case "Total":
			queriesSeries = label.Data
		case "Blocked":
			blockedSeries = label.Data
		}
	}

	if len(queriesSeries) > dnsStatsHoursSpan {
		queriesSeries = queriesSeries[len(queriesSeries)-dnsStatsHoursSpan:]
	} else if len(queriesSeries) < dnsStatsHoursSpan {
		queriesSeries = append(make([]int, dnsStatsHoursSpan-len(queriesSeries)), queriesSeries...)
	}

	if len(blockedSeries) > dnsStatsHoursSpan {
		blockedSeries = blockedSeries[len(blockedSeries)-dnsStatsHoursSpan:]
	} else if len(blockedSeries) < dnsStatsHoursSpan {
		blockedSeries = append(make([]int, dnsStatsHoursSpan-len(blockedSeries)), blockedSeries...)
	}

	maxQueriesInSeries := 0

	for i := 0; i < dnsStatsBars; i++ {
		queries := 0
		blocked := 0

		for j := 0; j < dnsStatsHoursPerBar; j++ {
			queries += queriesSeries[i*dnsStatsHoursPerBar+j]
			blocked += blockedSeries[i*dnsStatsHoursPerBar+j]
		}

		stats.Series[i] = dnsStatsSeries{
			Queries: queries,
			Blocked: blocked,
		}

		if queries > 0 {
			stats.Series[i].PercentBlocked = int(float64(blocked) / float64(queries) * 100)
		}

		if queries > maxQueriesInSeries {
			maxQueriesInSeries = queries
		}
	}

	if maxQueriesInSeries > 0 {
		for i := 0; i < dnsStatsBars; i++ {
			stats.Series[i].PercentTotal = int(float64(stats.Series[i].Queries) / float64(maxQueriesInSeries) * 100)
		}
	}

	return stats, nil
}

func (widget *dnsStatsWidget) setDefaultAllowInsecure(value bool) {
	if widget.configuredFields["allow-insecure"] {
		return
	}
	widget.AllowInsecure = value
}

func (widget *dnsStatsWidget) setDefaultTimeout(value durationField) {
	if widget.configuredFields["timeout"] {
		return
	}
	widget.Timeout = value
}
