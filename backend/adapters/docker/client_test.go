package docker

import (
	"testing"
	"time"
)

// TestNewAndClose checks the client constructs from the environment without
// contacting the daemon and releases cleanly.
func TestNewAndClose(t *testing.T) {
	c, err := New(2 * time.Second)
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
}

// TestNewRejectsBadHost checks a malformed DOCKER_HOST is reported.
func TestNewRejectsBadHost(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://")
	if _, err := New(time.Second); err == nil {
		t.Fatal("New() with a malformed DOCKER_HOST = nil error")
	}
}
