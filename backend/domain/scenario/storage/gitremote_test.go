package storage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRemoteBindingAndState checks a remote binding and its remote state
// round-trip, and a state recorded for another publication or instance
// reads as empty.
func TestRemoteBindingAndState(t *testing.T) {
	r, dir, b := linkedFixture(t)
	instance := b.Instance
	if b.Remote.IsSet() {
		t.Fatalf("local binding has a remote: %+v", b.Remote)
	}
	b.Remote = Remote{Provider: RemoteProvider, Base: RemoteRepository{ID: 5, Owner: "org", Name: "s"}}
	written, err := r.WriteBinding(t.Context(), "demo", b)
	if err != nil {
		t.Fatal(err)
	}
	if read, err := r.ReadBinding(t.Context(), "demo", instance); err != nil || read != written || read.Remote.HasPublication() {
		t.Fatalf("remote binding round trip = %+v, %v", read, err)
	}
	// A malformed remote makes the binding unreadable rather than half-used.
	data, _ := os.ReadFile(filepath.Join(dir, gitBindingRel))
	broken := strings.Replace(string(data), `"provider": "github.com"`, `"provider": "elsewhere.example"`, 1)
	writeFile(t, filepath.Join(dir, gitBindingRel), broken)
	if _, err := r.ReadBinding(t.Context(), "demo", instance); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("ReadBinding(bad provider) = %v, want ErrRecoveryNeeded", err)
	}
	writeFile(t, filepath.Join(dir, gitBindingRel), string(data))

	// Remote state: empty until written, scoped to instance and identity.
	remote := written.Remote
	if st, err := r.ReadRemoteState(t.Context(), "demo", instance, remote); err != nil || !st.VerifiedAt.IsZero() {
		t.Fatalf("initial remote state = %+v, %v", st, err)
	}
	when := time.Unix(1_700_000_000, 0).UTC()
	st := RemoteState{VerifiedAt: when, AttemptedAt: when, Failure: "unavailable"}
	if err := r.WriteRemoteState(t.Context(), "demo", instance, remote, st); err != nil {
		t.Fatal(err)
	}
	got, err := r.ReadRemoteState(t.Context(), "demo", instance, remote)
	if err != nil || !got.VerifiedAt.Equal(when) || got.Failure != "unavailable" {
		t.Fatalf("remote state = %+v, %v", got, err)
	}
	other := remote
	other.Publication = RemoteRepository{ID: 9, Owner: "me", Name: "s"}
	if got, _ := r.ReadRemoteState(t.Context(), "demo", instance, other); got.Failure != "" || !got.VerifiedAt.IsZero() {
		t.Fatalf("state of another publication was reused: %+v", got)
	}
	if got, _ := r.ReadRemoteState(t.Context(), "demo", "another-instance", remote); got.Failure != "" {
		t.Fatalf("state of another instance was reused: %+v", got)
	}
	// The record an uncertain push once left is ignored.
	path := filepath.Join(dir, gitRemoteStateRel)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(raw), "{", `{"pending_push": {"branch": "work"},`, 1))
	if got, err := r.ReadRemoteState(t.Context(), "demo", instance, remote); err != nil || !got.VerifiedAt.Equal(when) {
		t.Fatalf("remote state with an old record = %+v, %v", got, err)
	}
	writeFile(t, filepath.Join(dir, gitRemoteStateRel), "{")
	if _, err := r.ReadRemoteState(t.Context(), "demo", instance, remote); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("malformed remote state = %v", err)
	}
}

// TestIncomingDownloadsAreRemovedAtFirstAccess checks recovery removes marked
// downloads and keeps unmarked directories.
func TestIncomingDownloadsAreRemovedAtFirstAccess(t *testing.T) {
	r, dir, _ := linkedFixture(t)
	in, err := r.NewIncoming(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, in.PackPath(), "PACK")
	keep := filepath.Join(dir, gitIncomingRel, "not-ours")
	writeNested(t, filepath.Join(keep, "x"), "y")
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(in.PackPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a marked download survived recovery")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("an unmarked directory was removed: %v", err)
	}
	other, err := r.NewIncoming(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	other.Discard()
	if _, err := os.Stat(other.PackPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Discard left the download")
	}
	plain := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	writeNested(t, filepath.Join(plain.root, "solo", srcRel, "scenario.yaml"), "id: solo\nnodes: []\n")
	if _, err := plain.NewIncoming(t.Context(), "solo"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("NewIncoming(unlinked) = %v, want ErrNotLinked", err)
	}
}
