package glance

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

type configEditorSettings struct {
	Enabled                    bool                                     `yaml:"enabled"`
	Origin                     string                                   `yaml:"origin"`
	Recovery                   string                                   `yaml:"recovery-directory"`
	Coordination               string                                   `yaml:"coordination"`
	RestrictedTemplates        bool                                     `yaml:"restricted-templates"`
	MountpointProfiles         map[string]configEditorMountpointProfile `yaml:"mountpoint-profiles" editor:"protected"`
	AssetProfiles              map[string]configEditorAssetProfile      `yaml:"asset-profiles" editor:"protected"`
	FileProfileRoot            string                                   `yaml:"file-profile-root" editor:"protected"`
	FileProfiles               map[string]configEditorFileProfile       `yaml:"file-profiles" editor:"protected"`
	AccessRuleMigration        bool                                     `yaml:"access-rule-migration"`
	ProviderProfiles           map[string]configEditorProviderProfile   `yaml:"provider-profiles"`
	AllowLegacyProviderRemoval bool                                     `yaml:"allow-legacy-provider-removal" editor:"protected"`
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
	origin, ok := configEditorHTTPSOrigin(editor.Origin)
	if !ok {
		return errors.New("server.config-inspector.editor.origin must be an HTTPS origin")
	}
	editor.Origin = origin
	if err := validateConfigEditorAssetProfiles(editor.AssetProfiles); err != nil {
		return err
	}
	if editor.Coordination != "cooperative" || !filepath.IsAbs(editor.Recovery) || filepath.Clean(editor.Recovery) != editor.Recovery {
		return errors.New("server.config-inspector.editor requires cooperative coordination and an absolute recovery-directory")
	}
	return validateConfigEditorMountpointProfiles(editor.MountpointProfiles)
}

func configEditorHTTPSOrigin(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" ||
		u.User != nil || strings.ContainsAny(raw, "?#\\,") {
		return "", false
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if host == "" || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	if strings.Contains(host, ":") {
		address, err := netip.ParseAddr(host)
		if err != nil || !address.Is6() || address.Zone() != "" {
			return "", false
		}
		host = address.String()
	} else {
		for _, character := range host {
			if !(character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '-' || character == '.') {
				return "", false
			}
		}
	}
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", false
		}
		if number != 443 {
			return "https://" + net.JoinHostPort(host, strconv.Itoa(number)), true
		}
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host, true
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

// acceptsConfigEditorDestination verifies the HTTPS endpoint independently of
// the fetch and origin checks that restrict access to editor APIs.
func (a *application) acceptsConfigEditorDestination(r *http.Request) bool {
	origin := a.Config.Server.ConfigInspector.Editor.Origin
	if destination, ok := configEditorHTTPSOrigin("https://" + r.Host); !ok || destination != origin {
		return false
	}
	if r.TLS == nil {
		proto := r.Header.Values("X-Forwarded-Proto")
		if !a.hasExplicitTrustedProxies() || !a.requestIsFromTrustedProxy(r) ||
			len(proto) != 1 || proto[0] != "https" {
			return false
		}
		if hosts := r.Header.Values("X-Forwarded-Host"); len(hosts) != 0 {
			forwarded, ok := configEditorHTTPSOrigin("https://" + hosts[0])
			if len(hosts) != 1 || !ok || forwarded != origin {
				return false
			}
		}
	}
	return true
}

func (a *application) acceptsConfigEditorRequest(r *http.Request, mutation bool) bool {
	if !a.acceptsConfigEditorDestination(r) {
		return false
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" && (mutation || sites[0] != "none") {
		return false
	}
	origins := r.Header.Values("Origin")
	if !mutation && len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	got, ok := configEditorHTTPSOrigin(origins[0])
	return ok && got == a.Config.Server.ConfigInspector.Editor.Origin
}
