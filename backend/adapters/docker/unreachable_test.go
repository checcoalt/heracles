package docker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// clientAt returns a Client over the real SDK client of the daemon at host,
// which no test daemon needs to answer.
func clientAt(t *testing.T, host string) *Client {
	t.Helper()
	api, err := client.New(client.WithHost(host))
	if err != nil {
		t.Fatalf("client.New(%q): %v", host, err)
	}
	c := newClient(api, time.Second)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// deadSocket returns the path of a unix socket nobody listens on any more.
func deadSocket(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestDaemonUnreachable checks the errors the SDK really returns when the
// daemon cannot be reached are told apart from the ones of a daemon that
// answered, or that accepted the request and never answered.
func TestDaemonUnreachable(t *testing.T) {
	refused, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refusedAddr := refused.Addr().String()
	if err := refused.Close(); err != nil {
		t.Fatal(err)
	}
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"the daemon is unwell"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	hung := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-hung:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(silent.Close)
	t.Cleanup(func() { close(hung) })

	cases := []struct {
		name string
		host string
		want bool
	}{
		{"socket missing", "unix://" + filepath.Join(t.TempDir(), "absent.sock"), true},
		{"socket nobody listens on", "unix://" + deadSocket(t), true},
		{"tcp connection refused", "tcp://" + refusedAddr, true},
		{"daemon answers with an error", "tcp://" + strings.TrimPrefix(failing.URL, "http://"), false},
		{"daemon accepts and never answers", "tcp://" + strings.TrimPrefix(silent.URL, "http://"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			_, err := clientAt(t, c.host).HostInventory(ctx)
			if err == nil {
				t.Fatal("HostInventory succeeded without a daemon")
			}
			if got := DaemonUnreachable(err); got != c.want {
				t.Fatalf("DaemonUnreachable(%v) = %v, want %v", err, got, c.want)
			}
		})
	}
	if DaemonUnreachable(nil) || DaemonUnreachable(errors.New("no such container")) {
		t.Fatal("DaemonUnreachable holds for no error or for an unrelated one")
	}
}

// TestDaemonUnreachableSocketPermission checks a socket this process may
// not connect to is the daemon being unreachable.
func TestDaemonUnreachableSocketPermission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root connects to a socket of any mode")
	}
	path := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	_, _, err = clientAt(t, "unix://"+path).ServerInfo(context.Background())
	if !DaemonUnreachable(err) || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("ServerInfo = %v, want the daemon unreachable for a permission", err)
	}
}

// TestDaemonUnreachableThroughEveryManagerCall checks each call of the
// Docker Manager keeps the SDK's connection failure recognisable under its
// own wrapping.
func TestDaemonUnreachableThroughEveryManagerCall(t *testing.T) {
	c := clientAt(t, "unix://"+filepath.Join(t.TempDir(), "absent.sock"))
	ctx := context.Background()
	calls := map[string]func() error{
		"HostInventory": func() error { _, err := c.HostInventory(ctx); return err },
		"Prune":         func() error { _, err := c.Prune(ctx, KindImages); return err },
		"ServerInfo":    func() error { _, _, err := c.ServerInfo(ctx); return err },
		"containers":    func() error { return c.RemoveResource(ctx, KindContainers, "abc") },
		"images":        func() error { return c.RemoveResource(ctx, KindImages, "abc") },
		"volumes":       func() error { return c.RemoveResource(ctx, KindVolumes, "data") },
		"networks":      func() error { return c.RemoveResource(ctx, KindNetworks, "n1") },
	}
	for name, call := range calls {
		if err := call(); !DaemonUnreachable(err) {
			t.Errorf("%s without a daemon = %v, want it recognised as unreachable", name, err)
		}
	}
}

// TestNotFound checks only the daemon's not-found answer counts, through a
// call's wrapping.
func TestNotFound(t *testing.T) {
	if !NotFound(fmt.Errorf("inspect container c1: %w", cerrdefs.ErrNotFound)) {
		t.Error("a wrapped not-found error is not recognised")
	}
	if NotFound(nil) || NotFound(errors.New("boom")) {
		t.Error("NotFound accepts another error")
	}
}

// TestRefused checks the statuses the daemon answers for a resource in use,
// 409 for images and volumes and 403 for networks, are a refusal as the SDK
// reports them, and other failures are not.
func TestRefused(t *testing.T) {
	for status, want := range map[int]bool{
		http.StatusConflict: true, http.StatusForbidden: true, http.StatusNotFound: false, http.StatusInternalServerError: false,
	} {
		daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"message":"no"}`, status)
		}))
		_, err := clientAt(t, "tcp://"+strings.TrimPrefix(daemon.URL, "http://")).Prune(t.Context(), KindNetworks)
		daemon.Close()
		if err == nil || Refused(err) != want {
			t.Errorf("Refused(%v) = %v for status %d, want %v", err, Refused(err), status, want)
		}
	}
	if Refused(nil) {
		t.Error("Refused holds for no error")
	}
}
