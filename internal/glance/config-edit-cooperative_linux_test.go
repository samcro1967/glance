package glance

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigEditorCooperativeRuntimeChild(t *testing.T) {
	path := os.Getenv("GLANCE_TEST_COORDINATION_CONFIG")
	if path == "" {
		t.Skip("subprocess only")
	}
	if err := serveApp(path); err != nil {
		t.Fatal(err)
	}
}

func TestConfigEditorCooperativeRuntime(t *testing.T) {
	const originalClock = "- type: clock\n  title: Original clock\n"
	editor, root, original := configEditorHTTPFixtureWithContent(t, batchRootImage, map[string]string{"clock.yml": originalClock})
	dir := filepath.Dir(root)
	journal := filepath.Join(filepath.Dir(dir), "recovery")
	clock := filepath.Join(dir, "clock.yml")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_, port, err := net.SplitHostPort(address)
	if err != nil || listener.Close() != nil {
		t.Fatal("could not reserve local qualification port")
	}
	write := func(path, image string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(image), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	original = strings.Replace(original, "port: 0", "port: "+port, 1)
	write(root, original)
	log := filepath.Join(t.TempDir(), "runtime.log")
	output, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()
	child := exec.Command(os.Args[0], "-test.run=^TestConfigEditorCooperativeRuntimeChild$")
	child.Env = append(os.Environ(), "GLANCE_TEST_COORDINATION_CONFIG="+root)
	child.Stdout, child.Stderr = output, output
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	waited := false
	defer func() {
		if !waited {
			_ = child.Process.Kill()
			<-exited
		}
	}()
	client := &http.Client{Timeout: time.Second}
	cookie := editorTestCookie(t, editor, "writer", time.Now())
	read := func() (configInspectorState, string) {
		var state configInspectorState
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+configInspectorPath+"/snapshot", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.AddCookie(&http.Cookie{Name: AUTH_SESSION_COOKIE_NAME, Value: cookie})
		response, err := client.Do(request)
		if err != nil {
			return state, ""
		}
		defer func() { _ = response.Body.Close() }()
		data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil || response.StatusCode != http.StatusOK || json.Unmarshal(data, &state) != nil {
			return configInspectorState{}, ""
		}
		return state, string(data)
	}
	waitFor := func(label string, rejected bool) configInspectorState {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			state, data := read()
			if state.Rejected == rejected && strings.Contains(data, label) {
				return state
			}
			time.Sleep(25 * time.Millisecond)
		}
		data, _ := os.ReadFile(log)
		t.Fatalf("runtime did not observe %q with rejected=%t:\n%s", label, rejected, data)
		return configInspectorState{}
	}
	acquireRecovery := func() *configEditRecovery {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			recovery, err := openConfigEditRecovery(journal, dir)
			if err == nil {
				return recovery
			}
			if !errors.Is(err, errConfigEditConflict) || !time.Now().Before(deadline) {
				t.Fatalf("acquiring cooperative recovery lock: %v", err)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	initial := waitFor("Original clock", false)
	recovery := acquireRecovery()
	defer recovery.close()
	write(clock, strings.Replace(originalClock, "Original", "Intermediate", 1))
	assertUnchanged := func() {
		t.Helper()
		until := time.Now().Add(850 * time.Millisecond)
		for time.Now().Before(until) {
			state, data := read()
			if state.RuntimeGeneration != initial.RuntimeGeneration || state.Revision != initial.Revision || !strings.Contains(data, "Original clock") {
				t.Fatal("a held coordination lock allowed an intermediate runtime")
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	assertUnchanged()
	finalClock := strings.Replace(originalClock, "Original", "Final", 1)
	write(clock, finalClock)
	write(root, strings.Replace(original, "center-vertically: false", "center-vertically: true", 1))
	assertUnchanged()
	recovery.close() // Releasing the lock does not write a configuration source.
	final := waitFor("Final clock", false)
	if final.RuntimeGeneration == initial.RuntimeGeneration || final.Revision == initial.Revision {
		t.Fatal("the complete image did not activate in a new generation")
	}
	recovery = acquireRecovery()
	defer recovery.close()
	write(clock, "- invalid: [\n")
	time.Sleep(850 * time.Millisecond)
	recovery.close()
	rejected := waitFor("Final clock", true)
	if rejected.RuntimeGeneration != final.RuntimeGeneration || rejected.Revision != final.Revision {
		t.Fatal("an invalid complete edit replaced the previous accepted generation")
	}
	write(clock, finalClock)
	if restored := waitFor("Final clock", false); restored.RuntimeGeneration != final.RuntimeGeneration {
		t.Fatal("restoring the accepted bytes created a duplicate generation")
	}
	recovery = acquireRecovery()
	defer recovery.close()
	write(clock, strings.Replace(finalClock, "Final", "Shutdown", 1))
	time.Sleep(850 * time.Millisecond)
	if err := child.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		waited = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown was blocked by a held external lock")
	}
}
