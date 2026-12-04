package glance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestEditorProviderRuntimeApprovesConfiguredRequestsAndRejectsRedirects(t *testing.T) {
	var originHits, otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
		case "/other":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer origin.Close()

	const fixture = `
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: monitor
            editor-provider-policy: isolated-v1
            sites:
              - title: Service
                url: https://public-link.example.test
                check-url: %s/same
`
	source := fmt.Sprintf(fixture, origin.URL)
	cfg, err := newConfigFromYAML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	item, ok := cfg.Pages[0].Columns[0].Widgets[0].(*monitorWidget)
	if !ok || item.editorProviderNetwork == nil {
		t.Fatal("canonical compiler did not retain the scoped destination policy")
	}
	legacy, err := newConfigFromYAML([]byte(strings.Replace(source, "            editor-provider-policy: isolated-v1\n", "", 1)))
	if err != nil {
		t.Fatal(err)
	}
	refreshWidget(context.Background(), legacy.Pages[0].Columns[0].Widgets[0], nil)
	if originHits.Load() != 2 {
		t.Fatal("ordinary widget did not complete its local redirect")
	}
	refreshWidget(context.Background(), item, nil)
	if originHits.Load() != 3 || otherHits.Load() != 0 {
		t.Fatal("real widget refresh followed a redirect or skipped the approved check")
	}
	ctx := context.WithValue(context.Background(), editorProviderContextKey{}, item.editorProviderNetwork)
	client := newHTTPClient(0, false)
	call := func(ctx context.Context, endpoint, authority string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return 0, err
		}
		if authority != "" {
			req.Host = authority
		}
		response, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer func() { _ = response.Body.Close() }()
		return response.StatusCode, nil
	}
	if code, err := call(ctx, origin.URL+"/service", ""); code != http.StatusOK || err != nil {
		t.Fatalf("approved origin returned %d, %v", code, err)
	}
	for _, path := range []string{"/same", "/other"} {
		if code, err := call(ctx, origin.URL+path, ""); code != http.StatusTemporaryRedirect || err != nil {
			t.Fatalf("profile followed redirect at %s: %d, %v", path, code, err)
		}
	}
	for _, target := range []struct{ endpoint, host string }{
		{other.URL, ""}, {origin.URL, "different.example.test"}, {"https://public-link.example.test", ""},
	} {
		if _, err := call(ctx, target.endpoint, target.host); !errors.Is(err, errEditorProviderDestination) {
			t.Fatalf("unapproved target did not fail at the shared transport: %v", err)
		}
	}
	if got := originHits.Load(); got != 6 || otherHits.Load() != 0 {
		t.Fatalf("redirect or rejected target was contacted: %d, %d", got, otherHits.Load())
	}
	if code, err := call(context.Background(), origin.URL+"/other", ""); code != http.StatusOK || err != nil || otherHits.Load() != 1 {
		t.Fatalf("ordinary operator YAML lost redirect behavior: %d, %v", code, err)
	}
}

func TestEditorProviderOriginMatrix(t *testing.T) {
	const configured = "https://approved.example.test:8443"
	cases := map[string]struct{ source, origin string }{
		"arr":               {"server: " + configured, configured},
		"calendar":          {"sources: [{url: " + configured + "}]", configured},
		"change-detection":  {"instance-url: " + configured, configured},
		"custom-api":        {"subrequests: {status: {url: " + configured + "}}", configured},
		"dilbert":           {"archive-url: " + configured, configured},
		"dns-stats":         {"url: " + configured, configured},
		"docker":            {"sock-path: tcp://approved.example.test:8443", "http://approved.example.test:8443"},
		"docker-containers": {"sock-path: /var/run/docker.sock", "http://docker"},
		"environment":       {"location: Fixture", "https://air-quality-api.open-meteo.com"},
		"extension":         {"url: " + configured, configured},
		"ics-events":        {"sources: [{url: " + configured + "}]", configured},
		"latest-media":      {"server: " + configured, configured},
		"lobsters":          {"custom-url: " + configured, configured},
		"markdown":          {"source: Fixture", ""},
		"media-history":     {"server: " + configured, configured},
		"monitor":           {"sites: [{check-url: " + configured + "}]", configured},
		"now-playing":       {"server: " + configured, configured},
		"prometheus":        {"server: " + configured, configured},
		"reddit":            {"app-auth: {id: fixture-id}", "https://oauth.reddit.com"},
		"releases":          {"repositories: [{repository: 'gitlab:org/project', base-url: " + configured + "}]", configured},
		"repository":        {"repository: org/project", "https://api.github.com"},
		"rss":               {"feeds: [{url: " + configured + "}]", configured},
		"seerr":             {"server: " + configured, configured},
		"server-stats":      {"servers: [{type: remote, url: " + configured + "}]", configured},
		"torrenting":        {"server: " + configured, configured},
	}
	for kind := range widgetRegistry {
		if configEditorProviderProfileType(kind) {
			if _, exists := cases[kind]; !exists {
				t.Errorf("profile type %s has no audited origin", kind)
			}
		}
	}
	for kind := range microWidgetRegistry {
		if configEditorProviderProfileType(kind) {
			if _, exists := cases[kind]; !exists {
				t.Errorf("micro profile type %s has no audited origin", kind)
			}
		}
	}
	for kind, fixture := range cases {
		t.Run(kind, func(t *testing.T) {
			var yamlDoc yaml.Node
			if err := yaml.Unmarshal([]byte(fixture.source), &yamlDoc); err != nil {
				t.Fatal(err)
			}
			base := widgetBase{Type: kind, EditorProviderPolicy: editorProviderIsolatedPolicy}
			if err := base.configureEditorProviderPolicy(yamlDoc.Content[0]); err != nil {
				t.Fatal(err)
			}
			if fixture.origin != "" {
				request, err := http.NewRequest(http.MethodGet, fixture.origin+"/expected-path", nil)
				if err != nil || !base.editorProviderNetwork.permits(request) {
					t.Fatal("known origin was not approved")
				}
			} else if len(base.editorProviderNetwork.origins) != 0 {
				t.Fatal("local widget received a network origin")
			}
			unapproved, err := http.NewRequest(http.MethodGet, "https://other.example.test", nil)
			if err != nil || base.editorProviderNetwork.permits(unapproved) {
				t.Fatal("unrelated origin was approved")
			}
		})
	}
}

func TestEditorProviderDefaultsCannotSupplyTransportInputs(t *testing.T) {
	const yaml = `
widget-defaults:
  global:
    hide-header: true
    cache: 19s
  types:
    custom-api:
      headers: {X-Default-Authorization: inherited}
      basic-auth: {username: inherited, password: inherited}
      allow-insecure: true
      timeout: 31s
      cache-cron: "*/2 * * * *"
    rss:
      limit: 999
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: custom-api
            url: https://approved.example.test/primary
            method: PUT
            cache: 73s
            headers: {X-Recipe: explicit}
            body: {message: fixture}
            subrequests:
              detail: {url: 'https://secondary.example.test/detail', method: PATCH}
            template: Fixture
            editor-provider-policy: isolated-v1
          - type: custom-api
            url: https://legacy.example.test/primary
            subrequests:
              detail: {url: 'https://legacy.example.test/detail'}
            template: Legacy
          - type: rss
            editor-provider-policy: isolated-v1
            feeds: [{url: 'https://approved.example.test/feed'}]
          - type: rss
            feeds: [{url: 'https://legacy.example.test/feed'}]
`
	cfg, err := newConfigFromYAML([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	items := cfg.Pages[0].Columns[0].Widgets
	isolated := items[0].(*customAPIWidget)
	legacy := items[1].(*customAPIWidget)
	if isolated.httpRequest.Method != http.MethodPut || isolated.httpRequest.Header.Get("X-Recipe") != "explicit" ||
		isolated.httpRequest.Body == nil || !isolated.HideHeader || isolated.Subrequests["detail"].httpRequest.Method != http.MethodPatch {
		t.Fatal("isolated policy changed explicit inputs or presentation defaults")
	}
	for _, request := range []*CustomAPIRequest{isolated.CustomAPIRequest, isolated.Subrequests["detail"]} {
		if request.httpRequest.Header.Get("X-Default-Authorization") != "" || request.BasicAuth.Username != "" ||
			request.BasicAuth.Password != "" || request.AllowInsecure || time.Duration(request.Timeout) == 31*time.Second {
			t.Fatal("ordinary defaults reached a copied recipe request")
		}
	}
	if legacy.httpRequest.Header.Get("X-Default-Authorization") != "inherited" ||
		legacy.BasicAuth.Username != "inherited" || legacy.Subrequests["detail"].BasicAuth.Password != "inherited" ||
		!legacy.AllowInsecure || time.Duration(legacy.Timeout) != 31*time.Second {
		t.Fatal("ordinary YAML lost existing request default behavior")
	}
	isolatedRSS, legacyRSS := items[2].(*rssWidget), items[3].(*rssWidget)
	if isolated.CustomCacheCron != "" || time.Duration(isolated.CustomCacheDuration) != 73*time.Second ||
		time.Duration(isolatedRSS.CustomCacheDuration) != 2*time.Hour || isolatedRSS.Limit != 25 ||
		legacy.CustomCacheCron != "*/2 * * * *" || time.Duration(legacyRSS.CustomCacheDuration) != 19*time.Second || legacyRSS.Limit != 999 {
		t.Fatal("guarded widget inherited operator request frequency or volume")
	}
	inspector := configInspectorBuilder{config: cfg}
	fields := inspector.widgetFields(nil, isolatedRSS, "rss", "widget")
	limit := slices.IndexFunc(fields, func(field configInspectorField) bool { return field.Name == "limit" })
	if limit < 0 || fields[limit].Value == nil || *fields[limit].Value != "25" || fields[limit].Origin != "Built-in widget default" {
		t.Fatal("inspector presented an ignored request limit as inherited")
	}
	for _, approved := range []string{isolated.URL, isolated.Subrequests["detail"].URL} {
		req, _ := http.NewRequest(http.MethodGet, approved, nil)
		if !isolated.editorProviderNetwork.permits(req) {
			t.Fatal("explicit primary or secondary origin was omitted")
		}
	}
}

func TestEditorProviderRejectsBrowserAndProxyModes(t *testing.T) {
	for _, widget := range []string{
		"type: rss\nfeeds: [{url: 'https://feed.example.test', use-playwright: true}]",
		"type: reddit\nsubreddit: test\nuse-playwright: true",
		"type: reddit\nsubreddit: test\nproxy: https://relay.example.test",
	} {
		yaml := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - " +
			strings.ReplaceAll(widget, "\n", "\n            ") + "\n            editor-provider-policy: isolated-v1\n"
		cfg, err := newConfigFromParsedYAML(&parsedYAMLConfig{Contents: []byte(yaml)})
		if err != nil {
			t.Fatal(err)
		}
		if invalid, ok := cfg.Pages[0].Columns[0].Widgets[0].(*invalidConfiguredWidget); !ok ||
			!errors.Is(invalid.configError, errEditorProviderDestination) {
			t.Fatalf("browser or proxy mode escaped the scoped policy: %s", widget)
		}
	}
}
