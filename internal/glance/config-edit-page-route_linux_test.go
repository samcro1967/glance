package glance

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

func TestConfigEditPageRouteMigration(t *testing.T) {
	const pages = "- name: First # page title stays\n  columns:\n    - size: full\n- name: Second\n  columns:\n    - size: full\n"
	const rootInput = "pages:\n  $include: routes.yml\ndashboards:\n  Default: [first, second] # flow stays\n  Shared:\n    - first # membership stays\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", rootInput)
	writeEditSourceFixture(t, dir, "routes.yml", pages)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}

	selector := configEditSelector{scope: configEditDefinition, structure: configEditChangePageRoute}
	value := []any{"item", "slug", "first-route"}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}}); err == nil {
		t.Fatal("changed a shared route without shared confirmation")
	}
	selector.allowShared = true
	for _, rejected := range []string{"", "first", "second", "shared", "login", "assets", "first/extra", "First", "bad--slug"} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, rejected}}); err == nil {
			t.Errorf("accepted invalid or occupied route %q", rejected)
		}
	}

	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"glance.yml": strings.ReplaceAll(rootInput, "first", "\"first-route\""),
		"routes.yml": strings.Replace(pages, "columns:", "slug: \"first-route\"\n  columns:", 1),
	}
	if len(candidate.changes) != len(want) {
		t.Fatalf("changed %d files, expected %d", len(candidate.changes), len(want))
	}
	for _, change := range candidate.changes {
		name := filepath.Base(change.source.path)
		if string(change.post) != want[name] {
			t.Errorf("unexpected edit to %s:\n%s", name, change.post)
		}
	}
	cfg := candidate.compiled.config
	if cfg.Pages[0].Slug != "first-route" || cfg.Pages[0].Title != "First" {
		t.Fatalf("new identity %q has title %q", cfg.Pages[0].Slug, cfg.Pages[0].Title)
	}
	defaultMembers, _ := cfg.Dashboards.Get("Default")
	sharedMembers, _ := cfg.Dashboards.Get("Shared")
	if !slices.Equal(defaultMembers, []string{"first-route", "second"}) || !slices.Equal(sharedMembers, []string{"first-route"}) {
		t.Fatalf("dashboard membership changed: %v, %v", defaultMembers, sharedMembers)
	}
}

func TestConfigEditPageRouteRejectsAmbiguousAndGrantedSources(t *testing.T) {
	const pages = "pages:\n  - name: First\n    slug: first\n    columns:\n      - size: full\n"
	const dashboards = "dashboards:\n  Default: [first]\n"
	t.Setenv("GLANCE_TEST_PAGE_ROUTE", "first")
	for _, tc := range []struct {
		name   string
		source string
	}{
		{"interpolated membership", pages + "dashboards:\n  Default: [\"${GLANCE_TEST_PAGE_ROUTE}\"]\n"},
		{"shadowed dashboard", pages + dashboards + "  First: [first]\n"},
		{"duplicate page slug", pages + "  - name: Duplicate\n    slug: first\n    columns:\n      - size: full\n" + dashboards},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			root := writeEditSourceFixture(t, dir, "glance.yml", tc.source)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{scope: configEditDefinition, structure: configEditChangePageRoute, allowShared: true}
			if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "new-first"}}); err == nil {
				t.Fatal("migrated an ambiguous route")
			}
		})
	}
	cfg := &config{}
	cfg.Pages = []page{{Slug: "first"}}
	cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{"Default": {Pages: []string{"first"}}}
	if _, err := planConfigEditPageRoute(nil, cfg, nil, configEditSelector{}, "new-first"); err == nil {
		t.Fatal("accepted a route referenced by an authenticated page grant")
	}
	cfg.Auth.Access.Dashboards = nil
	cfg.Auth.Guest.Dashboards = map[string][]string{"Default": {"first"}}
	if _, err := planConfigEditPageRoute(nil, cfg, nil, configEditSelector{}, "new-first"); err == nil {
		t.Fatal("accepted a route referenced by a guest page grant")
	}
}

func TestConfigEditPageRouteMigratesAccessWithDedicatedGrant(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	secret := base64.StdEncoding.EncodeToString(make([]byte, AUTH_SECRET_KEY_LENGTH))
	rootInput := fmt.Sprintf(`server:
  config-inspector:
    enabled: true
    editor:
      enabled: true
      origin: https://editor.example
      recovery-directory: %s/recovery
      coordination: cooperative
      access-rule-migration: true
auth:
  $include: access.yml
pages:
  $include: routes.yml
dashboards:
  Default: [first, second] # keep membership order
  Shared: [first]
  Full: [first, second]
`, dir)
	access := fmt.Sprintf(`secret-key: %s
users:
  writer: {password: synthetic-password}
  second: {password: synthetic-password}
  reader: {password: synthetic-password}
config-inspector-writers: {local-users: [writer, second]}
config-editor-route-writers: {local-users: [writer]}
oidc:
  issuer: https://issuer.example.test
  client-id: fixture-client
  client-secret: fixture-secret
  redirect-url: https://editor.example/auth/oidc/callback
  allowed-users: [owner@example.test, group@example.test, outside@example.test]
groups:
  staff: {users: [second, group@example.test]}
access:
  dashboards:
    Default:
      users: [writer, owner@example.test, "*"] # keep identity
      groups: [staff]
      pages: [first, second] # keep user rule
    Shared:
      users: [writer]
      groups: [staff]
      pages:
        - first # keep block rule
    Full:
      users: [writer, owner@example.test]
      pages: []
guest:
  enabled: true
  dashboards:
    Default: [first] # keep guest rule
    Full: []
`, secret)
	const pages = "- name: First # keep title\n  columns:\n    - size: full\n- name: Second\n  columns:\n    - size: full\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", rootInput)
	writeEditSourceFixture(t, dir, "access.yml", access)
	writeEditSourceFixture(t, dir, "routes.yml", pages)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := inputs.compile("", nil)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{scope: configEditDefinition, structure: configEditChangePageRoute, allowShared: true}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "new-first"}}); err == nil {
		t.Fatal("ordinary writer migrated protected access rules")
	}
	selector.privilege, selector.allowShared = configEditorAccessRoutePrivilege, false
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "new-first"}}); err == nil {
		t.Fatal("privileged writer migrated protected access rules without confirmation")
	}
	selector.allowShared = true
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "new-first"}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"glance.yml": strings.ReplaceAll(rootInput, "first", "\"new-first\""),
		"access.yml": strings.ReplaceAll(access, "first", "\"new-first\""),
		"routes.yml": strings.Replace(pages, "columns:", "slug: \"new-first\"\n  columns:", 1),
	}
	if len(candidate.changes) != len(want) {
		t.Fatalf("changed %d files, expected %d", len(candidate.changes), len(want))
	}
	for _, change := range candidate.changes {
		name := filepath.Base(change.source.path)
		if string(change.post) != want[name] {
			t.Errorf("unexpected edits in %s", name)
		}
	}
	before := configEditRouteAccessMatrix(t, baseline.config)
	after := configEditRouteAccessMatrix(t, candidate.compiled.config)
	if !slices.Contains(before, true) || !slices.Contains(before, false) || !slices.Equal(before, after) {
		t.Fatalf("route migration changed effective access from %v to %v", before, after)
	}

	t.Setenv("GLANCE_TEST_ACCESS_ROUTE", "first")
	indirect := strings.Replace(access, "Default: [first] # keep guest rule",
		"Default: [\"${GLANCE_TEST_ACCESS_ROUTE}\"] # keep guest rule", 1)
	writeEditSourceFixture(t, dir, "access.yml", indirect)
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "new-first"}}); err == nil {
		t.Fatal("migrated an indirect protected page reference")
	}
	writeEditSourceFixture(t, dir, "access.yml", access)

	writeEditSourceFixture(t, dir, "glance.yml", strings.Replace(rootInput, "access-rule-migration: true", "access-rule-migration: false", 1))
	document, err = readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "new-first"}}); err == nil {
		t.Fatal("accepted dedicated capability after operator disabled its scope")
	}
}

func configEditRouteAccessMatrix(t *testing.T, cfg *config) []bool {
	t.Helper()
	provider := (&oidc.ProviderConfig{IssuerURL: cfg.Auth.OIDC.Issuer}).NewProvider(context.Background())
	app, err := newApplicationWithOIDCRuntime(cfg, &oidcRuntime{issuer: cfg.Auth.OIDC.Issuer, provider: provider})
	if err != nil {
		t.Fatal(err)
	}
	var sessions []authenticatedSession
	now := time.Now()
	for _, identity := range []string{"writer", "second", "reader", "owner@example.test", "group@example.test", "outside@example.test", guestSessionIdentity} {
		method, principal, display := authMethodLocal, identity, identity
		switch {
		case identity == guestSessionIdentity:
			method, principal, display = authMethodGuest, guestSessionPrincipal, guestSessionDisplayName
		case strings.Contains(identity, "@"):
			method = authMethodOIDC
			principal, err = encodeOIDCPrincipal(cfg.Auth.OIDC.Issuer, identity)
			if err != nil {
				t.Fatal(err)
			}
		}
		token, err := generateSessionTokenV4(method, principal, display, identity, app.authSecretKey, now)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodGet, "https://editor.example/", nil)
		request.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: token})
		session, ok := app.resolveAuthenticatedSession(request, now)
		if !ok || session.Method != method || session.AuthorizationIdentity != identity {
			t.Fatal("fixture failed to reconstruct a canonical authorization identity")
		}
		sessions = append(sessions, session)
	}
	var access []bool
	for _, dashboard := range app.dashboards {
		for _, session := range sessions {
			for index := range app.Config.Pages {
				identity := session.AuthorizationIdentity
				allowed := app.authorization.canAccessDashboardPage(identity, dashboard, &app.Config.Pages[index])
				switch dashboard.Name {
				case "Default":
					expected := slices.Contains([]string{"writer", "second", "owner@example.test", "group@example.test"}, identity) ||
						identity == guestSessionIdentity && index == 0
					if allowed != expected {
						t.Fatalf("unexpected Default access for method %v page %d", session.Method, index)
					}
				case "Full":
					if allowed != (identity == "writer" || identity == "owner@example.test" || identity == guestSessionIdentity) {
						t.Fatalf("unexpected whole-dashboard access for method %v page %d", session.Method, index)
					}
				}
				access = append(access, allowed)
			}
		}
	}
	return access
}

func TestConfigEditRouteCompilerRejectsDuplicateReferences(t *testing.T) {
	const source = `
auth:
  secret-key: %s
  users:
    writer: {password: synthetic-password}
  access:
    dashboards:
      Default:
        users: [writer]
        pages: [home] # named access
  guest:
    enabled: true
    dashboards:
      Default: [home] # guest access
pages:
  - name: Home
    columns:
      - size: full
dashboards:
  Default: [home] # membership
`
	for _, fixture := range []struct{ anchor, message string }{
		{"[home] # membership", "contains duplicate page slug"},
		{"[home] # named access", "contains duplicate page"},
		{"[home] # guest access", "contains duplicate page"},
	} {
		t.Run(fixture.anchor, func(t *testing.T) {
			secret := base64.StdEncoding.EncodeToString(make([]byte, AUTH_SECRET_KEY_LENGTH))
			duplicate := strings.Replace(fmt.Sprintf(source, secret), fixture.anchor, "[home, home]", 1)
			if _, err := newConfigFromYAML([]byte(duplicate)); err == nil || !strings.Contains(err.Error(), fixture.message) {
				t.Fatalf("duplicate route reference escaped canonical validation: %v", err)
			}
		})
	}
	if matchesOIDCEmail("owner@example.test", []string{"*@example.test"}) {
		t.Fatal("OIDC authorization unexpectedly treated an exact account rule as a wildcard")
	}
}

func TestConfigEditorHTTPAccessRouteGrantRechecked(t *testing.T) {
	const pageSource = `pages:
  - name: First
    slug: first
    columns:
      - size: full
dashboards:
  Default: [first]
`
	editor, root, source := configEditorHTTPFixtureWithSourceTransform(t, pageSource, false, func(source string) string {
		source = strings.Replace(source, "      restricted-templates: false\n",
			"      restricted-templates: false\n      access-rule-migration: true\n", 1)
		return strings.Replace(source, "pages:\n", `  config-editor-route-writers: {local-users: [writer]}
  access:
    dashboards:
      Default:
        users: [local:writer, local:second]
        pages: [first]
  guest:
    enabled: true
    dashboards:
      Default: [first]
pages:
`, 1)
	})
	now := time.Now()
	writer, ordinary := editorTestCookie(t, editor, "writer", now), editorTestCookie(t, editor, "second", now)
	handler := editor.server.handler
	findMigration := func(capability configEditorCapability) configEditorField {
		index := slices.IndexFunc(capability.Fields, func(field configEditorField) bool {
			return field.Page == 0 && field.Property == configEditChangePageRoute
		})
		if index < 0 {
			return configEditorField{}
		}
		return capability.Fields[index]
	}
	if field := findMigration(requestTestEditorCapability(t, handler, ordinary)); field.Handle != "" {
		t.Fatal("ordinary writer received a protected route capability")
	}

	capability := requestTestEditorCapability(t, handler, writer)
	field := findMigration(capability)
	if !field.AccessRuleMigration || field.Handle == "" {
		t.Fatal("dedicated writer did not receive a protected route capability")
	}
	path := configEditorPath + "/transactions"
	submit := func(confirm bool) (int, configEditorStatus) {
		body := fmt.Sprintf(`{"requestId":"access-route-test-01","baseRevision":%q,"confirmShared":%t,"operations":[{"handle":%q,"value":["item","slug","first-route"]}]}`,
			capability.Revision, confirm, field.Handle)
		response := configEditorTestRequest(handler, http.MethodPost, path, writer, capability.CSRF, body)
		var status configEditorStatus
		if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		return response.Code, status
	}
	if code, _ := submit(false); code != http.StatusUnprocessableEntity {
		t.Fatalf("unconfirmed route migration returned %d", code)
	}
	active := editor.generation.runtime.app
	grants := active.Config.Auth.ConfigEditorRouteWriters
	active.Config.Auth.ConfigEditorRouteWriters = configInspectorGrants{}
	if code, _ := submit(true); code != http.StatusForbidden {
		t.Fatalf("revoked dedicated route handle returned %d", code)
	}
	if got, err := os.ReadFile(root); err != nil || string(got) != source {
		t.Fatal("rejected privileged transaction changed bytes")
	}
	active.Config.Auth.ConfigEditorRouteWriters = grants
	if code, status := submit(true); code != http.StatusOK || status.Outcome != "activated" {
		t.Fatalf("authorized route migration did not activate: %d, %+v", code, status)
	}
	if got, err := os.ReadFile(root); err != nil || string(got) != strings.ReplaceAll(source, "first", "\"first-route\"") {
		t.Fatal("authorized route migration wrote an unexpected source")
	}
}

func TestConfigEditPageRouteReplacesExplicitEmptySlug(t *testing.T) {
	const input = "pages:\n  - name: First\n    slug: '' # keep\n    columns:\n      - size: full\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", input)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{scope: configEditDefinition, structure: configEditChangePageRoute}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "first-route"}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(input, "slug: ''", "slug: \"first-route\"", 1)
	if string(candidate.post) != want {
		t.Fatalf("unexpected source edit:\n%s", candidate.post)
	}
}

func TestConfigEditPageRouteInsertsAfterReorderedName(t *testing.T) {
	const input = "pages:\n  - columns:\n      - size: full\n    name: First # title stays\n"
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml", input)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{scope: configEditDefinition, structure: configEditChangePageRoute}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "first-route"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(candidate.post) != input+"    slug: \"first-route\"\n" {
		t.Fatalf("route insertion changed unrelated source:\n%s", candidate.post)
	}
}
