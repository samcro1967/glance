package glance

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const generationFixture = `
server:
  host: 127.0.0.1
  port: 0
  resource-proxy:
    allowed-origins: [http://assets.example]
pages:
  - name: Home
    columns: [{size: full}]
`

func TestPreparedRuntimeGenerationIsPrivateUntilPublication(t *testing.T) {
	old := newGlanceTestApplication(t, generationFixture)
	runtime := old.newRuntime()
	defer runtime.stop()
	generation := &runtimeGeneration{runtime: runtime, config: &old.Config}
	server, err := newProcessServer("127.0.0.1", 0, runtime.handler)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.shutdown() }()
	server.setActiveApplication(old)

	raw := "http://assets.example/new.png"
	candidate, err := newConfigFromYAML([]byte(generationFixture + "\nbranding:\n  logo-url: " + raw + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := generation.prepare(candidate, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.discard()
	app := prepared.runtime.app
	id := strings.TrimPrefix(app.Config.Branding.LogoURL, "/api/resource-proxy/")
	if id == app.Config.Branding.LogoURL {
		t.Fatal("candidate logo was not prepared through the proxy")
	}
	if _, exists := old.resourceProxy.lookup(id); exists || generation.runtime != runtime ||
		server.activeApplication.Load() != old || prepared.runtime.ctx.Err() != nil {
		t.Fatal("preparation changed the active generation")
	}
	concurrentID, err := old.resourceProxy.register(raw)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := generation.publish(server, prepared)
	if err != nil {
		t.Fatal(err)
	}
	defer generation.runtime.stop()
	if previous != runtime || server.activeApplication.Load() != app || app.resourceProxy != old.resourceProxy ||
		prepared.runtime != nil || app.preparedProxyRegistrations != nil {
		t.Fatal("publication did not transfer the prepared generation")
	}
	for _, registration := range []string{id, concurrentID} {
		if got, ok := app.resourceProxy.lookup(registration); !ok || got != raw {
			t.Fatal("publication lost a prepared or concurrent proxy registration")
		}
	}
	if _, err := generation.publish(server, prepared); err == nil {
		t.Fatal("a consumed preparation was published twice")
	}
}

func TestPreparedRuntimeGenerationPersonalStateAndOIDC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	secret := base64.StdEncoding.EncodeToString(make([]byte, AUTH_SECRET_KEY_LENGTH))
	yaml := generationFixture + "\nauth:\n  secret-key: " + secret + `
  users:
    writer:
      password: synthetic-password
`
	readConfig := func(path string) *config {
		t.Helper()
		c, err := newConfigFromYAML([]byte(yaml))
		if err != nil {
			t.Fatal(err)
		}
		c.Server.PersonalState.Enabled = true
		c.Server.PersonalState.Path = path
		return c
	}
	initialConfig := readConfig(path)
	old, err := newApplication(initialConfig)
	if err != nil {
		t.Fatal(err)
	}
	if initialConfig.Auth.Users["writer"].Password != "synthetic-password" ||
		old.Config.Auth.Users["writer"].Password != "" || len(old.Config.Auth.Users["writer"].PasswordHash) == 0 {
		t.Fatal("runtime authentication did not keep the compiler input isolated")
	}
	runtime := old.newRuntime()
	defer runtime.stop()
	generation := &runtimeGeneration{runtime: runtime, config: &old.Config}
	if err := os.WriteFile(path, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	prepared, err := generation.prepare(readConfig(path), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.runtime.app.personalState != old.personalState {
		t.Fatal("preparation did not reuse the active personal-state store")
	}
	ctx := prepared.runtime.ctx
	prepared.discard()
	if ctx.Err() == nil || runtime.ctx.Err() != nil {
		t.Fatal("discard did not isolate runtime cleanup")
	}
	changedPath := filepath.Join(filepath.Dir(path), "other.json")
	if err := os.WriteFile(changedPath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := generation.prepare(readConfig(changedPath), nil, nil, true); err == nil {
		t.Fatal("editor preparation opened a different personal-state store")
	}
	manual, err := generation.prepare(readConfig(changedPath), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	manual.discard()
	for _, source := range []string{path, changedPath} {
		if contents, err := os.ReadFile(source); err != nil || string(contents) != "corrupt" {
			t.Fatalf("preparation changed a personal-state file: %v", err)
		}
	}

	var discoveryRequests atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		discoveryRequests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer provider.Close()
	changedOIDC := readConfig(path)
	changedOIDC.Auth.OIDC.Issuer = provider.URL
	if _, err := generation.prepare(changedOIDC, nil, nil, true); err == nil || discoveryRequests.Load() != 0 {
		t.Fatalf("editor preparation attempted new OIDC discovery: %v", err)
	}
}

func TestConfigFilesWatcherObservesAfterGenerationCoordinator(t *testing.T) {
	root := filepath.Join(t.TempDir(), "glance.yml")
	writeConfigTestFile(t, root, "test: initial\n")
	parsed, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	queued := make(chan struct{})
	received := make(chan string, 4)
	failures := make(chan error, 4)
	generation := &runtimeGeneration{}
	generation.mu.Lock()
	locked := true
	defer func() {
		if locked {
			generation.mu.Unlock()
		}
	}()
	stop, err := watchConfigFiles(root, parsed, func(current *parsedYAMLConfig) error {
		received <- string(current.Contents)
		return nil
	}, func(err error) {
		failures <- err
	}, configWatchOptions{coordinate: func(observe func()) {
		once.Do(func() { close(queued) })
		generation.coordinate(observe)
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stop() })

	writeConfigTestFile(t, root, "test: queued\n")
	select {
	case <-queued:
	case err := <-failures:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("no observation queued")
	}
	replacement := filepath.Join(filepath.Dir(root), "replacement.yml")
	writeConfigTestFile(t, replacement, "test: replacement\n")
	if err := os.Rename(replacement, root); err != nil {
		t.Fatal(err)
	}
	generation.mu.Unlock()
	locked = false
	select {
	case got := <-received:
		if got != "test: replacement\n" {
			t.Fatalf("watcher delivered stale source %q", got)
		}
	case err := <-failures:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("no observation after generation lock release")
	}
}

func TestConfigFilesWatcherComparesWithLastPublishedEditorImage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "glance.yml")
	const original = "title: Before\n"
	writeConfigTestFile(t, root, original)
	initial, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	// The editor published new bytes, then a cooperating writer restored
	// the earlier bytes before the watcher processed either notification.
	editor := &configEditor{
		published:       func(*parsedYAMLConfig) bool { return false },
		publishedSource: &parsedYAMLConfig{Contents: []byte("title: After\n")},
	}
	observed := make(chan bool, 2)
	stop, err := watchConfigFiles(root, initial, func(parsed *parsedYAMLConfig) error {
		observed <- parsed.inspectorSourceOnly
		return nil
	}, func(err error) { t.Error(err) }, configWatchOptions{inspect: func() bool { return true }, consume: editor.observe})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stop() })
	writeConfigTestFile(t, root, original)
	select {
	case sourceOnly := <-observed:
		if sourceOnly {
			t.Fatal("watcher mistook a restored runtime configuration for a source-only change")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not reload the restored configuration")
	}
}

func TestConfigFilesWatcherRecoversWhenMissingIncludeAppears(t *testing.T) {
	directory := t.TempDir()
	root := filepath.Join(directory, "glance.yml")
	const initial = "test: initial\n"
	writeConfigTestFile(t, root, initial)
	parsed, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	received := make(chan string, 4)
	failures := make(chan error, 4)
	stop, err := configFilesWatcherWithSources(root, parsed, func(current *parsedYAMLConfig) {
		received <- string(current.Contents)
	}, func(err error) {
		failures <- err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stop() }()
	writeConfigTestFile(t, root, "test:\n  $include: missing/part.yml\n")
	select {
	case <-failures:
	case <-received:
		t.Fatal("watcher accepted an unresolved include")
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not report the missing include")
	}
	missing := filepath.Join(directory, "missing")
	if err := os.Mkdir(missing, 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfigTestFile(t, filepath.Join(missing, "part.yml"), "nested: recovered")
	timeout := time.After(5 * time.Second)
	for {
		select {
		case got := <-received:
			if got != "test:\n  nested: recovered\n" {
				t.Fatalf("unexpected recovered source %q", got)
			}
			return
		case <-failures:
			// Creating the directory can trigger another observation
			// before its file is available.
		case <-timeout:
			t.Fatal("watcher did not recover the newly available include")
		}
	}
}

func TestConfigFilesWatcherRecoversRecreatedMainFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "glance.yml")
	writeConfigTestFile(t, root, "test: initial\n")
	parsed, err := parseYAMLIncludesWithSources(root)
	if err != nil {
		t.Fatal(err)
	}
	received := make(chan string, 4)
	failures := make(chan error, 4)
	stop, err := configFilesWatcherWithSources(root, parsed, func(current *parsedYAMLConfig) {
		received <- string(current.Contents)
	}, func(err error) {
		failures <- err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stop() })
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	select {
	case <-failures:
	case <-received:
		t.Fatal("watcher published configuration after the main file was deleted")
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not report the deleted file")
	}
	const replacement = "test: recreated\n"
	writeConfigTestFile(t, root, replacement)
	select {
	case actual := <-received:
		if actual != replacement {
			t.Fatalf("recreated source = %q, want %q", actual, replacement)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not observe the recreated file")
	}
}
