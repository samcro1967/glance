//go:build unix

package glance

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchDockerContainersFromSourceUnixSocketClosure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantError bool
	}{
		{"success", http.StatusOK, `[]`, false},
		{"http-failure", http.StatusServiceUnavailable, `{}`, true},
		{"invalid-json", http.StatusOK, `{`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "glance-docker-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Error(err)
				}
			})

			socket := filepath.Join(dir, "docker.sock")
			closed := make(chan struct{}, 8)

			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/containers/json" {
					t.Errorf("unexpected request path: %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))

			if err := server.Listener.Close(); err != nil {
				t.Fatal(err)
			}

			server.Listener, err = net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}

			server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					closed <- struct{}{}
				}
			}

			server.Start()
			defer server.Close()

			for i := range 3 {
				_, err := fetchDockerContainersFromSource(context.Background(), socket, false, nil)
				if (err != nil) != tc.wantError {
					t.Fatalf("request %d: unexpected error result: %v", i, err)
				}

				select {
				case <-closed:
				case <-time.After(2 * time.Second):
					t.Fatalf("request %d: Unix socket connection remained open", i)
				}
			}
		})
	}
}

func TestFetchDockerContainersFromSourceRemoteConnectionReuse(t *testing.T) {
	var connections atomic.Int32

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))

	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}

	server.Start()
	defer server.Close()

	for _, source := range []string{
		server.URL,
		"tcp://" + strings.TrimPrefix(server.URL, "http://"),
	} {
		for range 3 {
			containers, err := fetchDockerContainersFromSource(context.Background(), source, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(containers) != 0 {
				t.Fatal("unexpected containers")
			}
		}
	}

	if got := connections.Load(); got != 1 {
		t.Fatalf("remote requests opened %d connections, want one reused connection", got)
	}
}
