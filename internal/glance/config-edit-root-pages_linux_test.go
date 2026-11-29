package glance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const rootPageFileFixture = "pages:\n  $include: ./pages/news.yml\n  # $include: ./pages/disabled.yml\n  $include: ./pages/status.yml\n\ndashboards:\n  Default:\n    - status\n    - news\n  Admin:\n    - news\n    - status\n"
const rootPageNews = "- name: News\n  columns:\n    - size: full\n      widgets:\n        - type: clock\n"

func rootPageFileTestFixture(t *testing.T) (root, dir, journal string) {
	t.Helper()
	root, dir, journal = configEditDiskFixture(t)
	if err := os.Mkdir(filepath.Join(dir, "pages"), 0700); err != nil {
		t.Fatal(err)
	}
	writeEditSourceFixture(t, dir, "glance.yml", rootPageFileFixture)
	writeEditSourceFixture(t, dir, "pages/news.yml", rootPageNews)
	writeEditSourceFixture(t, dir, "pages/status.yml", strings.Replace(rootPageNews, "News", "Status", 1))
	return root, dir, journal
}

func rootPageCandidate(root string, action string, page int, shared bool, value any) (*configEditCandidate, error) {
	document, err := readConfigEditDocument(root)
	if err != nil {
		return nil, err
	}
	return buildConfigEditCandidate(document, []configEditOperation{{
		configEditSelector{scope: configEditRootFileScope, page: page, structure: action, allowShared: shared}, value,
	}})
}

func TestConfigEditRootPageFileWorkflow(t *testing.T) {
	root, dir, journal := rootPageFileTestFixture(t)
	recovery := openTestConfigEditRecovery(t, journal, dir)
	apply := func(action string, page int, shared bool, value any, version int) *configEditCandidate {
		t.Helper()
		candidate, err := rootPageCandidate(root, action, page, shared, value)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		record, err := persistConfigEdit(recovery, "root-page-file", candidate)
		if err != nil || record.Version != version || !candidate.sourcesPersisted() || recovery.finish(record, true) != nil {
			t.Fatalf("%s: persistence failed: %v", action, err)
		}
		return candidate
	}
	read := func(name string) string {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}

	reordered := apply(configEditRootFileDown, 0, false, true, 4)
	want := strings.NewReplacer("news.yml", "status.yml", "status.yml", "news.yml").Replace(rootPageFileFixture)
	defaultPages, _ := reordered.compiled.config.Dashboards.Get("Default")
	adminPages, _ := reordered.compiled.config.Dashboards.Get("Admin")
	if read("glance.yml") != want || reordered.compiled.config.Pages[0].Slug != "status" ||
		!slices.Equal(defaultPages, []string{"status", "news"}) || !slices.Equal(adminPages, []string{"news", "status"}) {
		t.Fatal("moving the reference changed dashboard order or unrelated source bytes")
	}

	writeEditSourceFixture(t, dir, "pages/news-replacement.yml", rootPageNews+"# keep original file\n")
	apply(configEditRootFileRetarget, 1, true, []any{"item", "filename", "pages/news-replacement.yml"}, 4)
	if read("pages/news.yml") != rootPageNews ||
		read("glance.yml") != strings.Replace(want, "./pages/news.yml", "pages/news-replacement.yml", 1) {
		t.Fatal("changing the target modified the original file or unrelated bytes")
	}

	created := apply(configEditRootFileCreate, 1, false, []any{"item", "name", "Sandbox Page", "filename", "pages/sandbox.yml", "dashboard", "Default"}, 3)
	defaultPages, _ = created.compiled.config.Dashboards.Get("Default")
	mode, err := os.Stat(filepath.Join(dir, "pages/sandbox.yml"))
	if err != nil || mode.Mode().Perm() != 0600 || !slices.Equal(defaultPages, []string{"status", "news", "sandbox-page"}) ||
		read("pages/sandbox.yml") != "- name: \"Sandbox Page\"\n  columns:\n    - size: full\n" {
		t.Fatalf("new page or dashboard membership was not verified: %v", err)
	}

	if _, err := rootPageCandidate(root, configEditRootFileRemove, 2, false, true); !errors.Is(err, errConfigEditOperations) {
		t.Fatalf("remove accepted without dashboard confirmation: %v", err)
	}
	apply(configEditRootFileRemove, 2, true, true, 4)
	if strings.Contains(read("glance.yml"), "sandbox") || !strings.Contains(read("pages/sandbox.yml"), "Sandbox Page") {
		t.Fatal("remove did not clear the references while retaining the file")
	}
	apply(configEditRootFileAdd, 1, false, []any{"item", "filename", "pages/sandbox.yml"}, 4)
	if !strings.Contains(read("glance.yml"), "$include: pages/sandbox.yml\n") || strings.Contains(read("glance.yml"), "- sandbox-page") {
		t.Fatal("attach changed dashboard membership")
	}
}

func TestConfigEditRootPageFileRejectsUnsafeChanges(t *testing.T) {
	root, dir, journal := rootPageFileTestFixture(t)
	writeEditSourceFixture(t, dir, "pages/different.yml", strings.Replace(rootPageNews, "News", "Different", 1))
	if err := os.Symlink("different.yml", filepath.Join(dir, "pages/linked.yml")); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		action, filename string
	}{
		{configEditRootFileAdd, "../different.yml"},
		{configEditRootFileAdd, "pages/linked.yml"},
		{configEditRootFileAdd, "pages/status.yml"},
		{configEditRootFileRetarget, "pages/different.yml"},
	} {
		if _, err := rootPageCandidate(root, test.action, 0, true, []any{"item", "filename", test.filename}); err == nil {
			t.Fatalf("accepted %s with %s", test.action, test.filename)
		}
	}
	candidate, err := rootPageCandidate(root, configEditRootFileCreate, 0, false,
		[]any{"item", "name", "Collision", "filename", "pages/created.yml", "dashboard", "Default"})
	if err != nil {
		t.Fatal(err)
	}
	writeEditSourceFixture(t, dir, "pages/created.yml", "# competing writer\n")
	recovery := openTestConfigEditRecovery(t, journal, dir)
	if _, err := persistConfigEdit(recovery, "root-page-collision", candidate); err == nil {
		t.Fatal("overwrote a competing file")
	}
	got, err := os.ReadFile(root)
	other, otherErr := os.ReadFile(filepath.Join(dir, "pages/created.yml"))
	if err != nil || otherErr != nil || !bytes.Equal(got, []byte(rootPageFileFixture)) || string(other) != "# competing writer\n" {
		t.Fatalf("collision changed live configuration: %v %v", err, otherErr)
	}
}
