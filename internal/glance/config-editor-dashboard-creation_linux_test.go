package glance

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const dashboardCreationPages = "pages:\n  - name: 'Home' # keep the comment\n    columns:\n      - size: full\n        widgets:\n          - type: clock\n  - name: 'Other Page'\n    slug: 'other' # keep the explicit route\n    columns: [{size: full}]\n"
const dashboardCreationMembership = "dashboards:\n  Default: ['home'] # original membership\n  Other Dashboard:\n    - 'other'\n"

func dashboardCreationExisting(name, page string) []any {
	return []any{"item", "name", name, "initial-page", "existing", "page", page}
}

func dashboardCreationNew(name, page, layout string) []any {
	return []any{"item", "name", name, "initial-page", "new", "page-name", page, "columns", layout}
}

func TestConfigEditorDashboardInitialPage(t *testing.T) {
	for _, mode := range []string{"existing", "new"} {
		t.Run(mode, func(t *testing.T) {
			editor, root, original := configEditorHTTPFixtureWithContent(t, dashboardCreationPages+dashboardCreationMembership)
			writer := editorTestCookie(t, editor, "writer", time.Now())
			reader := editorTestCookie(t, editor, "reader", time.Now())
			handler := editor.server.handler
			cap := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
			var handle string
			for _, field := range cap.Fields {
				if field.Property != configEditCreateDashboard {
					continue
				}
				handle = field.Handle
				if !slices.Equal(field.InitialPages, []string{"0", "1"}) ||
					!slices.Contains(field.InitialLayouts, "small,full,small") ||
					slices.Contains(field.InitialLayouts, "small,medium,small") ||
					len(field.OptionSources["existing"]) != 1 || len(field.OptionSources["new"]) != 1 {
					t.Fatalf("unexpected capability: %+v", field)
				}
			}
			if handle == "" {
				t.Fatal("missing creation capability")
			}
			var requests int
			submit := func(cookie, csrf string, value any, code int, want string) {
				t.Helper()
				requests++
				payload, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				body := fmt.Sprintf(`{"requestId":"initial-dashboard-%02d","baseRevision":%q,"operations":[{"handle":%q,"value":%s}]}`,
					requests, cap.Revision, handle, payload)
				response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", cookie, csrf, body)
				if response.Code != code || code == http.StatusOK && !strings.Contains(response.Body.String(), `"outcome":"activated"`) {
					t.Fatalf("value %v returned %d: %s", value, response.Code, response.Body.String())
				}
				contents, err := os.ReadFile(root)
				if err != nil || string(contents) != want {
					t.Fatalf("unexpected source bytes: %v\n%s", err, contents)
				}
			}
			existing := dashboardCreationExisting("Shared", "1")
			independent := dashboardCreationNew("Independent", "New Notes", "small,full,small")
			if mode == "existing" {
				for _, invalid := range []any{
					"Implicit",
					[]any{"item", "name", "Implicit"},
					[]any{"item", "name", "Implicit", "initial-page", "existing"},
					dashboardCreationExisting("Invalid page", ""),
					dashboardCreationExisting("Invalid page", "100"),
					dashboardCreationExisting("Default", "1"),
					dashboardCreationExisting("Other Dashboard", "1"),
					dashboardCreationExisting(" ", "1"),
				} {
					submit(writer, cap.CSRF, invalid, http.StatusUnprocessableEntity, original)
				}
				submit(reader, cap.CSRF, existing, http.StatusForbidden, original)
				submit(writer, "incorrect", existing, http.StatusForbidden, original)
				want := strings.Replace(original, "  Other Dashboard:", "  \"Shared\":\n    - \"other\"\n  Other Dashboard:", 1)
				submit(writer, cap.CSRF, existing, http.StatusOK, want)
				cfg := &editor.server.activeApplication.Load().Config
				added, _ := cfg.Dashboards.Get("Shared")
				existing, _ := cfg.Dashboards.Get("Other Dashboard")
				if len(cfg.Pages) != 2 || !slices.Equal(added, []string{"other"}) || !slices.Equal(added, existing) {
					t.Fatal("explicit selection did not preserve the shared page definition")
				}
				return
			}
			for _, invalid := range []any{
				dashboardCreationNew("Independent", " ", "full"),
				dashboardCreationNew("Independent", "Home", "full"),
				dashboardCreationNew("Independent", "Independent", "full"),
				dashboardCreationNew("Independent", "New Notes", ""),
				dashboardCreationNew("Independent", "New Notes", "small,medium,small"),
				dashboardCreationNew("Independent", "New Notes", "full,full,full,full"),
			} {
				submit(writer, cap.CSRF, invalid, http.StatusUnprocessableEntity, original)
			}
			submit(reader, cap.CSRF, independent, http.StatusForbidden, original)
			want := strings.Replace(original, "  - name: 'Other Page'", "  - name: \"New Notes\"\n    columns:\n      - size: small\n      - size: full\n      - size: small\n  - name: 'Other Page'", 1)
			want = strings.Replace(want, "  Other Dashboard:", "  \"Independent\":\n    - \"new-notes\"\n  Other Dashboard:", 1)
			submit(writer, cap.CSRF, independent, http.StatusOK, want)
			cfg := &editor.server.activeApplication.Load().Config
			added, _ := cfg.Dashboards.Get("Independent")
			if !slices.Equal(added, []string{"new-notes"}) || !slices.Equal(configEditColumnSizes(&cfg.Pages[1], -1), []string{"small", "full", "small"}) {
				t.Fatal("independent page did not activate with its chosen layout")
			}
		})
	}
}

func TestConfigEditDashboardInitialPageBatchRollback(t *testing.T) {
	root, dir, journal := configEditDiskFixture(t)
	rootImage := "$include: pages.yml\n" + dashboardCreationMembership
	pages := writeEditSourceFixture(t, dir, "pages.yml", dashboardCreationPages)
	writeEditSourceFixture(t, dir, "glance.yml", rootImage)
	d, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	action := configEditSelector{dashboard: "Default", structure: configEditCreateDashboard}
	candidate, err := buildConfigEditCandidate(d, []configEditOperation{{action,
		dashboardCreationNew("Independent", "New Notes", "small,full,small")}})
	if err != nil || len(candidate.changes) != 2 {
		t.Fatalf("expected an atomic two-file plan: %v", err)
	}
	recovery := openTestConfigEditRecovery(t, journal, dir)
	calls := 0
	_, err = persistConfigEdit(recovery, "dashboard-initial-page", candidate, func() error {
		calls++
		if calls == 2 {
			return errConfigEditConflict
		}
		return nil
	})
	if calls != 2 || !errors.Is(err, errConfigEditConflict) {
		t.Fatalf("failed to exercise rollback after the first write: %d, %v", calls, err)
	}
	for name, want := range map[string]string{root: rootImage, pages: dashboardCreationPages} {
		got, err := os.ReadFile(name)
		if err != nil || string(got) != want {
			t.Fatalf("rollback changed %s: %v", filepath.Base(name), err)
		}
	}
	if pending, err := recovery.read(configEditPending); err != nil || pending != nil {
		t.Fatalf("pending rollback evidence: %v", err)
	}
}

func TestConfigEditorDashboardInitialPageSourceEligibility(t *testing.T) {
	for _, tc := range []struct {
		name               string
		membershipReadOnly bool
		pagesReadOnly      bool
		existing           bool
		independent        bool
	}{
		{"both writable", false, false, true, true},
		{"pages read-only", false, true, true, false},
		{"membership read-only", true, false, false, false},
		{"both read-only", true, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editor, root, original := configEditorHTTPFixtureWithContent(
				t, "$include: pages.yml\n"+dashboardCreationMembership,
				map[string]string{"pages.yml": dashboardCreationPages},
			)
			pages := filepath.Join(filepath.Dir(root), "pages.yml")
			active := editor.generation.runtime.app
			state := active.configInspector.Load()
			scope := configEditorScope{kind: "page", page: 0, dashboard: 0}

			verify := func(wantExisting, wantIndependent bool) configEditorScan {
				t.Helper()
				_, fields, scan, code := editor.describeFieldsForScope(active, state, scope)
				if code != http.StatusOK || scan.FieldLimit || scan.SelectorLimit {
					t.Fatalf("unexpected enumeration: %d %+v", code, scan)
				}

				found := 0
				for _, described := range fields {
					field := described.field
					if field.Property != configEditCreateDashboard {
						continue
					}
					found++
					existing := len(field.OptionSources["existing"]) != 0
					independent := len(field.OptionSources["new"]) != 0
					if existing != wantExisting || independent != wantIndependent {
						t.Fatalf("unexpected creation options: %+v", field)
					}
					if existing != (len(field.InitialPages) != 0) ||
						independent != (len(field.InitialLayouts) != 0) {
						t.Fatal("ineligible creation metadata was advertised")
					}
					if existing && len(field.OptionSources["existing"]) != 1 {
						t.Fatal("sharing a page should require one writable source")
					}
					if independent && len(field.OptionSources["new"]) != 2 {
						t.Fatal("independent creation should require both writable sources")
					}
				}
				if wantExisting || wantIndependent {
					if found == 0 {
						t.Fatal("missing eligible dashboard creation capability")
					}
				} else if found != 0 {
					t.Fatal("dashboard creation advertised without writable sources")
				}
				return scan
			}

			before := verify(true, true)

			if tc.membershipReadOnly {
				if err := os.Chmod(root, 0o444); err != nil {
					t.Fatal(err)
				}
			}
			if tc.pagesReadOnly {
				if err := os.Chmod(pages, 0o444); err != nil {
					t.Fatal(err)
				}
			}

			after := verify(tc.existing, tc.independent)
			if before.sourceProven != after.sourceProven ||
				before.SelectorsChecked != after.SelectorsChecked {
				t.Fatalf("filesystem eligibility changed source proof: %+v -> %+v", before, after)
			}

			for name, want := range map[string]string{
				root:  original,
				pages: dashboardCreationPages,
			} {
				got, err := os.ReadFile(name)
				if err != nil || string(got) != want {
					t.Fatalf("capability enumeration changed %s: %v", name, err)
				}
			}
		})
	}
}

func TestConfigEditDashboardInitialPageKeepsImplicitSourceRestrictions(t *testing.T) {
	dir := t.TempDir()
	pages := "pages: [{name: Home, columns: [{size: full}]}]\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", pages)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	action := configEditSelector{dashboard: "Default", structure: configEditCreateDashboard}
	operation := configEditOperation{action, dashboardCreationExisting("Shared", "0")}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{operation}); !errors.Is(err, errConfigEditSource) {
		t.Fatalf("implicit Default materialized from an unsupported page sequence: %v", err)
	}

	explicit := pages + "dashboards:\n  Default: [home]\n"
	writeEditSourceFixture(t, dir, "glance.yml", explicit)
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{operation})
	if err != nil {
		t.Fatal(err)
	}
	if want := explicit + "  \"Shared\":\n    - \"home\"\n"; string(candidate.post) != want {
		t.Fatalf("sharing changed existing page bytes:\n%s", candidate.post)
	}
}
