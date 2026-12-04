package glance

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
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

func (grants configInspectorGrants) empty() bool {
	return len(grants.LocalUsers)+len(grants.OIDCUsers)+len(grants.OIDCSubjects) == 0
}

func validateConfigInspector(c *config, parsed *parsedYAMLConfig, sources *configSemanticSources) error {
	grants := c.Auth.ConfigInspector
	if c.Server.ConfigInspector.Enabled && grants.empty() && c.Auth.ConfigInspectorWriters.empty() {
		return semanticConfigDiagnostic(parsed, semanticSourceLine(sources.serverConfigInspector, sources.server, sources.root),
			errors.New("server.config-inspector.enabled requires at least one explicit inspector or writer grant"))
	}
	line := semanticSourceLine(sources.authConfigInspector, sources.auth, sources.root)
	if err := validateConfigInspectorGrants(c, grants, "auth.config-inspector"); err != nil {
		return semanticConfigDiagnostic(parsed, line, err)
	}
	if err := validateConfigInspectorGrants(c, c.Auth.ConfigInspectorWriters, "auth.config-inspector-writers"); err != nil {
		return semanticConfigDiagnostic(parsed, semanticSourceLine(sources.authConfigInspectorWriters, sources.auth, sources.root), err)
	}
	if err := validateConfigEditor(c); err != nil {
		return semanticConfigDiagnostic(parsed, semanticSourceLine(sources.serverConfigInspector, sources.server, sources.root), err)
	}
	return nil
}

func validateConfigInspectorGrants(c *config, grants configInspectorGrants, key string) error {
	localUsers := make(map[string]bool, len(grants.LocalUsers))
	for _, username := range grants.LocalUsers {
		if c.Auth.Users[username] == nil {
			return errors.New(key + ".local-users must name configured local users")
		}
		if localUsers[username] {
			return errors.New(key + ".local-users contains a duplicate grant")
		}
		localUsers[username] = true
	}
	if len(grants.OIDCUsers) > 0 && c.Auth.OIDC.Issuer == "" {
		return errors.New(key + ".oidc-users requires a configured OIDC provider")
	}
	oidcUsers := make(map[string]bool, len(grants.OIDCUsers))
	for _, email := range grants.OIDCUsers {
		normalized := normalizeOIDCEmail(email)
		if normalized == "" {
			return errors.New(key + ".oidc-users entries must not be empty")
		}
		if oidcUsers[normalized] {
			return errors.New(key + ".oidc-users contains a duplicate grant")
		}
		oidcUsers[normalized] = true
	}
	oidcSubjects := make(map[configInspectorOIDCSubject]bool, len(grants.OIDCSubjects))
	for _, subject := range grants.OIDCSubjects {
		if subject.Issuer == "" || subject.Issuer != c.Auth.OIDC.Issuer || strings.TrimSpace(subject.Subject) == "" {
			return errors.New(key + ".oidc-subjects requires the configured issuer and a nonempty subject")
		}
		if _, err := encodeOIDCPrincipal(subject.Issuer, subject.Subject); err != nil {
			return errors.New(key + ".oidc-subjects contains an invalid principal")
		}
		if oidcSubjects[subject] {
			return errors.New(key + ".oidc-subjects contains a duplicate grant")
		}
		oidcSubjects[subject] = true
	}
	return nil
}

func (a *application) canInspectConfig(session authenticatedSession) bool {
	if !a.Config.Server.ConfigInspector.Enabled || !a.RequiresAuth {
		return false
	}
	if !a.Config.Auth.ConfigInspector.matches(session) && !a.hasConfigWriterGrant(session) {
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

func (grants configInspectorGrants) matches(session authenticatedSession) bool {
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
		App                         *application
		Theme                       *themeProperties
		ReturnURL                   string
		Editor                      bool
		EditorRequiresSecureRequest bool
	}{App: a, Theme: &theme, ReturnURL: a.configInspectorReturnURL(r)}
	session, authenticated := a.resolveAuthenticatedSession(r, time.Now())
	if authenticated && a.canWriteConfig(session) {
		data.Editor = a.configEditor != nil && a.acceptsConfigEditorRequest(r, false)
		data.EditorRequiresSecureRequest = !data.Editor
	}
	var response bytes.Buffer
	if err := configInspectorTemplate().Execute(&response, data); err != nil {
		writeInternalServerError(w, "Unable to render configuration inspector", err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(response.Bytes())
}

func (a *application) configInspectorReturnURL(r *http.Request) string {
	base := a.Config.Server.BaseURL
	query := r.URL.Query()
	dashboardIndex, dashboardErr := strconv.Atoi(query.Get("dashboard"))
	pageIndex, pageErr := strconv.Atoi(query.Get("page"))
	if dashboardErr != nil || pageErr != nil || dashboardIndex < 0 || dashboardIndex >= len(a.dashboards) ||
		pageIndex < 0 || pageIndex >= len(a.Config.Pages) {
		return base + "/"
	}
	dashboard := a.dashboards[dashboardIndex]
	page := &a.Config.Pages[pageIndex]
	if !slices.Contains(dashboard.Pages, page) {
		return base + "/"
	}
	if dashboard != a.defaultDashboard {
		base += "/" + dashboard.Slug
	}
	return base + "/" + page.Slug
}

func (a *application) canOfferConfigEditor(r *http.Request, session authenticatedSession) bool {
	// The menu probe runs from the dashboard origin after navigation.
	return a.configEditor != nil && a.canWriteConfig(session) && a.acceptsConfigEditorDestination(r)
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
