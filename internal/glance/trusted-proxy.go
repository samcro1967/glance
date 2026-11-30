package glance

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	trustedProxyDNSCacheDuration = 15 * time.Second
	trustedProxyDNSLookupTimeout = 2 * time.Second
	trustedProxyDNSAddressLimit  = 256
)

// parseTrustedProxy is shared by configuration validation and application setup.
// Hostnames identify direct proxy peers, not forwarded client identities.
func parseTrustedProxy(raw string) (netip.Prefix, string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return netip.Prefix{}, "", fmt.Errorf("server trusted-proxies contains an empty address")
	}
	if strings.Contains(value, "/") {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return netip.Prefix{}, "", fmt.Errorf("invalid trusted proxy %q: %w", value, err)
		}
		return prefix.Masked(), "", nil
	}
	if address, err := netip.ParseAddr(value); err == nil {
		return netip.PrefixFrom(address, address.BitLen()), "", nil
	}

	name := strings.ToLower(value)
	hostname := strings.TrimSuffix(name, ".")
	if len(hostname) == 0 || len(hostname) > 253 {
		return netip.Prefix{}, "", fmt.Errorf("invalid trusted proxy hostname %q", value)
	}

	hasLetter := false
	for _, label := range strings.Split(hostname, ".") {
		if len(label) == 0 || len(label) > 63 ||
			label[0] == 45 || label[len(label)-1] == 45 {
			return netip.Prefix{}, "", fmt.Errorf("invalid trusted proxy hostname %q", value)
		}
		for _, ch := range label {
			switch {
			case ch >= 97 && ch <= 122:
				hasLetter = true
			case ch >= 48 && ch <= 57, ch == 45:
			default:
				return netip.Prefix{}, "", fmt.Errorf("invalid trusted proxy hostname %q", value)
			}
		}
	}
	if !hasLetter {
		return netip.Prefix{}, "", fmt.Errorf("invalid trusted proxy hostname %q", value)
	}
	return netip.Prefix{}, name, nil
}

type trustedProxyDNS struct {
	names     []string
	mu        sync.Mutex
	expires   time.Time
	addresses map[netip.Addr]struct{}
	failed    bool
	now       func() time.Time
	lookup    func(context.Context, string, string) ([]netip.Addr, error)
}

func newTrustedProxyDNS() *trustedProxyDNS {
	return &trustedProxyDNS{
		now:    time.Now,
		lookup: net.DefaultResolver.LookupNetIP,
	}
}

func (a *application) hasExplicitTrustedProxies() bool {
	return len(a.trustedProxyPrefixes) != 0 ||
		a.trustedProxyDNS != nil && len(a.trustedProxyDNS.names) != 0
}

// Refresh on demand. Only configured names are resolved. Expired answers
// are replaced, never accumulated or retained after a failed lookup.
func (d *trustedProxyDNS) contains(address netip.Addr) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.now().Before(d.expires) {
		ctx, cancel := context.WithTimeout(context.Background(), trustedProxyDNSLookupTimeout)
		defer cancel()

		addresses := make(map[netip.Addr]struct{})
		failed := false
	resolve:
		for _, name := range d.names {
			resolved, err := d.lookup(ctx, "ip", name)
			if err != nil || len(resolved) == 0 || len(resolved) > trustedProxyDNSAddressLimit {
				failed = true
				continue
			}
			for _, candidate := range resolved {
				if candidate.IsValid() && candidate.Zone() == "" {
					addresses[candidate.Unmap()] = struct{}{}
					if len(addresses) > trustedProxyDNSAddressLimit {
						clear(addresses)
						failed = true
						break resolve
					}
				}
			}
		}
		if failed && !d.failed {
			slog.Warn("Trusted proxy DNS resolution incomplete; unresolved addresses are not trusted")
		} else if !failed && d.failed {
			slog.Info("Trusted proxy DNS resolution recovered")
		}
		d.failed = failed
		d.addresses = addresses
		d.expires = d.now().Add(trustedProxyDNSCacheDuration)
	}

	_, trusted := d.addresses[address.Unmap()]
	return trusted
}

func (app *application) initializeTrustedProxies(values []string) error {
	for _, trustedProxy := range values {
		prefix, hostname, err := parseTrustedProxy(trustedProxy)
		if err != nil {
			return err
		}
		if hostname != "" {
			if app.trustedProxyDNS == nil {
				app.trustedProxyDNS = newTrustedProxyDNS()
			}
			if !slices.Contains(app.trustedProxyDNS.names, hostname) {
				app.trustedProxyDNS.names = append(app.trustedProxyDNS.names, hostname)
			}
		} else {
			app.trustedProxyPrefixes = append(app.trustedProxyPrefixes, prefix)
		}
	}
	return nil
}
