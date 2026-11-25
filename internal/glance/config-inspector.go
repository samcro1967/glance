package glance

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"sync"
)

const configInspectorPath = "/api/config-inspector"

var configInspectorTemplate = sync.OnceValue(func() *template.Template {
	return mustParseTemplate("config-inspector.html")
})

type configInspectorOIDCSubject struct {
	Issuer  string `yaml:"issuer"`
	Subject string `yaml:"subject"`
}

type configInspectorGrants struct {
	LocalUsers   []string                     `yaml:"local-users"`
	OIDCUsers    []string                     `yaml:"oidc-users"`
	OIDCSubjects []configInspectorOIDCSubject `yaml:"oidc-subjects"`
}

func validateConfigInspector(c *config, parsed *parsedYAMLConfig, sources *configSemanticSources) error {
	grants := c.Auth.ConfigInspector
	if c.Server.ConfigInspector.Enabled && len(grants.LocalUsers)+len(grants.OIDCUsers)+len(grants.OIDCSubjects) == 0 {
		return semanticConfigDiagnostic(parsed, semanticSourceLine(sources.serverConfigInspector, sources.server, sources.root),
			errors.New("server.config-inspector.enabled requires at least one explicit inspector grant"))
	}
	line := semanticSourceLine(sources.authConfigInspector, sources.auth, sources.root)
	localUsers := make(map[string]bool, len(grants.LocalUsers))
	for _, username := range grants.LocalUsers {
		if c.Auth.Users[username] == nil {
			return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.local-users must name configured local users"))
		}
		if localUsers[username] {
			return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.local-users contains a duplicate grant"))
		}
		localUsers[username] = true
	}
	if len(grants.OIDCUsers) > 0 && c.Auth.OIDC.Issuer == "" {
		return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.oidc-users requires a configured OIDC provider"))
	}
	oidcUsers := make(map[string]bool, len(grants.OIDCUsers))
	for _, email := range grants.OIDCUsers {
		normalized := normalizeOIDCEmail(email)
		if normalized == "" {
			return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.oidc-users entries must not be empty"))
		}
		if oidcUsers[normalized] {
			return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.oidc-users contains a duplicate grant"))
		}
		oidcUsers[normalized] = true
	}
	oidcSubjects := make(map[configInspectorOIDCSubject]bool, len(grants.OIDCSubjects))
	for _, subject := range grants.OIDCSubjects {
		if subject.Issuer == "" || subject.Issuer != c.Auth.OIDC.Issuer || strings.TrimSpace(subject.Subject) == "" {
			return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.oidc-subjects requires the configured issuer and a nonempty subject"))
		}
		if _, err := encodeOIDCPrincipal(subject.Issuer, subject.Subject); err != nil {
			return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.oidc-subjects contains an invalid principal"))
		}
		if oidcSubjects[subject] {
			return semanticConfigDiagnostic(parsed, line, errors.New("auth.config-inspector.oidc-subjects contains a duplicate grant"))
		}
		oidcSubjects[subject] = true
	}
	return nil
}

func (a *application) canInspectConfig(session authenticatedSession) bool {
	if !a.Config.Server.ConfigInspector.Enabled || !a.RequiresAuth {
		return false
	}
	grants := a.Config.Auth.ConfigInspector
	switch session.Method {
	case authMethodLocal:
		if session.Principal == "" || !slices.Contains(grants.LocalUsers, session.Principal) {
			return false
		}
	case authMethodOIDC:
		principal, err := decodeOIDCPrincipal(session.Principal)
		if err != nil {
			return false
		}
		subjectGrant := slices.Contains(grants.OIDCSubjects, configInspectorOIDCSubject{
			Issuer:  principal.Issuer,
			Subject: principal.Subject,
		})
		if !subjectGrant && !matchesOIDCEmail(session.AuthorizationIdentity, grants.OIDCUsers) {
			return false
		}
	default:
		return false
	}
	if !a.authorization.canAccessAllDashboards(session.AuthorizationIdentity, a.dashboards) {
		return false
	}
	for _, dashboard := range a.dashboards {
		for _, page := range dashboard.Pages {
			if !a.authorization.canAccessDashboardPage(session.AuthorizationIdentity, dashboard, page) {
				return false
			}
		}
	}
	for i := range a.Config.Pages {
		if !a.authorization.canAccessPage(session.AuthorizationIdentity, &a.Config.Pages[i]) {
			return false
		}
	}
	return true
}

func (a *application) authorizeConfigInspector(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		http.Error(w, "Configuration inspector unavailable", http.StatusForbidden)
		return false
	}
	session, ok := a.authorizeSession(w, r)
	if !ok {
		http.Error(w, "Sign in to inspect configuration", http.StatusUnauthorized)
		return false
	}
	if !a.canInspectConfig(session) {
		http.Error(w, "Configuration inspector unavailable", http.StatusForbidden)
		return false
	}
	return true
}

func (a *application) handleConfigInspectorWorkspace(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeConfigInspector(w, r) {
		return
	}
	var request templateRequestData
	a.populateTemplateRequestData(&request, r, nil)
	theme := *request.Theme
	// Asset locations are operator configuration. The inspector uses the
	// semantic theme without placing configured image paths in its document.
	if theme.Page.BackgroundImage != "" {
		theme.Page.BackgroundImage = ""
		if err := theme.init(); err != nil {
			writeInternalServerError(w, "Unable to prepare configuration inspector theme", err)
			return
		}
	}
	data := struct {
		App   *application
		Theme *themeProperties
	}{a, &theme}
	var response bytes.Buffer
	if err := configInspectorTemplate().Execute(&response, data); err != nil {
		writeInternalServerError(w, "Unable to render configuration inspector", err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(response.Bytes())
}

func (a *application) handleConfigInspectorSnapshot(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeConfigInspector(w, r) {
		return
	}
	state := a.configInspector.Load()
	if state == nil {
		http.Error(w, "Configuration snapshot unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(state.response)
}
