package glance

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestPihole5TopDomainsSortedByCount(t *testing.T) {
	for _, blocked := range []int{10000, 0} {
		t.Run(fmt.Sprintf("blocked-%d", blocked), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprintf(w, `{"dns_queries_today":10000,"ads_blocked_today":%d,"top_ads":{"low.example":201,"d.example":280,"c.example":280,"b.example":290,"a.example":290,"middle.example":270,"e.example":280,"f.example":220}}`, blocked)
			}))
			defer server.Close()

			percentage := 2
			if blocked == 0 {
				percentage = 0
			}
			want := []dnsStatsBlockedDomain{
				{Domain: "a.example", PercentBlocked: percentage},
				{Domain: "b.example", PercentBlocked: percentage},
				{Domain: "c.example", PercentBlocked: percentage},
				{Domain: "d.example", PercentBlocked: percentage},
				{Domain: "e.example", PercentBlocked: percentage},
			}
			for i := 0; i < 20; i++ {
				stats, err := fetchPihole5Stats(t.Context(), server.URL, false, 0, "fixture-token", true)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(stats.TopBlockedDomains, want) {
					t.Fatalf("blocked domains = %#v, want %#v", stats.TopBlockedDomains, want)
				}
			}
		})
	}
}
