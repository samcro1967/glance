package glance

import (
	"context"
	"encoding/json"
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

func TestReleaseAnnouncementBrowser(t *testing.T) {
	if os.Getenv("GLANCE_RELEASE_ANNOUNCEMENT_BROWSER") != "1" {
		t.Skip("Run make release-announcement-check for Chromium qualification")
	}
	secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state.json")
	authenticated := fmt.Sprintf(`
server:
  personal-state: {enabled: true, path: %q}
auth:
  secret-key: %s
  users:
    alice: {password: fixture-password}
    bob: {password: fixture-password}
`, statePath, secret)
	const page = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets: []\n"
	const themes = "theme:\n  presets:\n    evening: {light: false}\n    daylight: {light: true}\n"
	store, err := newPersonalStateStore(statePath)
	if err != nil {
		t.Fatal(err)
	}
	handlers := make(map[string]http.Handler)
	for _, fixture := range []struct {
		name, version, config, body string
	}{
		{name: "dev", version: "dev"},
		{name: "no-notes", version: testCurrentReleaseVersion},
		{name: "no-announcement", version: testCurrentReleaseVersion, config: "branding: {show-whats-new: false}\n"},
		{name: "no-star", version: "dev", config: "branding: {show-github-star: false}\n"},
		{name: "browser", version: testCurrentReleaseVersion, body: liveReleaseBrowserNotes},
		{name: "current", version: testCurrentReleaseVersion, config: authenticated, body: liveReleaseBrowserNotes},
		{name: "long", version: testCurrentReleaseVersion, config: authenticated,
			body: liveReleaseBrowserNotes + strings.Repeat("\n### Release detail\n\nKeyboard and scrolling qualification.\n", 35) +
				"\nEnd of release notes.\n"},
		{name: "upgrade", version: testNewerReleaseVersion, config: authenticated, body: liveReleaseBrowserNotes},
	} {
		cfg, err := newConfigFromYAML([]byte(page + themes + fixture.config))
		if err != nil {
			t.Fatal(err)
		}
		app, err := prepareApplication(cfg, applicationPreparation{personalState: store})
		if err != nil {
			t.Fatal(err)
		}
		app.Version = fixture.version
		if fixture.version != "dev" {
			body, err := json.Marshal(fixture.body)
			if err != nil {
				t.Fatal(err)
			}
			metadata, err := prepareInstalledForkReleaseMetadata(installedForkReleaseResponse{
				TagName: fixture.version, PublishedAt: testPublishedAt, Body: body,
			}, fixture.version, true)
			if err != nil {
				t.Fatal(err)
			}
			app.releaseStatus.set(releaseStatusResult{
				InstalledPublishedAt: metadata.PublishedAt, InstalledNotesHTML: metadata.NotesHTML,
			})
		}
		runtime := app.newRuntime()
		t.Cleanup(runtime.stop)
		handlers[fixture.name] = runtime.handler
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler := handlers[r.Header.Get("X-Glance-Release-Fixture")]
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "node", "testdata/visual/release-announcement-browser.js",
		server.URL, testCurrentReleaseVersion, testNewerReleaseVersion)
	command.Dir = "../.."
	command.Env = append(os.Environ(), "NO_PROXY=localhost,127.0.0.1", "no_proxy=localhost,127.0.0.1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("announcement browser: %v\n%s", err, output)
	}
	t.Log(string(output))
}

const liveReleaseBrowserNotes = "## Improvements\n\n- **Reviewed** release notes.\n" +
	"- ![Fixture image](https://external.invalid/image.png)\n" +
	"- [Unsafe](javascript:alert(1))\n<script>alert(1)</script>\n"
