package glance

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestConfigEditorRootedFileProfileRefresh(t *testing.T) {
	root := t.TempDir()
	requireEditRoot(t, root)
	note := writeEditSourceFixture(t, root, "welcome.md", "# Welcome from approved file\n")
	ics := writeEditSourceFixture(t, root, "events.ics", "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\n"+
		"UID:example\r\nDTSTART:20260907T180000Z\r\nDTEND:20260907T190000Z\r\nSUMMARY:Approved calendar event\r\n"+
		"END:VEVENT\r\nEND:VCALENDAR\r\n")
	providers := &widgetProviders{fileProfileRoot: root, fileProfiles: map[string]configEditorFileProfile{
		"welcome": {Kind: "markdown", Path: "welcome.md"},
		"events":  {Kind: "ics", Path: "events.ics"},
	}}
	noteWidget := &markdownWidget{FileProfile: "welcome"}
	if err := noteWidget.initialize(); err != nil {
		t.Fatal(err)
	}
	noteWidget.setProviders(providers)
	noteWidget.update(context.Background())
	if !strings.Contains(string(noteWidget.Content), "Welcome from approved file") {
		t.Fatal("approved Markdown did not render")
	}
	sources := []icsEventSource{{FileProfile: "events"}}
	calendar := &calendarWidget{Sources: sources}
	if err := calendar.initialize(); err != nil {
		t.Fatal(err)
	}
	calendar.setProviders(providers)
	calendar.now = fixedCalendarTestTime
	calendar.update(context.Background())
	events := &icsEventsWidget{Sources: sources}
	if err := events.initialize(); err != nil {
		t.Fatal(err)
	}
	events.setProviders(providers)
	events.now = fixedCalendarTestTime
	events.update(context.Background())
	for _, items := range [][]icsEvent{calendar.Events, events.Events} {
		if len(items) != 1 || items[0].Title != "Approved calendar event" {
			t.Fatal("Calendar and ICS Events should parse the same approved file")
		}
	}

	outside := writeEditSourceFixture(t, t.TempDir(), "outside.md", "Synthetic confidential marker")
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, note); err != nil {
		t.Fatal(err)
	}
	noteWidget.update(context.Background())
	if strings.Contains(string(noteWidget.Content), "Synthetic confidential marker") || noteWidget.Error == nil {
		t.Fatal("Markdown refresh accepted a symlink swapped in after an approved read")
	}
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, note); err != nil {
		t.Fatal(err)
	}
	if _, err := providers.readConfigFileProfile(context.Background(), "markdown", "welcome"); err != errConfigEditorFileProfile {
		t.Fatal("approved reader accepted a hard link to an outside file")
	}
	if err := os.Truncate(ics, configEditorFileProfileMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := providers.readConfigFileProfile(context.Background(), "ics", "events"); err != errConfigEditorFileProfile {
		t.Fatal("approved reader accepted an oversized ICS file")
	}
	if err := os.Remove(ics); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(ics, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := providers.readConfigFileProfile(context.Background(), "ics", "events"); err != errConfigEditorFileProfile {
		t.Fatal("approved reader accepted a non-regular file")
	}
	for _, path := range []string{"../outside.md", "nested/../outside.md", filepath.Join(root, "welcome.md")} {
		providers.fileProfiles["invalid"] = configEditorFileProfile{Kind: "markdown", Path: path}
		if _, err := providers.readConfigFileProfile(context.Background(), "markdown", "invalid"); err != errConfigEditorFileProfile {
			t.Fatal("approved reader accepted a path outside the canonical relative scope")
		}
	}
}

func TestConfigEditorFileProfileReloadInvalidatesContent(t *testing.T) {
	createApplication := func(root, file string) *application {
		t.Helper()
		return newGlanceTestApplication(t, "server:\n  config-inspector:\n    editor:\n      file-profile-root: "+
			strconv.Quote(root)+"\n      file-profiles:\n        note: {kind: markdown, path: "+strconv.Quote(file)+"}\n"+`pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: markdown
            file-profile: note
`)
	}
	root := t.TempDir()
	previous := createApplication(root, "old.md")
	for _, candidate := range []*application{createApplication(t.TempDir(), "old.md"), createApplication(root, "new.md")} {
		if previous.widgetReloadFingerprints[previous.refreshWidgets[0]] != candidate.widgetReloadFingerprints[candidate.refreshWidgets[0]] {
			t.Fatal("test requires the same widget definition with a changed operator catalog")
		}
		plan, err := prepareWidgetReloadReusePlan(previous, candidate)
		if err != nil || len(plan) != 0 {
			t.Fatal("reload retained cached widget content across a file profile authority change")
		}
	}
}

func TestConfigEditorFileProfileProviderCapability(t *testing.T) {
	files := t.TempDir()
	requireEditRoot(t, files)
	const privatePath = "daily-notes.md"
	writeEditSourceFixture(t, files, privatePath, "An approved note.")
	writeEditSourceFixture(t, files, "calendar.ics", "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nEND:VCALENDAR\r\n")
	t.Setenv("GLANCE_EDITOR_TEST_FILE", "calendar.ics")
	const privateValue = "synthetic-private-markdown-value"
	t.Setenv("GLANCE_EDITOR_TEST_FILE_CONTENT", privateValue)
	t.Setenv("GLANCE_EDITOR_TEST_FILE_OUTSIDE", writeEditSourceFixture(t, t.TempDir(), "secret.md", privateValue))
	editor, root, source := configEditorHTTPFixtureWithSourceTransform(t,
		"pages:\n  - name: Home\n    columns:\n      - size: full\n", false, func(source string) string {
			settings := "      restricted-templates: false\n      file-profile-root: " + strconv.Quote(files) + "\n" + `      file-profiles:
        note: {kind: markdown, path: daily-notes.md}
        schedule: {kind: ics, path: calendar.ics}
        dynamic: {kind: ics, path: "${GLANCE_EDITOR_TEST_FILE}"}
      provider-profiles:
        write-note:
          type: markdown
          settings: {file-profile: note}
        appointment-calendar:
          type: calendar
          settings:
            sources:
              - file-profile: schedule
        upcoming-appointments:
          type: ics-events
          settings:
            sources:
              - file-profile: schedule
        raw-note-file:
          type: markdown
          settings: {file: daily-notes.md}
        expanded-inline-note:
          type: markdown
          settings: {source: "${GLANCE_EDITOR_TEST_FILE_CONTENT}"}
        expanded-inline-file:
          type: markdown
          settings: {source: "${readFileFromEnv:GLANCE_EDITOR_TEST_FILE_OUTSIDE}"}
        static-inline-note:
          type: markdown
          settings:
            source: |
              # A plain authored note
              A second line of Markdown.
        wrong-file-kind:
          type: markdown
          settings: {file-profile: schedule}
        expanded-file:
          type: ics-events
          settings:
            sources:
              - file-profile: dynamic
`
			source = strings.Replace(source, "      restricted-templates: false\n", settings, 1)
			return strings.Replace(source, "  config-inspector-writers:", "  config-editor-profile-writers: {local-users: [writer]}\n  config-inspector-writers:", 1)
		})
	handler := editor.server.handler
	now := time.Now()
	writer := editorTestCookie(t, editor, "writer", now)
	ordinary := editorTestCookie(t, editor, "second", now)
	isProfileColumn := func(field configEditorField) bool {
		return field.Property == configEditProviderProfileAppend && field.Region == "widgets" && field.Column == 0
	}
	if slices.ContainsFunc(requestTestEditorCapability(t, handler, ordinary).Fields, isProfileColumn) {
		t.Fatal("ordinary writer received filesystem profile controls")
	}
	response := configEditorTestRequest(handler, http.MethodGet, configEditorPath, writer, "", "")
	if body := response.Body.String(); strings.Contains(body, privatePath) || strings.Contains(body, files) || strings.Contains(body, privateValue) {
		t.Fatal("filesystem profile paths were exposed to an administrator")
	}
	options := []string{"appointment-calendar", "static-inline-note", "upcoming-appointments", "write-note"}
	for i, choice := range []string{"appointment-calendar", "upcoming-appointments", "write-note"} {
		capability := requestTestEditorCapability(t, handler, writer)
		index := slices.IndexFunc(capability.Fields, isProfileColumn)
		if index < 0 {
			t.Fatal("approved rooted file profile control was absent")
		}
		if !slices.Equal(capability.Fields[index].Options, options) {
			t.Fatalf("unexpected rooted file provider options: %+v", capability.Fields[index])
		}
		apply := func(option string) int {
			t.Helper()
			body := fmt.Sprintf(`{"requestId":%q,"baseRevision":%q,"operations":[{"handle":%q,"value":%q}]}`,
				fmt.Sprintf("file-profile-%d-%s", i, option), capability.Revision, capability.Fields[index].Handle, option)
			return configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body).Code
		}
		if i == 0 {
			for _, denied := range []string{"raw-note-file", "wrong-file-kind", "expanded-file", "expanded-inline-note", "expanded-inline-file"} {
				if code := apply(denied); code != http.StatusUnprocessableEntity {
					t.Fatalf("unapproved provider option %s returned %d", denied, code)
				}
			}
		}
		if code := apply(choice); code != http.StatusOK {
			t.Fatalf("approved provider option %s returned %d", choice, code)
		}
	}
	post, err := os.ReadFile(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(post), source) {
		t.Fatal("provider applications changed unrelated source")
	}
	inserted := strings.TrimPrefix(string(post), source)
	if strings.Contains(inserted, privatePath) || strings.Contains(inserted, "calendar.ics") ||
		strings.Count(inserted, "file-profile: schedule") != 2 || strings.Count(inserted, "file-profile: note") != 1 {
		t.Fatal("provider applications did not preserve durable file-profile references")
	}
	if err := os.Remove(filepath.Join(files, privatePath)); err != nil {
		t.Fatal(err)
	}
	capability := requestTestEditorCapability(t, handler, writer)
	if index := slices.IndexFunc(capability.Fields, isProfileColumn); index < 0 ||
		slices.Contains(capability.Fields[index].Options, "write-note") {
		t.Fatal("a missing file remained available for new application")
	}
	remove := slices.IndexFunc(capability.Fields, func(field configEditorField) bool {
		return field.Property == configEditProviderProfileRemove && slices.Equal(field.Widgets, []int{2})
	})
	if remove < 0 {
		t.Fatal("a missing file prevented removal of a matching approved widget")
	}
	body := fmt.Sprintf(`{"requestId":"remove-missing-file-profile","baseRevision":%q,"operations":[{"handle":%q,"value":true}]}`,
		capability.Revision, capability.Fields[remove].Handle)
	if reply := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body); reply.Code != http.StatusOK {
		t.Fatalf("matching approved widget could not be removed after file deletion: %d", reply.Code)
	}
	afterRemoval, err := os.ReadFile(root)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRemoval) != strings.Replace(string(post), "          - type: markdown\n            file-profile: note\n            editor-provider-policy: isolated-v1\n", "", 1) {
		t.Fatal("removing the file-backed widget changed unrelated source")
	}
}
