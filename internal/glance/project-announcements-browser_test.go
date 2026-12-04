package glance

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProjectAnnouncementBrowser(t *testing.T) {
	if os.Getenv("GLANCE_PROJECT_ANNOUNCEMENT_BROWSER") != "1" {
		t.Skip("Run make project-announcement-check for Chromium qualification")
	}
	secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state.json")
	auth := fmt.Sprintf("server:\n  personal-state: {enabled: true, path: %q}\nauth:\n  secret-key: %s\n"+
		"  users:\n    alice: {password: fixture-password}\n    bob: {password: fixture-password}\n"+
		"  guest:\n    enabled: true\n    dashboards: {Default: [home]}\ndashboards: {Default: [home]}\n",
		statePath, secret)
	liveAuth := strings.Replace(auth, statePath, filepath.Join(t.TempDir(), "state.json"), 1)
	formalAuth := strings.Replace(auth, statePath, filepath.Join(t.TempDir(), "state.json"), 1)
	const themes = "theme:\n  presets:\n    evening: {light: false}\n    daylight: {light: true}\n"
	row := func(id, title string, hour int) string {
		return fmt.Sprintf("| 2026-12-03T%02d:00:00Z | [%s](%s) | all |\n", hour, title, id)
	}
	initial := projectTestIndex + projectTestRow + row("maintenance-window", "Maintenance window", 21)
	var long strings.Builder
	long.WriteString(projectTestIndex)
	for i := range 24 {
		long.WriteString(row(fmt.Sprintf("notice-%02d", i), fmt.Sprintf("Notice %02d: %s details", i, strings.Repeat("Long publication title ", 8)), i))
	}
	fixtures := make(map[string]*applicationRuntime)
	for _, fixture := range []struct{ name, config, index string }{
		{"normal", "dashboards: {Default: [home]}\n", initial}, {"live", liveAuth, initial}, {"empty", "", projectTestIndex},
		{"unavailable", "", "invalid index"}, {"maximum", "", long.String()},
		{"custom-text", "branding: {logo-text: 'Glance Fixture', show-whats-new: false, show-github-star: false}\n", initial},
		{"custom-image", "branding: {logo-url: '/fixture-logo.svg'}\n", initial},
		{"hidden", "", initial}, {"disabled", "branding: {show-announcements: false}\n", initial},
		{"authenticated", auth, initial},
		{"formal", formalAuth, initial},
	} {
		page := strings.Replace(projectTestPage, "widgets: []", "widgets:\n          - type: clock\n            title: Local time\n"+
			"          - type: bookmarks\n            title: Project resources\n            groups:\n"+
			"              - title: Documentation\n                links:\n"+
			"                  - title: Glance documentation\n                    url: https://example.test/docs\n", 1)
		if fixture.name == "hidden" {
			page = strings.Replace(page, "  - name: Home\n", "  - name: Home\n    hide-desktop-navigation: true\n", 1)
		}
		config, err := newConfigFromYAML([]byte(page + themes + fixture.config))
		if err != nil {
			t.Fatal(err)
		}
		app, err := prepareApplication(config, applicationPreparation{
			projectAnnouncements: &projectAnnouncementCache{next: time.Now()},
			projectClient: projectTestDoer(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != projectIndexURL {
					return nil, fmt.Errorf("unexpected fixture index URL")
				}
				return projectTestReply(200, fixture.index, ""), nil
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime := app.newRuntime()
		if fixture.name == "formal" {
			app.Version = testCurrentReleaseVersion
			app.releaseStatus.set(releaseStatusResult{InstalledNotesHTML: "<p>Formal release fixture notes.</p>"})
			app.projectAnnouncements.refresh(context.Background(), app.projectClient)
		} else {
			runtime.start()
		}
		t.Cleanup(runtime.stop)
		fixtures[fixture.name] = runtime
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/fixture-logo.svg" {
			http.ServeFile(w, r, "static/favicon.svg")
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/fixture-project/") {
			app := fixtures["live"].app
			index := projectTestIndex
			switch strings.TrimPrefix(r.URL.Path, "/fixture-project/") {
			case "arrival":
				index = initial + row("news-arrival", "Live news arrival", 23)
			case "rename":
				index = strings.Replace(initial, "Welcome to Project Announcements", "Updated welcome title", 1)
			case "withdraw":
			default:
				http.NotFound(w, r)
				return
			}
			if app.projectAnnouncements.refresh(r.Context(), projectTestDoer(func(*http.Request) (*http.Response, error) {
				return projectTestReply(200, index, ""), nil
			})) {
				app.liveUpdates.publishProjectAnnouncements()
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		runtime := fixtures[r.Header.Get("X-Glance-Project-Fixture")]
		if runtime == nil {
			http.NotFound(w, r)
			return
		}
		runtime.handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "node", "testdata/visual/project-announcements-browser.js", server.URL)
	command.Dir = "../.."
	command.Env = append(os.Environ(), "NO_PROXY=localhost,127.0.0.1", "no_proxy=localhost,127.0.0.1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("project announcements browser: %v\n%s", err, output)
	}
	t.Log(string(output))
}
