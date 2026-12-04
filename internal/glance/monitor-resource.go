package glance

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	monitorResourceCacheDuration = 5 * time.Minute
	monitorResourceIdleRetention = 24 * time.Hour
)

var monitorResourceCache = newKeyedResourceCache[[32]byte, siteStatus](
	monitorResourceIdleRetention,
)

func monitorResourceRequestKey(request *SiteStatusRequest) [32]byte {
	url := request.DefaultURL
	if request.CheckURL != "" {
		url = request.CheckURL
	}

	timeout := resolveHTTPRequestTimeout(request.Timeout)

	var builder strings.Builder

	builder.WriteString(url)
	builder.WriteByte(0)
	builder.WriteString(fmt.Sprintf("%t", request.AllowInsecure))
	builder.WriteByte(0)
	builder.WriteString(fmt.Sprintf("%d", timeout))
	builder.WriteByte(0)
	builder.WriteString(request.BasicAuth.Username)
	builder.WriteByte(0)
	builder.WriteString(request.BasicAuth.Password)
	builder.WriteByte(0)

	keys := make([]string, 0, len(request.Headers))
	for key := range request.Headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteByte(0)
		builder.WriteString(request.Headers[key])
		builder.WriteByte(0)
	}

	return sha256.Sum256([]byte(builder.String()))
}

func fetchMonitorSiteResource(ctx context.Context, request *SiteStatusRequest) (siteStatus, error) {
	// Keep invalid requests in the normal per-site failure path, including callers
	// outside configuration initialization. Never hash a nil request.
	if request == nil {
		return siteStatus{Error: errors.New("monitor site request is missing")}, nil
	}
	key := monitorResourceRequestKey(request)

	return monitorResourceCache.Get(
		ctx,
		key,
		func(cached cachedEntry[siteStatus], now time.Time) bool {
			return resourceFreshEnough(ctx, cached.timestamp, now, monitorResourceCacheDuration)
		},
		func(ctx context.Context) (siteStatus, error) {
			return fetchMonitorSiteResourceUncached(ctx, request)
		},
	)
}

func fetchMonitorSiteResourceUncached(ctx context.Context, request *SiteStatusRequest) (siteStatus, error) {
	url := request.DefaultURL
	if request.CheckURL != "" {
		url = request.CheckURL
	}

	timeout := resolveHTTPRequestTimeout(request.Timeout)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return siteStatus{
			Error: err,
		}, nil
	}

	var hostOverride string
	var hostConfigured bool
	for key, value := range request.Headers {
		if strings.EqualFold(key, "Host") {
			// Host is stored separately from ordinary outbound headers.
			if hostConfigured && hostOverride != value {
				return siteStatus{Error: errors.New("conflicting monitor Host headers")}, nil
			}
			hostOverride, hostConfigured = value, true
		} else {
			req.Header.Set(key, value)
		}
	}
	if hostConfigured {
		req.Host = hostOverride
	}

	if request.BasicAuth.Username != "" || request.BasicAuth.Password != "" {
		req.SetBasicAuth(request.BasicAuth.Username, request.BasicAuth.Password)
	}

	client := newHTTPClient(request.Timeout, request.AllowInsecure)

	start := time.Now()
	response, err := client.Do(req)
	responseTime := time.Since(start)

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return siteStatus{
				Code:         0,
				ResponseTime: responseTime,
				TimedOut:     true,
				Error:        err,
			}, nil
		}

		return siteStatus{
			Code:         0,
			ResponseTime: responseTime,
			Error:        err,
		}, nil
	}
	defer func() { _ = response.Body.Close() }()

	return siteStatus{
		Code:         response.StatusCode,
		ResponseTime: responseTime,
	}, nil
}
