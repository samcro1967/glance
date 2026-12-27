package glance

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestDNSStatsSkipsUnnamedBlockedDomains(t *testing.T) {
	for _, service := range []string{dnsServiceAdguard, dnsServiceTechnitium} {
		for _, blocked := range []int{10, 0} {
			t.Run(fmt.Sprintf("%s/blocked-%d", service, blocked), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if service == dnsServiceAdguard {
						_, _ = fmt.Fprintf(w, `{"num_dns_queries":100,"num_blocked_filtering":%d,"top_blocked_domains":[{},{"a.example":5},{"":3},{"b.example":2}]}`, blocked)
					} else {
						_, _ = fmt.Fprintf(w, `{"response":{"stats":{"totalQueries":100,"totalBlocked":%d},"topBlockedDomains":[{},{"name":"a.example","hits":5},{"name":"","hits":3},{"name":"b.example","hits":2}]}}`, blocked)
					}
				}))
				defer server.Close()

				var stats *dnsStats
				var err error
				if service == dnsServiceAdguard {
					stats, err = fetchAdguardStats(t.Context(), server.URL, false, 0, "", "", true)
				} else {
					stats, err = fetchTechnitiumStats(t.Context(), server.URL, false, 0, "fixture-token", true)
				}
				if err != nil {
					t.Fatal(err)
				}
				want := []dnsStatsBlockedDomain{{Domain: "a.example", PercentBlocked: 50}, {Domain: "b.example", PercentBlocked: 20}}
				if blocked == 0 {
					want[0].PercentBlocked = 0
					want[1].PercentBlocked = 0
				}
				if !slices.Equal(stats.TopBlockedDomains, want) {
					t.Fatalf("blocked domains = %#v, want %#v", stats.TopBlockedDomains, want)
				}
			})
		}
	}
}
