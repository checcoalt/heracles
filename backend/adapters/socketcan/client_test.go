package socketcan

import (
	"errors"
	"log/slog"
	"os"
	"testing"
)

// TestMain silences the default logger, which the relay tests' expected
// member failures would otherwise print.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	os.Exit(m.Run())
}

// missingNetns is a namespace path that never exists.
const missingNetns = "/run/netns/heracles-test-missing"

// TestClientMissingNamespace checks each Client method against a namespace
// that does not exist, which needs no privilege: creating an interface or
// opening a socket fails with os.ErrNotExist, removing one is a no-op.
func TestClientMissingNamespace(t *testing.T) {
	c := &Client{}
	if err := c.CreateInterface(t.Context(), missingNetns, "vcan0"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("CreateInterface = %v, want os.ErrNotExist", err)
	}
	if conn, err := c.OpenSocket(t.Context(), missingNetns, "vcan0"); !errors.Is(err, os.ErrNotExist) || conn != nil {
		t.Errorf("OpenSocket = %v, %v, want nil and os.ErrNotExist", conn, err)
	}
	if err := c.RemoveInterface(t.Context(), missingNetns, "vcan0"); err != nil {
		t.Errorf("RemoveInterface = %v, want nil for a namespace already gone", err)
	}
}
