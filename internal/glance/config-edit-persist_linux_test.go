package glance

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const editPersistenceFixture = "pages:\n  - name: Home\n    center-vertically: false # preserve\n    columns: [{size: full}]\n"

func configEditDiskFixture(t *testing.T) (root, configDir, recoveryDir string) {
	t.Helper()
	// The editor profile deliberately excludes tmpfs. Use the repository's
	// filesystem so this test qualifies the same local filesystem as the host.
	directory, err := os.MkdirTemp(".", ".glance-edit-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	directory, err = filepath.Abs(directory)
	if err != nil {
		t.Fatal(err)
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(directory, &fs); err != nil {
		t.Fatal(err)
	}
	if fs.Type != unix.EXT4_SUPER_MAGIC {
		t.Skipf("writable ext filesystem required, found magic %#x", fs.Type)
	}
	configDir = filepath.Join(directory, "config")
	recoveryDir = filepath.Join(directory, "recovery")
	if err := os.Mkdir(recoveryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	root = writeEditSourceFixture(t, configDir, "glance.yml", editPersistenceFixture)
	return root, configDir, recoveryDir
}

func configEditDiskCandidate(t *testing.T, root string, value bool) *configEditCandidate {
	t.Helper()
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{configEditSelector{}, value}})
	if err != nil || candidate.post == nil {
		t.Fatalf("could not prepare a changed boolean: %v", err)
	}
	return candidate
}

func openTestConfigEditRecovery(t *testing.T, recoveryPath, configPath string) *configEditRecovery {
	t.Helper()
	recovery, err := openConfigEditRecovery(recoveryPath, configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(recovery.close)
	return recovery
}

func TestConfigEditPersistencePreservesMetadataAndRotatesHistory(t *testing.T) {
	root, configDir, recoveryDir := configEditDiskFixture(t)
	if err := os.Chmod(root, 0o640); err != nil {
		t.Fatal(err)
	}
	recovery := openTestConfigEditRecovery(t, recoveryDir, configDir)
	if _, err := openConfigEditRecovery(recoveryDir, configDir); !errors.Is(err, errConfigEditConflict) {
		t.Fatalf("cooperative lock accepted a second holder: %v", err)
	}
	var previous *configEditRecord
	for i, value := range []bool{true, false} {
		candidate := configEditDiskCandidate(t, root, value)
		record, err := persistConfigEdit(recovery, []string{"first", "second"}[i], candidate)
		if err != nil {
			t.Fatal(err)
		}
		written, err := os.ReadFile(root)
		if err != nil || !bytes.Equal(written, candidate.post) {
			t.Fatalf("unexpected persisted image: %v", err)
		}
		pending, err := recovery.read(configEditPending)
		if err != nil || pending == nil || !bytes.Equal(pending.Preimage, candidate.target.contents) ||
			pending.classify(written) != "postimage" {
			t.Fatalf("pending record was not retained privately: %v", err)
		}
		info, err := os.Stat(root)
		if err != nil || info.Mode().Perm() != 0o640 || os.SameFile(info, candidate.target.info) {
			t.Fatalf("replacement did not preserve mode and replace the inode: %v", err)
		}
		if err := recovery.finish(record, true); err != nil {
			t.Fatal(err)
		}
		history, err := recovery.read(configEditPrevious)
		if err != nil || history == nil || history.TransactionID != record.TransactionID ||
			(previous != nil && bytes.Equal(previous.Preimage, history.Preimage)) {
			t.Fatalf("history did not rotate: %v", err)
		}
		previous = history
	}
	files, err := os.ReadDir(recoveryDir)
	if err != nil || len(files) != 2 {
		t.Fatalf("expected exactly the stable lock and previous record: %v", err)
	}
}

func TestConfigEditPersistenceChangesOnlyNestedInclude(t *testing.T) {
	root, configDir, recoveryDir := configEditDiskFixture(t)
	const rootSource = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: nested/stack.yml\n"
	const stackSource = "- type: stack\n  widgets:\n    $include: children/clock.yml\n"
	const leafSource = "- {type: clock, hide-header: false} # preserve\n"
	writeEditSourceFixture(t, configDir, "glance.yml", rootSource)
	stack := writeEditSourceFixture(t, configDir, "nested/stack.yml", stackSource)
	leaf := writeEditSourceFixture(t, configDir, "nested/children/clock.yml", leafSource)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	clock := configEditSelector{region: "widgets", widgets: []int{0, 0}}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{clock, true}})
	if err != nil {
		t.Fatal(err)
	}
	recovery := openTestConfigEditRecovery(t, recoveryDir, configDir)
	record, err := persistConfigEdit(recovery, "nested", candidate)
	if err != nil {
		t.Fatal(err)
	}
	if record.Target != filepath.Join("nested", "children", "clock.yml") {
		t.Fatal("recovery record did not bind to the nested source")
	}
	for path, expected := range map[string]string{root: rootSource, stack: stackSource, leaf: "- {type: clock, hide-header: true} # preserve\n"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != expected {
			t.Fatalf("unexpected source after the nested transaction: %v", err)
		}
	}
}

func TestConfigEditPersistenceRejectsCommentOnlyChange(t *testing.T) {
	root, configDir, recoveryDir := configEditDiskFixture(t)
	recovery := openTestConfigEditRecovery(t, recoveryDir, configDir)
	candidate := configEditDiskCandidate(t, root, true)
	external := []byte("# outside writer\n" + editPersistenceFixture)
	if err := os.WriteFile(root, external, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := persistConfigEdit(recovery, "stale", candidate); !errors.Is(err, errConfigEditConflict) {
		t.Fatalf("comment-only external change was accepted: %v", err)
	}
	contents, err := os.ReadFile(root)
	if err != nil || !bytes.Equal(contents, external) {
		t.Fatalf("conflict modified the source: %v", err)
	}
	if pending, err := recovery.read(configEditPending); err != nil || pending != nil {
		t.Fatalf("conflict left a pending record: %v", err)
	}
}

func TestConfigEditPersistenceAbortsAtFinalAuthorization(t *testing.T) {
	root, configDir, recoveryDir := configEditDiskFixture(t)
	recovery := openTestConfigEditRecovery(t, recoveryDir, configDir)
	candidate := configEditDiskCandidate(t, root, true)
	denied := errors.New("writer no longer authorized")
	_, err := persistConfigEdit(recovery, "revoked", candidate, func() error { return denied })
	if !errors.Is(err, denied) {
		t.Fatalf("late authorizer result was lost: %v", err)
	}
	if current, err := os.ReadFile(root); err != nil || string(current) != editPersistenceFixture {
		t.Fatalf("denied transaction modified its target: %v", err)
	}
	if pending, err := recovery.read(configEditPending); err != nil || pending != nil {
		t.Fatalf("denied transaction left pending evidence: %v", err)
	}
}

func TestConfigEditPersistenceReportsDurableButInactiveAfterExternalRace(t *testing.T) {
	root, configDir, recoveryDir := configEditDiskFixture(t)
	rootText := editPersistenceFixture + "branding:\n  $include: branding.yml\n"
	writeEditSourceFixture(t, configDir, "glance.yml", rootText)
	dependency := writeEditSourceFixture(t, configDir, "branding.yml", "app-name: Original\n")
	recovery := openTestConfigEditRecovery(t, recoveryDir, configDir)
	candidate := configEditDiskCandidate(t, root, true)
	record, err := persistConfigEdit(recovery, "racing-dependency", candidate, func() error {
		// This stands in for an outside writer ignoring the advisory lock
		// after the last pre-rename check.
		return os.WriteFile(dependency, []byte("app-name: Revised\n"), 0o600)
	})
	if !errors.Is(err, errConfigEditPersistedInactive) || record == nil {
		t.Fatalf("expected a durable but inactive result: %v", err)
	}
	if got, err := os.ReadFile(root); err != nil || !bytes.Equal(got, candidate.post) {
		t.Fatalf("verified postimage was not left in place: %v", err)
	}
	pending, err := recovery.read(configEditPending)
	if err != nil || pending == nil || pending.TransactionID != record.TransactionID {
		t.Fatalf("recovery record was lost: %v", err)
	}
}

func TestConfigEditPersistenceRefusesReplacedParentAfterStaging(t *testing.T) {
	root, configDir, _ := configEditDiskFixture(t)
	candidate := configEditDiskCandidate(t, root, true)
	file, err := openConfigEditFile(configDir, candidate.target)
	if err != nil {
		t.Fatal(err)
	}
	defer file.close()
	stage, err := file.stage()
	if err != nil {
		t.Fatal(err)
	}
	defer stage.close()
	if err := stage.write(candidate.post); err != nil {
		t.Fatal(err)
	}
	retired := filepath.Join(filepath.Dir(configDir), "retired")
	if err := os.Rename(configDir, retired); err != nil {
		t.Fatal(err)
	}
	const external = "# new parent\n" + editPersistenceFixture
	writeEditSourceFixture(t, configDir, "glance.yml", external)
	if err := stage.replace(); !errors.Is(err, errConfigEditConflict) {
		t.Fatalf("replacement followed a stale directory descriptor: %v", err)
	}
	if active, err := os.ReadFile(root); err != nil || string(active) != external {
		t.Fatalf("replacement modified a newer file: %v", err)
	}
	if old, err := os.ReadFile(filepath.Join(retired, "glance.yml")); err != nil || string(old) != editPersistenceFixture {
		t.Fatalf("replacement modified the retired directory: %v", err)
	}
}

func TestConfigEditPersistenceRejectsUnsafeMetadataAndRecoveryPaths(t *testing.T) {
	root, configDir, recoveryDir := configEditDiskFixture(t)
	candidate := configEditDiskCandidate(t, root, true)
	if _, err := openConfigEditRecovery(recoveryDir, filepath.Dir(configDir)); !errors.Is(err, errConfigEditFilesystem) {
		t.Fatalf("recovery inside a forbidden directory was accepted: %v", err)
	}
	if err := os.Chmod(root, 0o440); err != nil {
		t.Fatal(err)
	}
	if _, err := openConfigEditFile(configDir, candidate.target); !errors.Is(err, errConfigEditFilesystem) {
		t.Fatalf("read-only source was accepted: %v", err)
	}
	if err := os.Chmod(root, 0o664); err != nil {
		t.Fatal(err)
	}
	if _, err := openConfigEditFile(configDir, candidate.target); !errors.Is(err, errConfigEditFilesystem) {
		t.Fatalf("group-writable source was accepted: %v", err)
	}
	if err := os.Chmod(root, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(root, "user.config-edit-test", []byte("opaque"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := openConfigEditFile(configDir, candidate.target); !errors.Is(err, errConfigEditFilesystem) {
		t.Fatalf("source with unknown xattrs was accepted: %v", err)
	}
}

func TestConfigEditRecoveryReconcilesWithoutRewritingYAML(t *testing.T) {
	for _, phase := range []string{"preimage", "postimage", "unknown"} {
		t.Run(phase, func(t *testing.T) {
			root, configDir, recoveryDir := configEditDiskFixture(t)
			crashConfigEdit(t, root, recoveryDir, phase)
			recovery := openTestConfigEditRecovery(t, recoveryDir, configDir)
			if phase == "unknown" {
				original, err := os.ReadFile(root)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(root, append([]byte("# newer\n"), original...), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			inputs, err := freezeConfigEditInputs(document)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := inputs.compile("", nil); err != nil {
				t.Fatal(err)
			}
			result, err := recovery.reconcile(inputs)
			image, readErr := os.ReadFile(root)
			if readErr != nil || !bytes.Equal(image, inputs.root.contents) {
				t.Fatalf("reconciliation rewrote YAML: %v", readErr)
			}
			if phase == "unknown" {
				if !errors.Is(err, errConfigEditUncertain) {
					t.Fatalf("unknown configuration was reconciled: %v", err)
				}
				return
			}
			if err != nil || result != phase {
				t.Fatalf("recover %s: %q %v", phase, result, err)
			}
			if pending, err := recovery.read(configEditPending); err != nil || pending != nil {
				t.Fatalf("reconciled record was left pending: %v", err)
			}
		})
	}
}

func crashConfigEdit(t *testing.T, root, recoveryPath, phase string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestConfigEditRecoveryCrashChild$")
	child.Env = append(os.Environ(), "GLANCE_EDIT_CRASH_PHASE="+phase, "GLANCE_EDIT_CRASH_ROOT="+root,
		"GLANCE_EDIT_CRASH_RECOVERY="+recoveryPath)
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if scanner.Text() == "configuration-edit-crash-checkpoint" {
			killErr := child.Process.Kill()
			waitErr := child.Wait()
			if killErr != nil || waitErr == nil || ctx.Err() != nil {
				t.Fatalf("could not interrupt transaction: %v, %v", killErr, waitErr)
			}
			return
		}
		t.Log(scanner.Text())
	}
	t.Fatalf("transaction did not reach crash checkpoint: %v, %v", scanner.Err(), child.Wait())
}

func TestConfigEditRecoveryCrashChild(t *testing.T) {
	phase := os.Getenv("GLANCE_EDIT_CRASH_PHASE")
	if phase == "" {
		t.Skip("subprocess only")
	}
	root := os.Getenv("GLANCE_EDIT_CRASH_ROOT")
	configDir := filepath.Dir(root)
	recovery := openTestConfigEditRecovery(t, os.Getenv("GLANCE_EDIT_CRASH_RECOVERY"), configDir)
	if kind, state, ok := strings.Cut(phase, "-"); ok && (kind == "batch" || kind == "creation") {
		var candidate *configEditCandidate
		if kind == "creation" {
			candidate = configEditIncludeFixtureCandidate(t, root, configEditExtractInclude, "clock.yaml")
		} else {
			candidate = configEditBatchFixtureCandidate(t, root, true)
		}
		calls := 0
		_, err := persistConfigEdit(recovery, "interrupted-batch", candidate, func() error {
			calls++
			if state == "preimage" && calls == 1 || state == "partial" && calls == 2 {
				waitForConfigEditCrash(t)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		waitForConfigEditCrash(t)
		return
	}
	candidate := configEditDiskCandidate(t, root, true)
	if phase == "preimage" {
		file, err := openConfigEditFile(configDir, candidate.target)
		if err != nil {
			t.Fatal(err)
		}
		defer file.close()
		stage, err := file.stage()
		if err != nil {
			t.Fatal(err)
		}
		defer stage.close()
		if err := recovery.writePending(stage.record("interrupted", candidate.post)); err != nil {
			t.Fatal(err)
		}
		if err := stage.write(candidate.post); err != nil {
			t.Fatal(err)
		}
		waitForConfigEditCrash(t)
	}
	if _, err := persistConfigEdit(recovery, "interrupted", candidate); err != nil {
		t.Fatal(err)
	}
	waitForConfigEditCrash(t)
}

func waitForConfigEditCrash(t *testing.T) {
	t.Helper()
	fmt.Println("configuration-edit-crash-checkpoint")
	time.Sleep(20 * time.Second)
	t.Fatal("process was not interrupted")
}
