package glance

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestConfigEditBooleanCandidateSameRootAndNoChange(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	source := "\ufeffpages:\r\n  - name: Café\r\n    center-vertically: False # unchanged comment\r\n    columns:\r\n      - size: full\r\n        widgets: [{type: clock, title: '😀 Clock', hide-header: false}]\r\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", source)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	page := configEditSelector{page: 0}
	clock := configEditSelector{page: 0, region: "widgets", widgets: []int{0}}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{clock, true}, {page, true}})
	if err != nil {
		t.Fatal(err)
	}
	expected := strings.ReplaceAll(strings.ReplaceAll(source, "False", "true"), "false", "true")
	if candidate.target.path != root || string(candidate.post) != expected ||
		!candidate.compiled.config.Pages[0].CenterVertically {
		t.Fatal("root edit did not preserve unrelated bytes or match the effective property")
	}
	if candidate, err := buildConfigEditCandidate(document, []configEditOperation{{page, false}}); err != nil || candidate.post != nil {
		t.Fatalf("equivalent setting should leave source spelling intact: %v", err)
	}
	if _, err := buildConfigEditCandidate(document, []configEditOperation{{page, false}, {page, true}}); !errors.Is(err, errConfigEditOperations) {
		t.Fatalf("duplicate operation accepted: %v", err)
	}
}

func TestConfigEditPageWidthCandidate(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	width := configEditSelector{property: "width"}
	center := configEditSelector{}
	root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  $include: pages.yml\n")
	source := "- name: Café\r\n  width: default # keep this comment\r\n  center-vertically: false\r\n  columns: [{size: full}]\r\n"
	page := writeEditSourceFixture(t, dir, "pages.yml", source)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"slim", "wide"} {
		candidate, err := buildConfigEditCandidate(document, []configEditOperation{{center, true}, {width, value}})
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Replace(strings.Replace(source, "width: default", "width: "+value, 1), "false", "true", 1)
		if candidate.target.path != page || string(candidate.post) != want || candidate.compiled.config.Pages[0].Width != value {
			t.Fatal("enum and boolean must change only their tokens in the included file")
		}
	}
	if candidate, err := buildConfigEditCandidate(document, []configEditOperation{{width, "default"}}); err != nil || candidate.post != nil {
		t.Fatalf("explicit default should be a no-op: %v", err)
	}
	for _, operation := range []configEditOperation{{width, true}, {width, "full"}, {width, "wide\nnew-key: true"}, {center, "wide"}} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{operation}); !errors.Is(err, errConfigEditOperations) {
			t.Fatalf("invalid type or enum accepted: %v", err)
		}
	}
}

func TestConfigEditPageWidthRejectsInvalidLayoutAndIndirectTokens(t *testing.T) {
	for _, tc := range []struct {
		name, fields, columns string
		want                  error
	}{
		{"three columns", "    width: wide\n", "[{size: small}, {size: full}, {size: small}]", errConfigEditValidation},
		{"missing", "", "[{size: full}]", nil},
		{"quoted", "    width: 'default'\n", "[{size: full}]", nil},
		{"variable", "    width: ${EDITOR_PAGE_WIDTH}\n", "[{size: full}]", errConfigEditSource},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			t.Setenv("EDITOR_PAGE_WIDTH", "wide")
			root := writeEditSourceFixture(t, dir, "glance.yml", "pages:\n  - name: Home\n"+tc.fields+"    columns: "+tc.columns+"\n")
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			width := configEditSelector{property: "width"}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{width, "slim"}})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if tc.name == "quoted" && !bytes.Contains(candidate.post, []byte("width: 'slim'")) {
				t.Fatal("edit did not preserve YAML quoting")
			}
			if tc.name == "missing" && !bytes.Contains(candidate.post, []byte("name: Home\n    width: slim\n    columns: ")) {
				t.Fatal("edit did not insert the omitted property in the page mapping")
			}
			if tc.name == "three columns" {
				candidate, err := buildConfigEditCandidate(document, []configEditOperation{{width, "default"}})
				if err != nil || candidate.compiled.config.Pages[0].Width != "" || !bytes.Contains(candidate.post, []byte("width: default")) {
					t.Fatalf("canonical default width was not activated: %v", err)
				}
			}
		})
	}
}

func TestConfigEditBooleanCandidateNestedIncludeAndOwnership(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	root := writeEditSourceFixture(t, dir, "glance.yml",
		"pages:\n  - name: Home\n    center-vertically: false\n    columns:\n      - size: full\n        widgets:\n          $include: nested/stack.yml\n")
	writeEditSourceFixture(t, dir, "nested/stack.yml", "- type: stack\n  widgets:\n    $include: clock.yml\n")
	source := "- {type: clock, hide-header: false} # keep\n"
	path := writeEditSourceFixture(t, dir, "nested/clock.yml", source)
	clock := configEditSelector{page: 0, region: "widgets", widgets: []int{0, 0}}
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{clock, true}})
	if err != nil {
		t.Fatal(err)
	}
	if candidate.target.path != path || !bytes.Equal(candidate.post, []byte(strings.Replace(source, "false", "true", 1))) {
		t.Fatal("nested edit did not preserve its owning source")
	}
	page := configEditSelector{page: 0}
	batch, err := buildConfigEditCandidate(document, []configEditOperation{{clock, true}, {page, true}})
	if err != nil || len(batch.changes) != 2 {
		t.Fatalf("cross-file candidate failed: %v", err)
	}
	for _, change := range batch.changes {
		if !bytes.Equal(change.post, []byte(strings.Replace(string(change.source.contents), "false", "true", 1))) {
			t.Fatal("cross-file candidate changed unrelated bytes")
		}
	}
}

func TestConfigEditBooleanCandidateRejectsIndirectAndForcedSettings(t *testing.T) {
	for _, fixture := range []struct {
		name, source string
		selector     configEditSelector
	}{
		{"variable", "pages:\n  - name: Home\n    center-vertically: ${EDIT_BOOLEAN}\n    columns: [{size: full}]\n", configEditSelector{}},
		{"anchor", "pages: [{name: Home, center-vertically: &flag false, columns: [{size: full}]}]\n", configEditSelector{}},
		{"implicit", "pages: [{name: Home, columns: [{size: full}]}]\n", configEditSelector{}},
		{"shared page", "dashboards: {Default: [home], Office: [home]}\npages: [{name: Home, center-vertically: false, columns: [{size: full}]}]\n", configEditSelector{}},
		{"forced clock header", "pages: [{name: Home, columns: [{size: full, widgets: [{type: group, widgets: [{type: clock, hide-header: true}]}]}]}]\n", configEditSelector{region: "widgets", widgets: []int{0, 0}}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			requireEditRoot(t, dir)
			t.Setenv("EDIT_BOOLEAN", "false")
			document, err := readConfigEditDocument(writeEditSourceFixture(t, dir, "glance.yml", fixture.source))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := buildConfigEditCandidate(document, []configEditOperation{{fixture.selector, false}}); err == nil {
				t.Fatal("indirect, shared, or forced setting was accepted")
			}
		})
	}
}

func TestConfigEditBooleanCandidateBindsAcceptedInputs(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	secret := base64.StdEncoding.EncodeToString(make([]byte, AUTH_SECRET_KEY_LENGTH))
	source := "server:\n  config-inspector: {enabled: true}\nauth:\n  secret-key: " + secret + "\n" +
		"  users: {writer: {password: synthetic-password}}\n  config-inspector: {local-users: [writer]}\n" +
		"branding:\n  app-name: ${EDIT_BRAND}\n" + editPersistenceFixture
	root := writeEditSourceFixture(t, dir, "glance.yml", source)
	t.Setenv("EDIT_BRAND", "First fixture name")
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	configuration, err := newConfigFromParsedYAML(document.parsed)
	if err != nil {
		t.Fatal(err)
	}
	app, err := newApplication(configuration)
	if err != nil {
		t.Fatal(err)
	}
	app.acceptInspectorSource(document.parsed, nil)
	accepted := app.configInspector.Load()
	candidate := configEditDiskCandidate(t, root, true)
	if !candidate.matchesAccepted(app, accepted.Revision) || candidate.matchesAccepted(app, "older-revision") {
		t.Fatal("candidate did not bind to the accepted revision")
	}

	t.Setenv("EDIT_BRAND", "Changed fixture name")
	candidate = configEditDiskCandidate(t, root, true)
	if candidate.matchesAccepted(app, accepted.Revision) {
		t.Fatal("editor accepted a changed expansion on the old generation")
	}
	t.Setenv("EDIT_BRAND", "First fixture name")
	if err := os.WriteFile(root, []byte("# later comment\n"+source), 0o600); err != nil {
		t.Fatal(err)
	}
	updated, err := readInspectorIncludes(root)
	if err != nil {
		t.Fatal(err)
	}
	updated.inspectorSourceOnly = true
	app.acceptInspectorSource(updated, accepted)
	current := app.configInspector.Load().Revision
	candidate = configEditDiskCandidate(t, root, true)
	if current == accepted.Revision || !candidate.matchesAccepted(app, current) {
		t.Fatal("source-only refresh did not preserve the accepted semantic generation")
	}
}
