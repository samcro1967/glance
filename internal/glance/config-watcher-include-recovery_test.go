package glance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigFilesWatcherReloadsAfterAtomicIncludeError(t *testing.T) {
	for _, file := range []string{"glance.yml", "home.yml"} {
		for _, renameAway := range []bool{false, true} {
			method := "replace"
			if renameAway {
				method = "rename-away"
			}
			t.Run(file+"/"+method, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				root := filepath.Join(dir, "glance.yml")
				writeConfigTestFile(t, root, "$include: home.yml\n")
				writeConfigTestFile(t, filepath.Join(dir, "home.yml"), "test: initial\n")
				parsed, err := parseYAMLIncludesWithSources(root)
				if err != nil {
					t.Fatal(err)
				}

				changes := make(chan string, 16)
				failures := make(chan error, 16)
				stop, err := configFilesWatcherWithSources(root, parsed, func(current *parsedYAMLConfig) {
					changes <- string(current.Contents)
				}, func(err error) {
					failures <- err
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := stop(); err != nil {
						t.Error(err)
					}
				})

				target := filepath.Join(dir, file)
				save := func(contents string) {
					t.Helper()
					if renameAway {
						if err := os.Rename(target, target+"~"); err != nil {
							t.Fatal(err)
						}
						writeConfigTestFile(t, target, contents)
					} else {
						writeConfigTestFile(t, target+".tmp", contents)
						if err := os.Rename(target+".tmp", target); err != nil {
							t.Fatal(err)
						}
					}
				}
				save("$include: missing.yml\n")
				deadline := time.After(5 * time.Second)
			waitFailure:
				for {
					select {
					case err := <-failures:
						var reloadErr *configWatcherReloadError
						if errors.As(err, &reloadErr) && strings.Contains(err.Error(), "missing.yml") {
							break waitFailure
						}
					case got := <-changes:
						t.Fatalf("watcher accepted an unresolved include: %q", got)
					case <-deadline:
						t.Fatal("watcher did not report the unresolved include")
					}
				}

				// A second replacement must recover, even if no watched file
				// is manually touched and the missing include remains absent.
				for _, want := range []string{"test: recovered\n", "test: next-save\n"} {
					save(want)
					select {
					case got := <-changes:
						if strings.TrimSpace(got) != strings.TrimSpace(want) {
							t.Fatalf("configuration = %q, want %q", got, want)
						}
					case <-time.After(5 * time.Second):
						t.Fatal("watcher stopped observing subsequent atomic saves")
					}
				}
			})
		}
	}
}
