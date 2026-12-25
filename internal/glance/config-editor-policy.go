package glance

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type configEditorSettings struct {
	Enabled                       bool                                     `yaml:"enabled"`
	Origin                        string                                   `yaml:"origin" editor:"protected"`
	Origins                       []string                                 `yaml:"origins" editor:"protected"`
	AllowInsecure                 bool                                     `yaml:"allow-insecure" editor:"protected"`
	Recovery                      string                                   `yaml:"recovery-directory"`
	Coordination                  string                                   `yaml:"coordination"`
	RestrictedTemplates           bool                                     `yaml:"restricted-templates"`
	MountpointProfiles            map[string]configEditorMountpointProfile `yaml:"mountpoint-profiles" editor:"protected"`
	AssetProfiles                 map[string]configEditorAssetProfile      `yaml:"asset-profiles" editor:"protected"`
	FileProfileRoot               string                                   `yaml:"file-profile-root" editor:"protected"`
	FileProfiles                  map[string]configEditorFileProfile       `yaml:"file-profiles" editor:"protected"`
	AccessRuleMigration           bool                                     `yaml:"access-rule-migration"`
	ProviderProfiles              configEditorProviderProfiles             `yaml:"provider-profiles"`
	AllowLegacyProviderRemoval    bool                                     `yaml:"allow-legacy-provider-removal" editor:"protected"`
	approvedOrigins               []string
	originPresent, originsPresent bool
}

// Decode an auxiliary key map so explicit null properties and YAML merges have
// the same presence semantics as ordinary values.
func (editor *configEditorSettings) UnmarshalYAML(node *yaml.Node) error {
	type settings configEditorSettings
	if err := node.Decode((*settings)(editor)); err != nil {
		return err
	}
	var fields map[string]yaml.Node
	if err := node.Decode(&fields); err != nil {
		return err
	}
	_, editor.originPresent = fields["origin"]
	_, editor.originsPresent = fields["origins"]
	return nil
}

type configEditorPrivilege uint8

const (
	configEditorProfilePrivilege configEditorPrivilege = 1 << iota
	configEditorAccessRoutePrivilege
)

func (a *application) canUseConfigEditorPrivilege(session authenticatedSession, privilege configEditorPrivilege) bool {
	if privilege == 0 {
		return true
	}
	if session.Method == authMethodGuest || !a.canWriteConfig(session) ||
		privilege & ^(configEditorProfilePrivilege|configEditorAccessRoutePrivilege) != 0 {
		return false
	}
	if privilege&configEditorProfilePrivilege != 0 && !a.Config.Auth.ConfigEditorProfileWriters.matches(session) {
		return false
	}
	return privilege&configEditorAccessRoutePrivilege == 0 ||
		a.Config.Server.ConfigInspector.Editor.AccessRuleMigration && a.Config.Auth.ConfigEditorRouteWriters.matches(session)
}

func validateConfigEditor(c *config) error {
	editor := &c.Server.ConfigInspector.Editor
	if err := validateConfigEditorFileProfiles(editor.FileProfileRoot, editor.FileProfiles); err != nil {
		return err
	}
	if err := validateConfigEditorProviderProfiles(editor.ProviderProfiles, editor.RestrictedTemplates); err != nil {
		return err
	}
	if err := validateConfigInspectorGrants(c, c.Auth.ConfigEditorProfileWriters, "auth.config-editor-profile-writers"); err != nil {
		return err
	}
	if err := validateConfigInspectorGrants(c, c.Auth.ConfigEditorRouteWriters, "auth.config-editor-route-writers"); err != nil {
		return err
	}
	if !editor.Enabled {
		return nil
	}
	if !c.Server.ConfigInspector.Enabled || c.Auth.ConfigInspectorWriters.empty() {
		return errors.New("server.config-inspector.editor requires inspection and explicit writer grants")
	}
	if err := editor.configureOrigins(); err != nil {
		return err
	}
	if err := validateConfigEditorAssetProfiles(editor.AssetProfiles); err != nil {
		return err
	}
	if editor.Coordination != "cooperative" || !filepath.IsAbs(editor.Recovery) || filepath.Clean(editor.Recovery) != editor.Recovery {
		return errors.New("server.config-inspector.editor requires cooperative coordination and an absolute recovery-directory")
	}
	return validateConfigEditorMountpointProfiles(editor.MountpointProfiles)
}

func (editor *configEditorSettings) configureOrigins() error {
	const property = "server.config-inspector.editor."
	singular := editor.originPresent || editor.Origin != ""
	plural := editor.originsPresent || editor.Origins != nil
	if singular && plural {
		return errors.New(property + "origin and origins are mutually exclusive")
	}
	values, field := editor.Origins, "origins"
	if singular {
		values, field = []string{editor.Origin}, "origin"
	}
	if len(values) == 0 {
		return errors.New(property + "requires a nonempty origin or origins list")
	}
	approved := make([]string, 0, len(values))
	for index, raw := range values {
		location := property + field
		if plural {
			location = fmt.Sprintf("%s[%d]", location, index)
		}
		origin, ok := configEditorOrigin(raw)
		if !ok {
			return errors.New(location + " must be an exact HTTP or HTTPS origin")
		}
		if strings.HasPrefix(origin, "http://") && !editor.AllowInsecure {
			return errors.New(location + " requires allow-insecure: true for HTTP")
		}
		if slices.Contains(approved, origin) {
			return errors.New(location + " duplicates an approved origin after normalization")
		}
		approved = append(approved, origin)
	}
	editor.approvedOrigins = approved
	return nil
}

func (editor *configEditorSettings) httpEditingEnabled() bool {
	return editor.Enabled && editor.AllowInsecure && slices.ContainsFunc(editor.approvedOrigins, func(origin string) bool {
		return strings.HasPrefix(origin, "http://")
	})
}

func configEditorHTTPSOrigin(raw string) (string, bool) {
	origin, ok := configEditorOrigin(raw)
	return origin, ok && strings.HasPrefix(origin, "https://")
}

func configEditorOrigin(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.Opaque != "" || u.Path != "" || u.User != nil || strings.ContainsAny(raw, "?#\\,") {
		return "", false
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	bracketed := strings.HasPrefix(u.Host, "[")
	if host == "" || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	if address, err := netip.ParseAddr(host); err == nil {
		if address.Zone() != "" || address.Is6() != bracketed {
			return "", false
		}
		host = address.String()
	} else {
		// Browsers can interpret final numeric labels as alternative IPv4 forms.
		hostname := strings.TrimSuffix(host, ".")
		last := hostname[strings.LastIndexByte(hostname, '.')+1:]
		numeric := strings.Trim(last, "0123456789") == "" ||
			strings.HasPrefix(last, "0x") && strings.Trim(last[2:], "0123456789abcdef") == ""
		_, name, err := parseTrustedProxy(host)
		if bracketed || err != nil || name == "" || numeric {
			return "", false
		}
	}
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", false
		}
		if !(u.Scheme == "https" && number == 443 || u.Scheme == "http" && number == 80) {
			return u.Scheme + "://" + net.JoinHostPort(host, strconv.Itoa(number)), true
		}
	}
	if bracketed {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host, true
}

func (a *application) canWriteConfig(session authenticatedSession) bool {
	return a.Config.Server.ConfigInspector.Editor.Enabled &&
		a.hasConfigWriterGrant(session) && a.canInspectConfig(session)
}

func (a *application) hasConfigWriterGrant(session authenticatedSession) bool {
	if session.Method == authMethodOIDC {
		principal, err := decodeOIDCPrincipal(session.Principal)
		if err != nil || principal.Issuer != a.Config.Auth.OIDC.Issuer {
			return false
		}
	}
	return a.Config.Auth.ConfigInspectorWriters.matches(session)
}

// configEditorDestination verifies the endpoint independently of the fetch
// and Origin checks that restrict access to editor APIs.
func (a *application) configEditorDestination(r *http.Request) (string, bool) {
	scheme := "https"
	if r.TLS == nil {
		scheme = "http"
		proto := r.Header.Values("X-Forwarded-Proto")
		hosts := r.Header.Values("X-Forwarded-Host")
		trusted := a.hasExplicitTrustedProxies() && a.requestIsFromTrustedProxy(r)
		if len(proto) != 0 || len(hosts) != 0 || trusted {
			if !trusted || len(proto) != 1 || (proto[0] != "http" && proto[0] != "https") {
				return "", false
			}
			scheme = proto[0]
			if len(hosts) != 0 {
				forwarded, ok := configEditorOrigin(scheme + "://" + hosts[0])
				destination, valid := configEditorOrigin(scheme + "://" + r.Host)
				if len(hosts) != 1 || !ok || !valid || forwarded != destination {
					return "", false
				}
			}
		}
	}
	editor := &a.Config.Server.ConfigInspector.Editor
	destination, ok := configEditorOrigin(scheme + "://" + r.Host)
	return destination, ok && (scheme == "https" || editor.AllowInsecure) &&
		slices.Contains(editor.approvedOrigins, destination)
}

func (a *application) acceptsConfigEditorDestination(r *http.Request) bool {
	_, ok := a.configEditorDestination(r)
	return ok
}

func (a *application) acceptsConfigEditorRequest(r *http.Request, mutation bool) bool {
	_, ok := a.configEditorRequestOrigin(r, mutation)
	return ok
}

func (a *application) configEditorRequestOrigin(r *http.Request, mutation bool) (string, bool) {
	destination, ok := a.configEditorDestination(r)
	if !ok {
		return "", false
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" && (mutation || sites[0] != "none") {
		return "", false
	}
	origins := r.Header.Values("Origin")
	if !mutation && len(origins) == 0 {
		return destination, true
	}
	if len(origins) != 1 {
		return "", false
	}
	got, ok := configEditorOrigin(origins[0])
	return destination, ok && got == destination
}
