//go:build integration

package nsthread

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"testing"

	"github.com/vishvananda/netns"
)

// TestInIntegration runs code inside another namespace, returns
// fn's error untouched, and leaves the caller's namespace unchanged. Needs root.
func TestInIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	before, err := netns.Get()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = before.Close() }()

	const name = "heracles-it-nsthread"
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_ = netns.DeleteNamed(name)
	created, err := netns.NewNamed(name)
	if err != nil {
		t.Fatalf("create netns: %v", err)
	}
	defer func() { _ = netns.DeleteNamed(name) }()
	if err := netns.Set(before); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = created.Close() }()
	path := "/proc/self/fd/" + strconv.Itoa(int(created))

	// fn runs inside the created namespace
	var inside netns.NsHandle
	if err := In(t.Context(), path, func() error {
		h, err := netns.Get()
		inside = h
		return err
	}); err != nil {
		t.Fatalf("In: %v", err)
	}
	defer func() { _ = inside.Close() }()
	if !inside.Equal(created) {
		t.Fatal("fn did not run inside the created namespace")
	}

	// fn's error comes back alone when the restore succeeds
	want := errors.New("fn failed")
	if err := In(t.Context(), path, func() error { return want }); !errors.Is(err, want) || err.Error() != want.Error() {
		t.Fatalf("In = %v; want fn's error alone", err)
	}

	// the caller's namespace is unchanged
	after, err := netns.Get()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = after.Close() }()
	if !after.Equal(before) {
		t.Fatal("caller's namespace changed")
	}
}
