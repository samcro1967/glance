//go:build linux

package glance

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConfigEditWidgetTransferDestinations(t *testing.T) {
	const start = "pages:\n  - name: Home\n"
	const head = "    head-widgets:\n      - type: clock\n        title: Moving\n"
	const columns = "    columns:\n      - size: full\n        widgets:\n"
	const group = "          - type: group\n            widgets:\n              - type: clock\n                title: First child\n              - type: analog-clock\n"
	const stack = "          - type: stack\n            widgets:\n              - type: clock\n"
	const bottom = "    bottom-widgets: [] # keep region comment\n"
	const baseline = start + head + columns + group + stack + bottom
	tests := []struct {
		name        string
		region      string
		indexes     []int
		action      string
		destination string
		expected    string
		rejected    bool
	}{
		{"head to bottom", "head-widgets", []int{0}, configEditMoveColumn, "Bottom widgets",
			start + "    head-widgets:\n      []\n" + columns + group + stack + "    bottom-widgets:  # keep region comment\n      - type: clock\n        title: Moving\n", false},
		{"head to stack", "head-widgets", []int{0}, configEditMoveColumn, "Column 1 / Stack 2",
			start + "    head-widgets:\n      []\n" + columns + group + stack + "              - type: clock\n                title: Moving\n" + bottom, false},
		{"group child to head", "widgets", []int{0, 0}, configEditMoveColumn, "Head widgets",
			start + head + "      - type: clock\n        title: First child\n" + columns +
				strings.Replace(group, "              - type: clock\n                title: First child\n", "", 1) + stack + bottom, false},
		{"copy entire nested group", "widgets", []int{0}, configEditDuplicateTo, "Bottom widgets",
			start + head + columns + group + stack + "    bottom-widgets:  # keep region comment\n      - type: group\n        widgets:\n          - type: clock\n            title: First child\n          - type: analog-clock\n", false},
		{"duplicate adjacent nested group", "widgets", []int{0}, configEditDuplicate, "", start + head + columns + group + group + stack + bottom, false},
		{"recursive destination", "widgets", []int{0}, configEditMoveColumn, "Column 1 / Group 1", "", true},
		{"incompatible groups in a stack", "widgets", []int{0}, configEditDuplicateTo, "Column 1 / Stack 2", "", true},
		{"last stack child", "widgets", []int{1, 0}, configEditMoveColumn, "Head widgets", "", true},
		{"unknown destination", "head-widgets", []int{0}, configEditMoveColumn, "Head widgets / Forged 1", "", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			requireEditRoot(t, root)
			path := writeEditSourceFixture(t, root, "glance.yml", baseline)
			document, err := readConfigEditDocument(path)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: test.region, widgets: test.indexes, structure: test.action}
			var value any = test.destination
			if test.action == configEditDuplicate {
				value = true
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
			if test.rejected {
				if !errors.Is(err, errConfigEditOperations) {
					t.Fatalf("incompatible destination returned %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if candidate.target.path != path || string(candidate.post) != test.expected {
				t.Fatalf("unexpected source after transfer:\n%s", candidate.post)
			}
		})
	}
}

func TestConfigEditWidgetTransferPreservesProtectedSource(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	const start = "pages:\n  - name: Home\n"
	const provider = "      - type: custom-api\n        url: https://example.test/api\n        headers:\n          Authorization: private\n        template: example\n"
	const columns = "    columns:\n      - size: full\n"
	const baseline = start + "    head-widgets:\n" + provider + columns
	path := writeEditSourceFixture(t, dir, "glance.yml", baseline)
	document, err := readConfigEditDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	move := configEditSelector{region: "head-widgets", widgets: []int{0}, structure: configEditMoveColumn}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{move, "Bottom widgets"}})
	if err != nil || string(candidate.post) != start+"    bottom-widgets:\n"+provider+"    head-widgets:\n      []\n"+columns {
		t.Fatalf("same-source move of protected settings returned %v", err)
	}
	for _, action := range []string{configEditDuplicateTo, configEditDuplicate} {
		selector := configEditSelector{region: "head-widgets", widgets: []int{0}, structure: action}
		var value any = "Column 1"
		if action == configEditDuplicate {
			value = true
		}
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}}); !errors.Is(err, errConfigEditSource) {
			t.Errorf("%s with protected source returned %v", action, err)
		}
	}
	writeEditSourceFixture(t, dir, "column.yml", "- type: clock\n")
	writeEditSourceFixture(t, dir, "glance.yml", baseline+"        widgets:\n          $include: column.yml\n")
	document, err = readConfigEditDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{move, "Column 1"}}); !errors.Is(err, errConfigEditSource) {
		t.Errorf("cross-source move with protected settings returned %v", err)
	}
}

func TestConfigEditWidgetCrossPageTransfer(t *testing.T) {
	const pages = `pages:
  - name: First
    head-widgets:
      - type: clock
        title: Movable
    columns:
      - size: full
  - name: Second
    columns:
      - size: full # keep
`
	const twoDashboards = "dashboards:\n  Default: [first]\n  Other: [second]\n"
	const oneDashboard = "dashboards:\n  Default: [first, second]\n"
	for _, test := range []struct {
		name, config, action string
		confirm, expect      bool
	}{
		{"copy within one dashboard", pages + oneDashboard, configEditDuplicateTo, false, true},
		{"move to another dashboard", pages + twoDashboards, configEditMoveColumn, true, true},
		{"two dashboards require confirmation", pages + twoDashboards, configEditMoveColumn, false, false},
		{"guest scope differs", "auth:\n  guest:\n    enabled: true\n    dashboards: {Default: [first]}\n" + pages + oneDashboard, configEditDuplicateTo, true, false},
		{"ambiguous destination slug", strings.Replace(pages, "  - name: Second", "  - name: First", 1), configEditMoveColumn, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			path := writeEditSourceFixture(t, dir, "glance.yml", test.config)
			document, err := readConfigEditDocument(path)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "head-widgets", widgets: []int{0}, structure: test.action,
				allowShared: test.confirm, widgetTransferOptions: []string{"Page 2 / Bottom widgets"}}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "Page 2 / Bottom widgets"}})
			if !test.expect {
				if err == nil {
					t.Fatal("ambiguous or unconfirmed transfer was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			definition := "      - type: clock\n        title: Movable\n"
			want := strings.Replace(test.config, "  - name: Second\n", "  - name: Second\n    bottom-widgets:\n"+definition, 1)
			if test.action == configEditMoveColumn {
				want = strings.Replace(want, definition, "      []\n", 1)
			}
			if string(candidate.post) != want || len(candidate.compiled.config.Pages[1].BottomWidgets) != 1 {
				t.Fatal("cross-page transfer was not activated with the intended exact bytes")
			}
		})
	}
}

func TestConfigEditPageCopyRetainsEmptyTransferredRegion(t *testing.T) {
	const source = "pages:\n  - name: Home\n    head-widgets: # retain\n      []\n    columns:\n      - size: full\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	path := writeEditSourceFixture(t, dir, "glance.yml", source)
	document, err := readConfigEditDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{scope: configEditDefinition, structure: configEditCopyPage}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "Copy"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidate.compiled.config.Pages) != 2 ||
		string(candidate.post) != source+strings.Replace(strings.TrimPrefix(source, "pages:\n"), "Home", "\"Copy\"", 1) {
		t.Fatal("duplicating the completed page changed unrelated source bytes")
	}
}

func TestConfigEditorWidgetTransferRetainsProviderDefaults(t *testing.T) {
	const source = `
widget-defaults:
  types:
    custom-api:
      timeout: 10s
      headers:
        X-Demo-Default: inherited-fixture
pages:
  - name: Home
    head-widgets:
      - type: custom-api
        url: %s/api
        headers:
          Authorization: private-fixture
        template: static
    columns:
      - size: full
        widgets:
          - type: group
            widgets:
              - type: clock
`
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(provider.Close)
	editor, _, _ := configEditorHTTPFixtureWithContent(t, fmt.Sprintf(source, provider.URL))
	runtime := editor.generation.runtime.app
	original := runtime.Config.Pages[0].HeadWidgets[0].(*customAPIWidget)
	writer := editorTestCookie(t, editor, "writer", time.Now())
	reader := editorTestCookie(t, editor, "reader", time.Now())
	handler := editor.server.handler
	capability := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	index := slices.IndexFunc(capability.Fields, func(field configEditorField) bool {
		return field.Page == 0 && field.Region == "head-widgets" && slices.Equal(field.Widgets, []int{0}) && field.Property == configEditMoveColumn
	})
	if index < 0 {
		t.Fatal("missing head widget transfer capability")
	}
	field := capability.Fields[index]
	const destination = "Column 1 / Group 1"
	if !slices.Contains(field.Options, destination) {
		t.Fatal("missing compatible same-source destination")
	}
	encoded, _ := json.Marshal(capability)
	for _, private := range []string{"private-fixture", "inherited-fixture"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("transfer capability exposed a protected provider value")
		}
	}
	body := fmt.Sprintf(`{"requestId":"protected-widget-transfer","baseRevision":%q,"operations":[{"handle":%q,"value":%q}]}`,
		capability.Revision, field.Handle, destination)
	endpoint := configEditorPath + "/transactions"
	response := configEditorTestRequest(handler, http.MethodPost, endpoint, reader, capability.CSRF, body)
	if response.Code != http.StatusForbidden {
		t.Fatalf("read-only session transfer returned %d", response.Code)
	}
	response = configEditorTestRequest(handler, http.MethodPost, endpoint, writer, capability.CSRF, body)
	if response.Code != http.StatusOK {
		t.Fatalf("writer transfer returned %d", response.Code)
	}
	page := &editor.generation.runtime.app.Config.Pages[0]
	group := page.Columns[0].Widgets[0].(*groupWidget)
	moved := group.Widgets[1].(*customAPIWidget)
	if len(page.HeadWidgets) != 0 || moved.URL != original.URL || moved.Timeout != original.Timeout ||
		moved.httpRequest.Header.Get("Authorization") != "private-fixture" ||
		moved.httpRequest.Header.Get("X-Demo-Default") != "inherited-fixture" {
		t.Fatal("transfer changed protected or inherited provider configuration")
	}
}

func TestConfigEditorWidgetTransferRejectsUnissuedDestination(t *testing.T) {
	const source = "pages:\n  - name: Home\n    columns:\n      - size: small\n        widgets:\n          - type: clock\n      - size: full\n"
	editor, _, _ := configEditorHTTPFixtureWithContent(t, source)
	writer := editorTestCookie(t, editor, "writer", time.Now())
	handler := editor.server.handler
	endpoint := configEditorPath + "/transactions"
	legacy := configEditorTestRequest(handler, http.MethodGet, configEditorPath, writer, "", "")
	var cap configEditorCapability
	if legacy.Code != http.StatusOK || json.Unmarshal(legacy.Body.Bytes(), &cap) != nil {
		t.Fatalf("aggregate capabilities returned %d", legacy.Code)
	}
	index := slices.IndexFunc(cap.Fields, func(field configEditorField) bool { return field.Property == configEditMoveColumn })
	if index < 0 || !slices.Equal(cap.Fields[index].Options, []string{"Column 2"}) {
		t.Fatal("aggregate capability must advertise only columns")
	}
	body := fmt.Sprintf(`{"requestId":"unissued-widget-transfer","baseRevision":%q,"operations":[{"handle":%q,"value":"Head widgets"}]}`,
		cap.Revision, cap.Fields[index].Handle)
	response := configEditorTestRequest(handler, http.MethodPost, endpoint, writer, cap.CSRF, body)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unissued destination returned %d", response.Code)
	}
}
