package glance

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestTrustedProxyHostnameParsing(t *testing.T) {
	for _, value := range []string{
		"caddy", "nginx.loc", "proxy.example.com",
		"PROXY.example.com.", "192.168.1.104",
		"203.0.113.10", "2001:db8::10",
		"192.168.1.0/24", "2001:db8::/64",
	} {
		if _, _, err := parseTrustedProxy(value); err != nil {
			t.Errorf("valid trusted proxy %q rejected: %v", value, err)
		}
	}

	for _, value := range []string{
		"", "*", "*.example.com", "https://caddy",
		"caddy:443", "caddy/path", "bad..name",
		"-caddy", "caddy-", "999.999.999.999",
		"192.168.1.0/99", "caddy name",
	} {
		if _, _, err := parseTrustedProxy(value); err == nil {
			t.Errorf("invalid trusted proxy %q accepted", value)
		}
	}
}

func TestTrustedProxyHostnameRotation(t *testing.T) {
	app := newProxyTrustTestApplication(t, true, []string{
		"caddy", "192.0.2.100", "2001:db8:1::/64",
	})
	dns := app.trustedProxyDNS
	if dns == nil {
		t.Fatal("hostname resolver not initialized")
	}

	now := time.Now()
	dns.now = func() time.Time { return now }
	first := netip.MustParseAddr("192.0.2.10")
	second := netip.MustParseAddr("192.0.2.20")
	ipv6 := netip.MustParseAddr("2001:db8::10")
	addresses := []netip.Addr{first, ipv6}
	var lookupErr error
	calls := 0

	dns.lookup = func(ctx context.Context, network, name string) ([]netip.Addr, error) {
		calls++
		if name != "caddy" || network != "ip" {
			t.Fatal("unexpected DNS lookup")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("DNS lookup has no deadline")
		}
		return addresses, lookupErr
	}

	app.Config.Server.ConfigInspector.Editor.approvedOrigins = []string{"https://editor.example"}

	request := httptest.NewRequest(http.MethodPost, "http://editor.example", nil)
	request.Header.Set("Origin", "https://editor.example")
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-Forwarded-For", "203.0.113.77")
	request.Header.Set("Sec-Fetch-Site", "same-origin")

	request.RemoteAddr = "192.0.2.10:1234"
	if !app.requestIsSecure(request) ||
		!app.acceptsConfigEditorRequest(request, true) ||
		app.addressOfRequest(request) != "203.0.113.77" ||
		!app.addressIsTrustedProxy(ipv6) {
		t.Fatal("resolved proxy addresses not trusted")
	}
	if calls != 1 {
		t.Fatalf("expected one cached lookup, got %d", calls)
	}

	addresses = []netip.Addr{second}
	now = now.Add(trustedProxyDNSCacheDuration)

	if app.requestIsSecure(request) ||
		app.acceptsConfigEditorRequest(request, true) ||
		app.addressOfRequest(request) != "192.0.2.10" ||
		app.addressIsTrustedProxy(ipv6) {
		t.Fatal("obsolete proxy address remained trusted")
	}

	request.RemoteAddr = "192.0.2.20:1234"
	if !app.acceptsConfigEditorRequest(request, true) {
		t.Fatal("replacement proxy address not trusted")
	}

	lookupErr = errors.New("DNS unavailable")
	now = now.Add(trustedProxyDNSCacheDuration)

	if app.requestIsSecure(request) ||
		app.acceptsConfigEditorRequest(request, true) ||
		!app.hasExplicitTrustedProxies() {
		t.Fatal("DNS failure weakened explicit proxy policy")
	}

	if !app.addressIsTrustedProxy(netip.MustParseAddr("192.0.2.100")) ||
		!app.addressIsTrustedProxy(netip.MustParseAddr("2001:db8:1::20")) {
		t.Fatal("DNS failure affected static proxy trust")
	}

	lookupErr = nil
	now = now.Add(trustedProxyDNSCacheDuration)
	if !app.acceptsConfigEditorRequest(request, true) {
		t.Fatal("proxy trust did not recover after DNS recovery")
	}
}

func TestTrustedProxyHostnameOnlyFailsClosed(t *testing.T) {
	app := newProxyTrustTestApplication(t, true, []string{"caddy"})
	app.trustedProxyDNS.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return nil, errors.New("DNS unavailable")
	}

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "192.0.2.10:1234"
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-Forwarded-For", "203.0.113.77")

	if app.requestIsFromTrustedProxy(request) ||
		app.requestIsSecure(request) ||
		app.addressOfRequest(request) != "192.0.2.10" {
		t.Fatal("unresolved hostname fell back to legacy proxy trust")
	}
}

func TestTrustedProxyHostnameConcurrent(t *testing.T) {
	app := newProxyTrustTestApplication(t, true, []string{"caddy"})
	address := netip.MustParseAddr("192.0.2.10")
	calls := 0

	app.trustedProxyDNS.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		return []netip.Addr{address}, nil
	}

	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !app.addressIsTrustedProxy(address) {
				t.Error("concurrent proxy lookup denied")
			}
		}()
	}
	wg.Wait()

	if calls != 1 {
		t.Fatalf("concurrent requests performed %d DNS lookups", calls)
	}
}

func TestTrustedProxyHostnameMultipleNames(t *testing.T) {
	app := newProxyTrustTestApplication(t, true, []string{
		"caddy", "CADDY", "nginx.example", "unavailable.example",
	})
	first := netip.MustParseAddr("192.0.2.10")
	second := netip.MustParseAddr("192.0.2.20")
	calls := 0

	app.trustedProxyDNS.lookup = func(_ context.Context, _, name string) ([]netip.Addr, error) {
		calls++
		switch name {
		case "caddy":
			return []netip.Addr{first}, nil
		case "nginx.example":
			return []netip.Addr{second}, nil
		default:
			return nil, errors.New("DNS unavailable")
		}
	}

	if !app.addressIsTrustedProxy(first) ||
		!app.addressIsTrustedProxy(second) ||
		app.addressIsTrustedProxy(netip.MustParseAddr("192.0.2.30")) {
		t.Fatal("independent hostname trust was not preserved")
	}
	if calls != 3 {
		t.Fatalf("expected three distinct DNS lookups, got %d", calls)
	}
}

func TestTrustedProxyHostnameAddressLimit(t *testing.T) {
	app := newProxyTrustTestApplication(t, true, []string{"caddy"})
	address := netip.MustParseAddr("192.0.2.10")

	app.trustedProxyDNS.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		addresses := make([]netip.Addr, trustedProxyDNSAddressLimit+1)
		for i := range addresses {
			addresses[i] = address
		}
		return addresses, nil
	}

	if app.addressIsTrustedProxy(address) {
		t.Fatal("oversized DNS answer was trusted")
	}
}
