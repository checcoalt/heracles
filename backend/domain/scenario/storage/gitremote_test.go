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
// round-trip, and that a malformed one is ErrRecoveryNeeded.
func TestRemoteBindingAndState(t *testing.T) {
	r, dir, b := linkedFixture(t)
	if b.Remote.IsSet() {
		t.Fatalf("local binding has a remote: %+v", b.Remote)
	}
	b.Remote = RemoteRepository{ID: 5, Owner: "org", Name: "s"}
	written, err := r.WriteBinding(t.Context(), "demo", b)
	if err != nil {
		t.Fatal(err)
	}
	if read, err := r.ReadBinding(t.Context(), "demo", b.Instance); err != nil || read != written {
		t.Fatalf("remote binding round trip = %+v, %v", read, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, gitBindingRel))
	writeFile(t, filepath.Join(dir, gitBindingRel), strings.Replace(string(data), `"owner": "org"`, `"owner": ""`, 1))
	if _, err := r.ReadBinding(t.Context(), "demo", b.Instance); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("ReadBinding(no owner) = %v, want ErrRecoveryNeeded", err)
	}

	// Without its remote the binding would read as a local link.
	b.Remote = RemoteRepository{}
	local, err := r.WriteBinding(t.Context(), "demo", b)
	if err != nil {
		t.Fatal(err)
	}
	if read, err := r.ReadBinding(t.Context(), "demo", b.Instance); err != nil || read != local {
		t.Fatalf("local binding round trip = %+v, %v", read, err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, gitBindingRel))
	for name, field := range map[string]string{
		"a remote of another shape": `"remote": {"provider": "github.com", "base": {"id": 5, "owner": "org", "name": "s"}}`,
		"an unknown field":          `"other": 1`,
	} {
		content := strings.Replace(string(data), "{", "{"+field+",", 1)
		writeFile(t, filepath.Join(dir, gitBindingRel), content)
		if got, err := r.ReadBinding(t.Context(), "demo", b.Instance); !errors.Is(err, ErrRecoveryNeeded) {
			t.Fatalf("%s: ReadBinding = %+v, %v, want ErrRecoveryNeeded", name, got, err)
		}
	}

	if st, err := r.ReadRemoteState(t.Context(), "demo"); err != nil || st != (RemoteState{}) {
		t.Fatalf("initial remote state = %+v, %v", st, err)
	}
	when := time.Unix(1_700_000_000, 0).UTC()
	if err := r.WriteRemoteState(t.Context(), "demo", RemoteState{VerifiedAt: when, FailedAt: when.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ReadRemoteState(t.Context(), "demo"); err != nil || !got.VerifiedAt.Equal(when) || !got.FailedAt.Equal(when.Add(time.Hour)) {
		t.Fatalf("remote state = %+v, %v", got, err)
	}
	writeFile(t, filepath.Join(dir, gitRemoteStateRel), "{")
	if _, err := r.ReadRemoteState(t.Context(), "demo"); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("malformed remote state = %v", err)
	}
	if _, err := r.ReadRemoteState(t.Context(), "ghost"); err == nil {
		t.Fatal("remote state of a missing scenario read")
	}
}

// TestInterruptedFetchesAreRemovedAtFirstAccess checks recovery removes the
// downloads of a fetch that was interrupted.
func TestInterruptedFetchesAreRemovedAtFirstAccess(t *testing.T) {
	r, _, _ := linkedFixture(t)
	pack, _, err := r.NewFetchPack(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, pack, "PACK")
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(pack)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the download survived recovery")
	}
	if _, _, err := r.NewFetchPack(t.Context(), "ghost"); err == nil {
		t.Fatal("fetch directory of a missing scenario created")
	}
}
