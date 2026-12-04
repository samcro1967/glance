package glance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const batchRootImage = "pages:\n  - name: Home\n    center-vertically: false # preserve\n    columns:\n      - size: full\n        widgets:\n          $include: clock.yml\n"
const batchClockImage = "- type: clock\r\n  hide-header: false # preserve\r\n"

func configEditBatchDiskFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root, dir, journal := configEditDiskFixture(t)
	writeEditSourceFixture(t, dir, "glance.yml", batchRootImage)
	writeEditSourceFixture(t, dir, "clock.yml", batchClockImage)
	for _, path := range []string{root, filepath.Join(dir, "clock.yml")} {
		if err := os.Chmod(path, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return root, dir, journal
}

func configEditBatchFixtureCandidate(t *testing.T, root string, value bool) *configEditCandidate {
	t.Helper()
	d, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := buildConfigEditCandidate(d, []configEditOperation{
		{configEditSelector{}, value},
		{configEditSelector{region: "widgets", widgets: []int{0}}, value},
	})
	if err != nil || len(candidate.changes) != 2 {
		t.Fatalf("batch candidate: %v", err)
	}
	return candidate
}

func requireConfigEditBatchImages(t *testing.T, root string, value bool) {
	t.Helper()
	for name, image := range map[string]string{"glance.yml": batchRootImage, "clock.yml": batchClockImage} {
		if value {
			image = strings.Replace(image, "false", "true", 1)
		}
		path := filepath.Join(filepath.Dir(root), name)
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, []byte(image)) {
			t.Fatalf("wrong image: %s: %v", name, err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("wrong metadata: %s: %v", name, err)
		}
	}
}

func TestConfigEditBatchPersistenceRoundTrip(t *testing.T) {
	root, dir, journal := configEditBatchDiskFixture(t)
	recovery := openTestConfigEditRecovery(t, journal, dir)
	for _, value := range []bool{true, false} {
		candidate := configEditBatchFixtureCandidate(t, root, value)
		record, err := persistConfigEdit(recovery, "batch", candidate)
		if err != nil {
			t.Fatal(err)
		}
		if record.Version != 2 || len(record.Entries) != 2 || !record.valid() || !candidate.sourcesPersisted() {
			t.Fatal("batch evidence missing")
		}
		requireConfigEditBatchImages(t, root, value)
		if err := recovery.finish(record, true); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("unexpected stages: %v", err)
	}
}

func TestConfigEditBatchRollbackAndCompetingWrite(t *testing.T) {
	for _, competing := range []bool{false, true} {
		name := "clean"
		if competing {
			name = "external"
		}
		t.Run(name, func(t *testing.T) {
			root, dir, journal := configEditBatchDiskFixture(t)
			recovery := openTestConfigEditRecovery(t, journal, dir)
			candidate := configEditBatchFixtureCandidate(t, root, true)
			calls := 0
			external := []byte("# competing writer\n" + batchRootImage)
			record, err := persistConfigEdit(recovery, "batch", candidate, func() error {
				calls++
				if calls == 1 {
					return nil
				}
				if competing {
					if err := os.WriteFile(candidate.changes[0].source.path, external, 0o640); err != nil {
						t.Fatal(err)
					}
				}
				return errConfigEditConflict
			})
			if calls != 2 {
				t.Fatalf("expected two boundaries, got %d: %v", calls, err)
			}
			pending, readErr := recovery.read(configEditPending)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if competing {
				if !errors.Is(err, errConfigEditUncertain) || record == nil || pending == nil {
					t.Fatalf("competing write not retained: %v", err)
				}
				data, err := os.ReadFile(candidate.changes[0].source.path)
				if err != nil || !bytes.Equal(data, external) {
					t.Fatal("competing write overwritten")
				}
				return
			}
			if !errors.Is(err, errConfigEditConflict) || pending != nil {
				t.Fatalf("clean rollback failed: %v", err)
			}
			requireConfigEditBatchImages(t, root, false)
			for _, change := range candidate.changes {
				info, err := os.Stat(change.source.path)
				if err != nil || !os.SameFile(info, change.source.info) {
					t.Fatal("rollback lost original inode")
				}
			}
		})
	}
}

func TestConfigEditBatchCrashRecovery(t *testing.T) {
	for _, phase := range []string{"batch-preimage", "batch-partial", "batch-postimage"} {
		t.Run(phase, func(t *testing.T) {
			root, dir, journal := configEditBatchDiskFixture(t)
			original := configEditBatchFixtureCandidate(t, root, true)
			crashConfigEdit(t, root, journal, phase)
			recovery := openTestConfigEditRecovery(t, journal, dir)
			record, err := recovery.read(configEditPending)
			if err != nil || record == nil || record.Version != 2 {
				t.Fatalf("pending batch missing: %v", err)
			}
			d, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			inputs, err := freezeConfigEditInputs(d)
			if err != nil {
				t.Fatal(err)
			}
			if phase == "batch-partial" {
				outcome, err := recovery.reconcileBatchImages(inputs, record, false)
				if outcome != "partial" || !errors.Is(err, errConfigEditUncertain) {
					t.Fatalf("mixed graph accepted: %s %v", outcome, err)
				}
			}
			outcome, err := recovery.reconcileBatchImages(inputs, record, true)
			want := strings.TrimPrefix(phase, "batch-")
			if want == "partial" {
				want = "rolled-back"
			}
			if err != nil || outcome != want {
				t.Fatalf("recovery: %s %v", outcome, err)
			}
			requireConfigEditBatchImages(t, root, phase == "batch-postimage")
			if phase != "batch-postimage" {
				for _, change := range original.changes {
					info, err := os.Stat(change.source.path)
					if err != nil || !os.SameFile(info, change.source.info) {
						t.Fatal("recovery lost original inode")
					}
				}
			}
			pending, err := recovery.read(configEditPending)
			if err != nil || pending != nil {
				t.Fatal("pending evidence not retired")
			}
		})
	}
}

func TestConfigEditImplicitDefaultDashboard(t *testing.T) {
	dir := t.TempDir()
	requireEditRoot(t, dir)
	source := "pages:\n  - name: Home\n    columns: [{size: full}]\n  - name: Other\n    slug: other-route\n    columns: [{size: full}]\n"
	root := writeEditSourceFixture(t, dir, "glance.yml", source)
	d, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := buildConfigEditCandidate(d, []configEditOperation{{configEditSelector{page: 1, dashboard: "Default", structure: configEditCreateDashboard}, []any{"item", "name", "Operations", "initial-page", "existing", "page", "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := "dashboards:\n  Default:\n    - \"home\"\n    - \"other-route\"\n  \"Operations\":\n    - \"other-route\"\n" + source
	if string(candidate.post) != want {
		t.Fatal("implicit transition changed page bytes or order")
	}
	action := configEditSelector{page: 1, dashboard: "Default", structure: configEditCreateDashboard}
	candidate, err = buildConfigEditCandidate(d, []configEditOperation{{action, dashboardCreationNew("Operations", "New Notes", "medium,full")}})
	independentPage := "  - name: \"New Notes\"\n    columns:\n      - size: medium\n      - size: full\n"
	independent := "dashboards:\n  Default:\n    - \"home\"\n    - \"other-route\"\n  \"Operations\":\n    - \"new-notes\"\n" +
		strings.Replace(source, "  - name: Other", independentPage+"  - name: Other", 1)
	if err != nil {
		t.Fatal(err)
	}
	if string(candidate.post) != independent {
		t.Fatalf("independent page changed implicit Default membership:\n%s", candidate.post)
	}
}

func TestConfigEditBatchStartupRecovery(t *testing.T) {
	_, root, source := configEditorHTTPFixtureWithContent(t, batchRootImage, map[string]string{"clock.yml": batchClockImage})
	// The fixture's active application is not replaced by this independent
	// startup read. The subprocess models an interrupted editor transaction.
	dir := filepath.Dir(root)
	journal := filepath.Join(filepath.Dir(dir), "recovery")
	crashConfigEdit(t, root, journal, "batch-partial")
	_, cfg, err := readStartupConfig(root)
	if err != nil || cfg.Pages[0].CenterVertically {
		t.Fatalf("startup did not restore the prior configuration: %v", err)
	}
	for name, image := range map[string]string{root: source, filepath.Join(dir, "clock.yml"): batchClockImage} {
		actual, err := os.ReadFile(name)
		if err != nil || string(actual) != image {
			t.Fatal("startup did not restore exact source")
		}
	}
}

// The private journal must remain bounded and reject duplicate identities,
// malformed paths and altered preimages, including before any filesystem IO.
func TestConfigEditBatchJournalBounds(t *testing.T) {
	before, after := sha256.Sum256([]byte("a")), sha256.Sum256([]byte("b"))
	graph := hex.EncodeToString(before[:])
	entry := func(name string, inode uint64) configEditRecord {
		return configEditRecord{Version: 1, TransactionID: "batch", Target: name, Temp: ".glance-edit-" + name,
			Root: configEditJournalIdentity{Inode: 1}, Parent: configEditJournalIdentity{Inode: 2},
			Original: configEditJournalIdentity{Inode: inode}, Replacement: configEditJournalIdentity{Inode: inode + 1},
			Before: before, After: after, Preimage: []byte("a"), Metadata: &configEditJournalMetadata{Mode: 0600}}
	}
	legacy := entry("root", 10)
	legacy.Metadata = nil
	if !legacy.valid() {
		t.Fatal("version-1 compatibility lost")
	}
	record := configEditRecord{Version: 2, TransactionID: "batch", BeforeGraph: graph, AfterGraph: graph,
		BeforeSemantic: &before, AfterSemantic: &after, Entries: []configEditRecord{entry("root", 10), entry("leaf", 20)}}
	if !record.valid() {
		t.Fatal("valid batch rejected")
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var decoded configEditRecord
	if err := json.Unmarshal(data, &decoded); err != nil || !sameConfigEditRecord(&record, &decoded) {
		t.Fatal("journal round trip failed")
	}
	for _, invalid := range []configEditRecord{entry("root", 20), entry("../outside", 20), entry("leaf", 10)} {
		decoded.Entries[1] = invalid
		if decoded.valid() || sameConfigEditRecord(&record, &decoded) {
			t.Fatal("unsafe entry accepted")
		}
	}
	decoded.Entries[1] = entry("leaf", 20)
	decoded.Entries[1].Preimage = []byte("tampered")
	if decoded.valid() {
		t.Fatal("altered preimage accepted")
	}
	decoded.Entries = []configEditRecord{entry("root", 10)}
	for i := 1; i <= configEditMaxFiles; i++ {
		decoded.Entries = append(decoded.Entries, entry(fmt.Sprintf("leaf-%d", i), uint64(20+i*2)))
	}
	if decoded.valid() {
		t.Fatal("file limit exceeded")
	}
}

func TestConfigEditBatchStartupRecoveryUnavailable(t *testing.T) {
	_, root, original := configEditorHTTPFixtureWithContent(t, batchRootImage, map[string]string{"clock.yml": batchClockImage})
	dir := filepath.Dir(root)
	journal := filepath.Join(filepath.Dir(dir), "recovery")
	crashConfigEdit(t, root, journal, "batch-partial")

	readImage := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("unexpected image for %s: %v", filepath.Base(path), err)
		}
	}
	mixedRoot := strings.Replace(original, "center-vertically: false", "center-vertically: true", 1)
	readImage(root, mixedRoot)
	readImage(filepath.Join(dir, "clock.yml"), batchClockImage)
	offline := journal + "-offline"
	if err := os.Rename(journal, offline); err != nil {
		t.Fatal(err)
	}

	parsed, cfg, err := readStartupConfig(root)
	if !errors.Is(err, errConfigEditStartupRecovery) || parsed != nil || cfg != nil {
		t.Fatalf("startup did not reject the mixed generation: %v", err)
	}
	if issue := startupConfigDiagnostic(root, err); !strings.Contains(issue.Summary, "original recovery directory") {
		t.Fatalf("startup recovery gave no storage guidance: %+v", issue)
	}
	readImage(root, mixedRoot)
	readImage(filepath.Join(dir, "clock.yml"), batchClockImage)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	addresses := make(chan string, 1)
	type startupResult struct {
		parsed *parsedYAMLConfig
		cfg    *config
		err    error
	}
	results := make(chan startupResult, 1)
	go func() {
		parsed, cfg, err := recoverStartupConfig(ctx, root, errConfigEditStartupRecovery, 10*time.Millisecond, func(handler http.Handler) (*processServer, error) {
			server, err := newProcessServer("127.0.0.1", 0, handler)
			if err == nil {
				addresses <- server.listener.Addr().String()
			}
			return server, err
		})
		results <- startupResult{parsed, cfg, err}
	}()
	var address string
	select {
	case address = <-addresses:
	case <-ctx.Done():
		t.Fatal("recovery listener did not start")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if readErr != nil || closeErr != nil || response.StatusCode != http.StatusServiceUnavailable ||
		!bytes.Contains(body, []byte("original recovery directory")) {
		t.Fatalf("wrong recovery response: %d %v %v", response.StatusCode, readErr, closeErr)
	}
	if err := os.Rename(offline, journal); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-results:
		if result.err != nil || result.parsed == nil || result.cfg == nil || result.cfg.Pages[0].CenterVertically {
			t.Fatalf("startup did not restore the verified generation: %v", result.err)
		}
	case <-ctx.Done():
		t.Fatal("startup did not resume after restoring the original journal")
	}
	readImage(root, original)
	readImage(filepath.Join(dir, "clock.yml"), batchClockImage)
}

func TestConfigEditStartupRecoveryDisabled(t *testing.T) {
	root := filepath.Join(t.TempDir(), "glance.yml")
	source := "server:\n  config-inspector:\n    editor:\n      recovery-directory: /missing-fixture-recovery\n" + includeFixture
	if err := os.WriteFile(root, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if parsed, cfg, err := readStartupConfig(root); err != nil || parsed == nil || cfg == nil {
		t.Fatalf("startup for a disabled editor depends on recovery storage: %v", err)
	}
}

func TestConfigEditBatchStartupRefreshesPreLockImage(t *testing.T) {
	_, root, _ := configEditorHTTPFixtureWithContent(t, batchRootImage, map[string]string{"clock.yml": batchClockImage})
	journal := filepath.Join(filepath.Dir(filepath.Dir(root)), "recovery")
	crashConfigEdit(t, root, journal, "batch-partial")

	stale, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	staleConfig, err := newConfigFromParsedYAML(stale)
	if err != nil || !staleConfig.Pages[0].CenterVertically {
		t.Fatalf("fixture did not capture the valid mixed image: %v", err)
	}

	// Model another recovery completing before the first startup takes the lock.
	if _, cfg, err := readStartupConfig(root); err != nil || cfg.Pages[0].CenterVertically {
		t.Fatalf("could not restore the completed preimage: %v", err)
	}
	_, cfg, err, handled := recoverConfigEditStartup(root, stale, staleConfig)
	if !handled || err != nil || cfg == nil || cfg.Pages[0].CenterVertically {
		t.Fatalf("startup reused the stale mixed image: %v", err)
	}
}
