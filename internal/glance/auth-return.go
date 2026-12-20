package glance

import (
	"net/http"
	"net/url"
	"strings"
)

// Login return paths are internal router paths, without the public base URL.
// Only known dashboard and page routes are accepted. The destination handlers
// remain responsible for authorization against the newly authenticated identity.
func (a *application) validLoginReturnPath(raw string) string {
	if raw == "" || raw == "/" || len(raw) > 2048 {
		return ""
	}
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed.IsAbs() || parsed.Host != "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return ""
	}
	path := parsed.Path
	if !strings.HasPrefix(path, "/") ||
		strings.Contains(path, "//") ||
		strings.ContainsAny(path, "\\\\?#") {
		return ""
	}
	for _, character := range path {
		if character < 32 || character == 127 {
			return ""
		}
	}
	canonical := (&url.URL{Path: path}).EscapedPath()
	if canonical != raw {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, part := range parts {
		if part == "." || part == ".." {
			return ""
		}
	}

	if len(parts) == 1 {
		if a.slugToDashboard[parts[0]] != nil {
			return canonical
		}
		if a.defaultDashboard == nil {
			if a.slugToPage[parts[0]] != nil {
				return canonical
			}
		} else {
			for _, page := range a.defaultDashboard.Pages {
				if page.Slug == parts[0] {
					return canonical
				}
			}
		}
	}

	if len(parts) == 2 {
		if dashboard := a.slugToDashboard[parts[0]]; dashboard != nil {
			if parts[1] == "" {
				return canonical
			}
			for _, page := range dashboard.Pages {
				if page.Slug == parts[1] {
					return canonical
				}
			}
		}
	}

	return ""
}

func (a *application) loginDestination(raw string) string {
	if destination := a.validLoginReturnPath(raw); destination != "" {
		return a.Config.Server.BaseURL + destination
	}
	return a.Config.Server.BaseURL + "/"
}

func (a *application) loginPageLocation(raw, reason string) string {
	location := a.Config.Server.BaseURL + "/login"
	query := url.Values{}
	if destination := a.validLoginReturnPath(raw); destination != "" {
		query.Set("return", destination)
	}
	if reason != "" {
		query.Set("reason", reason)
	}
	if len(query) != 0 {
		location += "?" + query.Encode()
	}
	return location
}

func (a *application) redirectPageToLogin(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, a.loginPageLocation(r.URL.EscapedPath(), ""), http.StatusSeeOther)
}
