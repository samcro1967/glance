package glance

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Docker target runs this test binary inside the same private bind layout
// as Glance so the journal captures the container's source paths and inodes.
func TestConfigEditorDockerRecoveryFixture(t *testing.T) {
	if os.Getenv("GLANCE_TEST_DOCKER_RECOVERY_FIXTURE") != "true" {
		t.Skip("isolated Docker qualification only")
	}
	const root = "/app/config/glance.yml"
	const journal = "/app/config-recovery"
	crashConfigEdit(t, root, journal, "batch-partial")
	if present, err := configEditWitnessPresent(root); err != nil || !present {
		t.Fatalf("interrupted Docker transaction has no scoped witness: %v", err)
	}
}

func TestConfigEditWitnessRejectsLostOrUnverifiableEvidence(t *testing.T) {
	for _, loss := range []string{"replacement", "missing", "corrupt-journal", "mismatched", "corrupt-witness", "disabled", "removed-policy"} {
		t.Run(loss, func(t *testing.T) {
			passwordHash := editorHTTPFixturePasswordHash(t)
			// Retain a plaintext sentinel alongside prehashed credentials to
			// exercise both forms of private authentication configuration.
			_, root, original := configEditorHTTPFixtureWithSourceTransform(t, batchRootImage, false, func(source string) string {
				return strings.Replace(source, "writer: {password-hash: \""+passwordHash+"\"}", "writer: {password: synthetic-password}", 1)
			}, map[string]string{"clock.yml": batchClockImage})
			if !strings.Contains(original, "password: synthetic-password") || !strings.Contains(original, passwordHash) {
				t.Fatal("witness fixture requires both credential forms")
			}
			dir := filepath.Dir(root)
			journal := filepath.Join(filepath.Dir(dir), "recovery")
			pending, witness := filepath.Join(journal, configEditPending), configEditWitnessPath(root)
			crashConfigEdit(t, root, journal, "batch-partial")
			mixed := strings.Replace(original, "center-vertically: false", "center-vertically: true", 1)
			if data, err := os.ReadFile(root); err != nil || string(data) != mixed {
				t.Fatalf("fixture did not persist a partial exchange: %v", err)
			}
			before, err := os.ReadFile(witness)
			if err != nil || len(before) == 0 || strings.Contains(string(before), journal) || strings.Contains(string(before), "synthetic-password") || strings.Contains(string(before), passwordHash) {
				t.Fatalf("witness was not private transaction metadata: %v", err)
			}
			var disruption error
			switch loss {
			case "replacement":
				if err := os.Rename(journal, journal+"-original"); err != nil {
					t.Fatal(err)
				}
				disruption = os.Mkdir(journal, 0o700)
			case "missing":
				disruption = os.Rename(pending, pending+"-original")
			case "corrupt-journal":
				disruption = os.WriteFile(pending, []byte("invalid journal"), 0o600)
			case "mismatched":
				data, err := os.ReadFile(pending)
				var record configEditRecord
				if err != nil || json.Unmarshal(data, &record) != nil || !record.valid() {
					t.Fatalf("cannot build a second valid journal: %v", err)
				}
				record.TransactionID += "-different"
				data, err = json.Marshal(&record)
				if err != nil {
					t.Fatal(err)
				}
				disruption = os.WriteFile(pending, data, 0o600)
			case "corrupt-witness":
				before = []byte("{") // Interrupted witness content or corrupt storage.
				disruption = os.WriteFile(witness, before, 0o600)
			case "disabled":
				mixed = strings.Replace(mixed, "editor:\n      enabled: true", "editor:\n      enabled: false", 1)
				disruption = os.WriteFile(root, []byte(mixed), 0o600)
			case "removed-policy":
				start, end := strings.Index(mixed, "  config-inspector:"), strings.Index(mixed, "\nauth:")
				mixed = mixed[:start] + mixed[end+1:]
				disruption = os.WriteFile(root, []byte(mixed), 0o600)
			}
			if disruption != nil {
				t.Fatal(disruption)
			}
			parsed, cfg, err := readStartupConfig(root)
			if parsed != nil || cfg != nil || !errors.Is(err, errConfigEditStartupRecovery) {
				t.Fatalf("startup accepted an unverified image after %s: %v", loss, err)
			}
			for path, want := range map[string]string{root: mixed, filepath.Join(dir, "clock.yml"): batchClockImage, witness: string(before)} {
				if got, err := os.ReadFile(path); err != nil || string(got) != want {
					t.Fatalf("unverifiable recovery modified %s: %v", filepath.Base(path), err)
				}
			}
		})
	}
}

func TestConfigEditWitnessJournalOnlyBoundaries(t *testing.T) {
	for _, phase := range []string{"before-witness", "after-witness"} {
		t.Run(phase, func(t *testing.T) {
			_, root, original := configEditorHTTPFixtureWithContent(t, batchRootImage, map[string]string{"clock.yml": batchClockImage})
			journal := filepath.Join(filepath.Dir(filepath.Dir(root)), "recovery")
			checkpoint := "batch-preimage"
			if phase == "after-witness" {
				checkpoint = "batch-postimage"
			}
			crashConfigEdit(t, root, journal, checkpoint)
			recovery := openTestConfigEditRecovery(t, journal, filepath.Dir(root))
			if err := recovery.bindWitness(root); err != nil {
				t.Fatal(err)
			}
			if record, err := recovery.read(configEditPending); err != nil || record == nil || recovery.witness.live == nil {
				t.Fatalf("checkpoint lacked durable evidence: %v", err)
			}
			// A journal-only state may result before creating a witness or
			// after clearing it. Neither case can contain a partial image.
			if err := recovery.witness.finish(); err != nil {
				t.Fatal(err)
			}
			recovery.close()
			_, cfg, err := readStartupConfig(root)
			wantPost := phase == "after-witness"
			if err != nil || cfg == nil || cfg.Pages[0].CenterVertically != wantPost {
				t.Fatalf("journal-only recovery failed: %v", err)
			}
			clock := batchClockImage
			if wantPost {
				original = strings.Replace(original, "center-vertically: false", "center-vertically: true", 1)
				clock = strings.Replace(clock, "false", "true", 1)
			}
			for path, want := range map[string]string{root: original, filepath.Join(filepath.Dir(root), "clock.yml"): clock} {
				if data, err := os.ReadFile(path); err != nil || string(data) != want {
					t.Fatalf("wrong bytes after reconciliation of %s: %v", filepath.Base(path), err)
				}
			}
			if _, err := os.Lstat(filepath.Join(journal, configEditPending)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("pending journal was not retired: %v", err)
			}
		})
	}
}

func TestConfigEditWitnessInterruptedJournalPublication(t *testing.T) {
	editor, root, original := configEditorHTTPFixtureWithContent(t, batchRootImage, map[string]string{"clock.yml": batchClockImage})
	journal := editor.generation.runtime.app.Config.Server.ConfigInspector.Editor.Recovery
	shadow := filepath.Join(journal, configEditShadow)
	if err := os.WriteFile(shadow, []byte("{unfinished"), 0o600); err != nil {
		t.Fatal(err)
	}
	parsed, cfg, err := readStartupConfig(root)
	if parsed != nil || cfg != nil || !errors.Is(err, errConfigEditStartupRecovery) {
		t.Fatalf("startup accepted an unverified journal publication: %v", err)
	}
	if data, err := os.ReadFile(root); err != nil || string(data) != original {
		t.Fatalf("unfinished journal changed live YAML: %v", err)
	}
	if data, err := os.ReadFile(shadow); err != nil || string(data) != "{unfinished" {
		t.Fatalf("unfinished journal evidence was lost: %v", err)
	}
}

func TestConfigEditWitnessRootIncludeRecovery(t *testing.T) {
	editor, root, original := configEditorHTTPFixtureWithContent(t, rootPageFileFixture, map[string]string{
		"pages/news.yml": rootPageNews, "pages/status.yml": strings.Replace(rootPageNews, "News", "Status", 1),
	})
	dir := filepath.Dir(root)
	journal := editor.generation.runtime.app.Config.Server.ConfigInspector.Editor.Recovery
	fragment := filepath.Join(dir, "pages", "sandbox.yml")
	commitThenRestart := func(candidate *configEditCandidate, version int) *config {
		t.Helper()
		recovery := openTestConfigEditRecovery(t, journal, dir)
		record, err := persistConfigEdit(recovery, "root-include-restart", candidate)
		if err != nil || record == nil || record.Version != version || !candidate.sourcesPersisted() || recovery.witness.live == nil {
			t.Fatalf("did not reach the committed image with pending evidence: %v", err)
		}
		recovery.close()
		_, cfg, err := readStartupConfig(root)
		if err != nil || cfg == nil {
			t.Fatalf("startup did not reconcile the root include transaction: %v", err)
		}
		if present, err := configEditWitnessPresent(root); err != nil || present {
			t.Fatalf("completed recovery retained a witness: %v", err)
		}
		return cfg
	}
	candidate, err := rootPageCandidate(root, configEditRootFileCreate, 1, false,
		[]any{"item", "name", "Sandbox Page", "filename", "pages/sandbox.yml", "dashboard", "Default"})
	if err != nil {
		t.Fatal(err)
	}
	created := commitThenRestart(candidate, 3)
	if len(created.Pages) != 3 || created.Pages[2].Slug != "sandbox-page" {
		t.Fatal("startup lost the created page")
	}
	before, err := os.Stat(fragment)
	if err != nil || before.Mode().Perm() != 0o600 {
		t.Fatalf("created fragment mode was not retained: %v", err)
	}
	candidate, err = rootPageCandidate(root, configEditRootFileRemove, 2, true, true)
	if err != nil {
		t.Fatal(err)
	}
	removed := commitThenRestart(candidate, 4)
	after, statErr := os.Stat(fragment)
	rootImage, readErr := os.ReadFile(root)
	if len(removed.Pages) != 2 || statErr != nil || !os.SameFile(before, after) || readErr != nil || string(rootImage) != original {
		t.Fatalf("detaching the include changed unrelated bytes or did not preserve the fragment: %v %v", statErr, readErr)
	}
}

func TestConfigEditWitnessExcludedFromIncludesAndAssets(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "glance.yml")
	witness := filepath.Base(configEditWitnessPath(root))
	for name, value := range map[string]string{witness: "private-recovery-test", "ordinary.txt": "ordinary"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alias := "alias.yml"
	if err := os.Symlink(witness, filepath.Join(dir, alias)); err != nil {
		t.Fatal(err)
	}
	assets := http.FileServer(configEditAssetDirectory(dir))
	for _, name := range []string{witness, alias} {
		if err := os.WriteFile(root, []byte("$include: "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := parseYAMLIncludesWithSources(root); err == nil {
			t.Fatalf("internal asset %q entered the include graph", name)
		}
		response := httptest.NewRecorder()
		assets.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/"+name, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("internal asset %q returned %d", name, response.Code)
		}
	}
	listing := httptest.NewRecorder()
	assets.ServeHTTP(listing, httptest.NewRequest(http.MethodGet, "/", nil))
	if strings.Contains(listing.Body.String(), witness) || !strings.Contains(listing.Body.String(), "ordinary.txt") {
		t.Fatal("assets listing did not hide the witness and retain ordinary entries")
	}
}
