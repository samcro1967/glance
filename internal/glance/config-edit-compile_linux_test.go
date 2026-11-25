package glance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFrozenConfigEditCompilerUsesCapturedFilesAndVariables(t *testing.T) {
	directory := t.TempDir()
	requireEditRoot(t, directory)
	const root = "branding:\n  app-name: ${EDITOR_NAME}\npages:\n  $include: part/page.yml\n"
	const page = "- name: ${readFileFromEnv:EDITOR_TITLE_PATH}\n  center-vertically: false # preserve\n  columns: [{size: full}]\n"
	rootPath := writeEditSourceFixture(t, directory, "glance.yml", root)
	pagePath := writeEditSourceFixture(t, directory, "part/page.yml", page)
	valuePath := writeEditSourceFixture(t, directory, "value.txt", "Captured title\n")
	t.Setenv("EDITOR_NAME", "Captured name")
	t.Setenv("EDITOR_TITLE_PATH", valuePath)
	document, err := readConfigEditDocument(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := freezeConfigEditInputs(document)
	if err != nil || !frozen.variablesCurrent() {
		t.Fatalf("capture unavailable: %v", err)
	}
	t.Setenv("EDITOR_NAME", "Changed name")
	if err := os.WriteFile(valuePath, []byte("Changed title\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if frozen.variablesCurrent() {
		t.Fatal("changed variable dependencies still match the frozen inputs")
	}
	if err := os.Remove(rootPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pagePath); err != nil {
		t.Fatal(err)
	}

	before, err := frozen.compile("", nil)
	if err != nil {
		t.Fatal(err)
	}
	contents := bytes.Replace([]byte(page), []byte("false"), []byte("true"), 1)
	after, err := frozen.compile(pagePath, contents)
	if err != nil {
		t.Fatal(err)
	}
	if before.config == after.config || before.config.Pages[0].CenterVertically || !after.config.Pages[0].CenterVertically ||
		after.config.Pages[0].Title != "Captured title" || after.config.Branding.AppName != "Captured name" {
		t.Fatal("compilation diverged from frozen inputs")
	}
	if !bytes.Equal(bytes.Replace(before.expanded.Contents, []byte("false"), []byte("true"), 1), after.expanded.Contents) ||
		!bytes.Contains(after.source.Contents, []byte("${EDITOR_NAME}")) {
		t.Fatal("compiled source and expanded bytes are inconsistent")
	}
	if _, err := os.Stat(pagePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("compiler changed the source on disk: %v", err)
	}

	otherPath := filepath.Join(directory, "outside.yml")
	newInclude := bytes.Replace([]byte(root), []byte("part/page.yml"), []byte(otherPath), 1)
	if _, err := frozen.compile(rootPath, newInclude); !errors.Is(err, errConfigEditInputs) {
		t.Fatalf("uncaptured include was not rejected: %v", err)
	}
	newVariable := bytes.Replace([]byte(root), []byte("EDITOR_NAME"), []byte("EDITOR_TITLE_PATH_UNCAPTURED"), 1)
	if _, err := frozen.compile(rootPath, newVariable); !errors.Is(err, errConfigEditInputs) {
		t.Fatalf("uncaptured variable was not rejected: %v", err)
	}
}

func TestFrozenConfigEditCompilerRejectsRecoverableDiagnostics(t *testing.T) {
	directory := t.TempDir()
	requireEditRoot(t, directory)
	for _, fixture := range []struct{ name, configuration string }{
		{"invalid widget", "        widgets: [{type: weather}]\n"},
		{"unknown property", "        widgets: [{type: clock, misspelled: true}]\n"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			root := writeEditSourceFixture(t, directory, "glance.yml",
				"pages:\n  - name: Home\n    center-vertically: false\n    columns:\n      - size: full\n"+fixture.configuration)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := compileRuntimeConfig(root, document.parsed); err != nil {
				t.Fatalf("ordinary configuration should accept fixture: %v", err)
			}
			frozen, err := freezeConfigEditInputs(document)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frozen.compile("", nil); !errors.Is(err, errConfigEditValidation) {
				t.Fatalf("strict compiler accepted a recoverable diagnostic: %v", err)
			}
		})
	}
}
