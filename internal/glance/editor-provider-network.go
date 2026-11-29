package glance

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"
)

const editorProviderIsolatedPolicy = "isolated-v1"
const editorProviderPolicyKey = "editor-provider-policy"

var errEditorProviderDestination = errors.New("request is outside the copied provider destination policy")

type editorProviderContextKey struct{}

// The runtime policy is derived from the widget's own compiled YAML. Catalog
// changes do not modify running copies or act as a reference revocation.
type editorProviderNetwork struct {
	origins []*url.URL
}

func editorProviderNetworkFor(ctx context.Context) *editorProviderNetwork {
	policy, _ := ctx.Value(editorProviderContextKey{}).(*editorProviderNetwork)
	return policy
}

func configEditIsolatedProvider(item widget) bool {
	base, ok := widgetBaseOf(item)
	return ok && base.EditorProviderPolicy == editorProviderIsolatedPolicy
}

func editorProviderProxy(request *http.Request) (*url.URL, error) {
	if editorProviderNetworkFor(request.Context()) != nil {
		return nil, nil
	}
	return http.ProxyFromEnvironment(request)
}

func (policy *editorProviderNetwork) permits(request *http.Request) bool {
	if request.URL == nil || request.URL.User != nil ||
		request.Host != "" && !strings.EqualFold(request.Host, request.URL.Host) ||
		request.Header.Get("Host") != "" {
		return false
	}
	for _, origin := range policy.origins {
		if httpURLsShareOrigin(origin, request.URL) {
			return true
		}
	}
	return false
}

func editorProviderField(node *yaml.Node, key string) *yaml.Node {
	_, field := configEditMappingValue(node, key)
	return field
}

func editorProviderText(node *yaml.Node, key string) string {
	if field := editorProviderField(node, key); field != nil && field.Kind == yaml.ScalarNode && field.ShortTag() == "!!str" {
		return field.Value
	}
	return ""
}

func editorProviderFlag(node *yaml.Node, key string) bool {
	var enabled bool
	field := editorProviderField(node, key)
	return field != nil && (field.Decode(&enabled) != nil || enabled)
}

// Each entry names the fields read by that provider's request construction.
// Browser links, icons and presentation URLs never contribute network origins.
func (base *widgetBase) configureEditorProviderPolicy(node *yaml.Node) error {
	if base.EditorProviderPolicy == "" {
		return nil
	}
	if base.EditorProviderPolicy != editorProviderIsolatedPolicy || !configEditorProviderProfileType(base.Type) ||
		!directConfigEditorMapping(node) {
		return errEditorProviderDestination
	}
	network := &editorProviderNetwork{}
	var endpoints []string
	addCollection := func(field string, address func(*yaml.Node) string) {
		if collection := editorProviderField(node, field); collection != nil && collection.Kind == yaml.SequenceNode {
			for _, item := range collection.Content {
				endpoint := address(item)
				endpoints = append(endpoints, endpoint)
			}
		}
	}
	fallback := func(value, defaultURL string) string {
		if value == "" {
			return defaultURL
		}
		return value
	}
	switch base.Type {
	case "arr", "latest-media", "media-history", "now-playing", "prometheus", "seerr", "torrenting":
		endpoints = append(endpoints, editorProviderText(node, "server"))
	case "dns-stats", "extension":
		endpoints = append(endpoints, editorProviderText(node, "url"))
	case "change-detection":
		endpoints = append(endpoints, fallback(editorProviderText(node, "instance-url"), "https://www.changedetection.io"))
	case "dilbert":
		endpoints = append(endpoints, fallback(editorProviderText(node, "archive-url"), defaultDilbertArchiveURL))
	case "lobsters":
		endpoints = append(endpoints, fallback(editorProviderText(node, "custom-url"),
			fallback(editorProviderText(node, "instance-url"), "https://lobste.rs")))
	case "custom-api":
		endpoints = append(endpoints, editorProviderText(node, "url"))
		if sub := editorProviderField(node, "subrequests"); sub != nil && sub.Kind == yaml.MappingNode {
			for i := 1; i < len(sub.Content); i += 2 {
				endpoints = append(endpoints, editorProviderText(sub.Content[i], "url"))
			}
		}
	case "calendar", "ics-events":
		addCollection("sources", func(source *yaml.Node) string { return editorProviderText(source, "url") })
	case "monitor":
		addCollection("sites", func(site *yaml.Node) string {
			return fallback(editorProviderText(site, "check-url"), editorProviderText(site, "url"))
		})
	case "server-stats":
		addCollection("servers", func(server *yaml.Node) string { return editorProviderText(server, "url") })
	case "rss":
		valid := true
		addCollection("feeds", func(feed *yaml.Node) string {
			valid = valid && !editorProviderFlag(feed, "use-playwright")
			return editorProviderText(feed, "url")
		})
		if !valid {
			return errEditorProviderDestination
		}
	case "reddit":
		// Official app authentication uses the two known service origins.
		// A browser, remote relay or forward proxy has its own request policy.
		auth := editorProviderField(node, "app-auth")
		if editorProviderFlag(node, "use-playwright") || editorProviderField(node, "proxy") != nil ||
			editorProviderText(node, "request-url-template") != "" || editorProviderText(auth, "id") == "" {
			return errEditorProviderDestination
		}
		endpoints = append(endpoints, "https://www.reddit.com", "https://oauth.reddit.com")
	case "docker", "docker-containers":
		source := editorProviderText(node, "sock-path")
		if strings.Contains(source, "://") {
			endpoint, err := dockerContainersRemoteSourceURL(source)
			if err != nil {
				return errEditorProviderDestination
			}
			endpoints = append(endpoints, endpoint)
		} else {
			if source == "" {
				return errEditorProviderDestination
			}
			endpoints = append(endpoints, "http://docker")
		}
	case "repository":
		endpoints = append(endpoints, "https://api.github.com")
	case "releases":
		addCollection("repositories", func(repository *yaml.Node) string {
			var request releaseRequest
			if err := repository.Decode(&request); err != nil {
				return ""
			}
			switch request.source {
			case releaseSourceGithub:
				endpoints = append(endpoints, "https://github.com")
				return "https://api.github.com"
			case releaseSourceGHCR:
				return "https://api.github.com"
			case releaseSourceDockerHub:
				return "https://hub.docker.com"
			case releaseSourceGitlab:
				return fallback(request.BaseURL, "https://gitlab.com")
			case releaseSourceCodeberg:
				return fallback(request.BaseURL, "https://codeberg.org")
			}
			return ""
		})
	case "environment":
		endpoints = append(endpoints, "https://geocoding-api.open-meteo.com", "https://air-quality-api.open-meteo.com",
			"https://pollenapi.com", stLouisCountyPollenURL)
	}
	for _, endpoint := range endpoints {
		if endpoint == "" {
			continue
		}
		origin, err := url.Parse(endpoint)
		if err != nil || origin.Hostname() == "" || origin.User != nil || origin.Opaque != "" ||
			origin.Scheme != "http" && origin.Scheme != "https" {
			return errEditorProviderDestination
		}
		network.origins = append(network.origins, origin)
	}
	base.editorProviderNetwork = network
	return nil
}
