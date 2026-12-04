package glance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func writeEditSourceFixture(t *testing.T, directory, name, contents string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireEditRoot(t *testing.T, directory string) {
	t.Helper()
	file := openInspectorRoot(directory)
	if file == nil {
		t.Skip("rooted no-symlink filesystem access is unavailable")
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func editSourceFixtureBoolean(t *testing.T, root, property string) bool {
	t.Helper()
	parsed, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if issues := configValidationIssues(config); len(issues) != 0 {
		t.Fatalf("strict canonical validation failed: %v", issues)
	}
	page := &config.Pages[0]
	if property == "center-vertically" {
		return page.CenterVertically
	}
	stack := page.Columns[0].Widgets[0].(widgetContainer)
	clock := stack.childWidgets()[0]
	base, ok := widgetBaseOf(clock)
	if !ok || clock.GetType() != "clock" {
		t.Fatal("expected a native clock child")
	}
	return base.HideHeader
}

func TestConfigEditSourceCanonicalRootAndNestedInclude(t *testing.T) {
	for _, property := range []string{"center-vertically", "hide-header"} {
		t.Run(property, func(t *testing.T) {
			directory := t.TempDir()
			requireEditRoot(t, directory)
			rootText := "\ufeffpages:\r\n  - name: Café\r\n    center-vertically: false # keep\r\n    columns:\r\n      - size: full\r\n"
			sourceName := "glance.yml"
			var pristineStack, stackPath string
			expectedPath := filepath.Join(directory, sourceName)
			if property == "hide-header" {
				rootText += "        widgets:\r\n          $include: nested/stack.yml\r\n"
				pristineStack = "- type: stack\r\n  widgets:\r\n    $include: deeper/clock.yml\r\n"
				stackPath = writeEditSourceFixture(t, directory, "nested/stack.yml", pristineStack)
				expectedPath = writeEditSourceFixture(t, directory, "nested/deeper/clock.yml",
					"- {type: clock, title: 'Café 😀', hide-header: false} # keep \r\n")
			}
			root := writeEditSourceFixture(t, directory, sourceName, rootText)
			if editSourceFixtureBoolean(t, root, property) {
				t.Fatal("expected initial effective value false")
			}
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			owner := inspectorValue(document.root, "pages").Content[0]
			if property == "hide-header" {
				column := inspectorValue(owner, "columns").Content[0]
				stack := inspectorValue(column, "widgets").Content[0]
				owner = inspectorValue(stack, "widgets").Content[0]
			}
			span, err := document.explicitScalar(owner, property)
			if err != nil {
				t.Fatal(err)
			}
			source := document.parsed.inspector.editFiles[span.occurrence]
			if source.path != expectedPath || string(source.contents[span.start:span.end]) != "false" {
				t.Fatalf("unexpected token location: %+v", span)
			}
			candidate := bytes.Join([][]byte{source.contents[:span.start], []byte("true"), source.contents[span.end:]}, nil)
			if want := strings.Replace(string(source.contents), property+": false", property+": true", 1); string(candidate) != want {
				t.Fatal("bytes outside the token were modified")
			}
			if err := os.WriteFile(source.path, candidate, 0o600); err != nil {
				t.Fatal(err)
			}
			if !editSourceFixtureBoolean(t, root, property) {
				t.Fatal("expected edited effective value true")
			}
			if property == "hide-header" {
				for path, expected := range map[string]string{root: rootText, stackPath: pristineStack} {
					if actual, err := os.ReadFile(path); err != nil || string(actual) != expected {
						t.Fatalf("another source was modified: %v", err)
					}
				}
			}
		})
	}
}

func TestConfigEditSourceRejectsAmbiguousTokens(t *testing.T) {
	fixtures := []struct {
		name, yaml string
	}{
		{"alias", "base: &value false\nowner: {target: *value}\n"},
		{"anchor", "owner: {target: &value false}\n"},
		{"tag", "owner: {target: !!bool false}\n"},
		{"merge", "base: &base {title: Clock}\nowner: {<<: *base, target: false}\n"},
		{"duplicate", "owner: {target: false, target: true}\n"},
		{"variable value", "owner: {target: '${VALUE}'}\n"},
		{"variable key", "owner: {'${KEY}': false, target: true}\n"},
		{"synthesized", "owner:\n  target:\n"},
		{"multiline", "owner:\n  target: 'first\n    second'\n"},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			directory := t.TempDir()
			requireEditRoot(t, directory)
			document, err := readConfigEditDocument(writeEditSourceFixture(t, directory, "glance.yml", fixture.yaml))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := document.explicitScalar(inspectorValue(document.root, "owner"), "target"); !errors.Is(err, errConfigEditSource) {
				t.Fatalf("expected a rejected token, got %v", err)
			}
		})
	}
}

func TestConfigEditSourceRejectsAliasPathsAndRepeatedIncludes(t *testing.T) {
	for _, mode := range []string{"symlink", "hardlink", "repeated"} {
		t.Run(mode, func(t *testing.T) {
			directory := t.TempDir()
			requireEditRoot(t, directory)
			leaf := writeEditSourceFixture(t, directory, "leaf.yml", "- {target: false}\n")
			alias := filepath.Join(directory, "alias.yml")
			directive := "owners:\n  $include: leaf.yml\n"
			switch mode {
			case "symlink":
				if err := os.Symlink(leaf, alias); err != nil {
					t.Fatal(err)
				}
				directive = "owners:\n  $include: alias.yml\n"
			case "hardlink":
				if err := os.Link(leaf, alias); err != nil {
					t.Fatal(err)
				}
			case "repeated":
				directive += "  $include: leaf.yml\n"
			}
			document, err := readConfigEditDocument(writeEditSourceFixture(t, directory, "glance.yml", directive))
			if err != nil {
				if mode != "repeated" && errors.Is(err, errConfigEditSource) {
					return
				}
				t.Fatal(err)
			}
			owners := inspectorValue(document.root, "owners")
			for _, owner := range owners.Content {
				if _, err := document.explicitScalar(owner, "target"); !errors.Is(err, errConfigEditSource) {
					t.Fatalf("expected an ambiguous source, got %v", err)
				}
			}
		})
	}
}

func TestConfigEditSourceRequiresBothTokensFromSameFile(t *testing.T) {
	directory := t.TempDir()
	requireEditRoot(t, directory)
	writeEditSourceFixture(t, directory, "value.yml", "    false\n")
	root := writeEditSourceFixture(t, directory, "glance.yml", "owner:\n  target:\n  $include: value.yml\n")
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	owner := inspectorValue(document.root, "owner")
	if value := inspectorValue(owner, "target"); value == nil || value.Kind != yaml.ScalarNode || value.Value != "false" {
		t.Fatal("fixture did not separate a scalar key from its value")
	}
	if _, err := document.explicitScalar(owner, "target"); !errors.Is(err, errConfigEditSource) {
		t.Fatalf("expected a cross-file scalar to be rejected, got %v", err)
	}
}

func TestConfigEditSourceRejectsMountCrossing(t *testing.T) {
	const path = "/proc/version"
	root := openInspectorRoot("/")
	if root == nil {
		t.Skip("rooted no-symlink filesystem access is unavailable")
	}
	defer func() { _ = root.Close() }()
	file, err := os.Open(path)
	if err != nil {
		t.Skip("procfs is unavailable")
	}
	defer func() { _ = file.Close() }()
	readOnly := inspectorRootedFile(root, path, file)
	if readOnly == nil {
		t.Fatal("existing inspector lookup should accept the descriptor")
	}
	defer func() { _ = readOnly.Close() }()
	if editable, _ := openConfigEditSource(root, path, readOnly); editable != nil {
		_ = editable.Close()
		t.Fatal("editor source lookup crossed a mount")
	}
}

func TestConfigEditSourceRejectsReplacedParent(t *testing.T) {
	parent := t.TempDir()
	requireEditRoot(t, parent)
	rootPath := filepath.Join(parent, "root")
	path := writeEditSourceFixture(t, rootPath, "glance.yml", "key: true\n")
	root := openInspectorRoot(rootPath)
	if root == nil {
		t.Fatal("could not open fixture root")
	}
	defer func() { _ = root.Close() }()
	if err := os.Rename(rootPath, filepath.Join(parent, "old")); err != nil {
		t.Fatal(err)
	}
	writeEditSourceFixture(t, rootPath, "glance.yml", "key: true\n")
	newFile, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = newFile.Close() }()
	if editable, _ := openConfigEditSource(root, path, newFile); editable != nil {
		_ = editable.Close()
		t.Fatal("editor lookup accepted a descriptor from the replaced parent")
	}
}
