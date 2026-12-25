package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestLockHome checks a home has one holder at a time, whom the refusal of
// another names, and is free again once the holder closes.
func TestLockHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "new", "home")
	first, err := LockHome(home)
	if err != nil {
		t.Fatalf("LockHome: %v", err)
	}
	if err := first.Announce("http://127.0.0.1:8080"); err != nil {
		t.Fatalf("Announce: %v", err)
	}
	if _, err := LockHome(home); !errors.Is(err, ErrHomeInUse) || !strings.Contains(err.Error(), home) {
		t.Fatalf("LockHome of a held home = %v, want ErrHomeInUse naming %s", err, home)
	}
	if data, err := os.ReadFile(filepath.Join(home, lockFile)); err != nil || string(data) != "http://127.0.0.1:8080\n" {
		t.Fatalf("lock file = %q, %v; want the holder's address, a refused start leaving it", data, err)
	}
	first.Close()
	second, err := LockHome(home)
	if err != nil {
		t.Fatalf("LockHome after Close: %v", err)
	}
	defer second.Close()
	if data, err := os.ReadFile(filepath.Join(home, lockFile)); err != nil || len(data) != 0 {
		t.Fatalf("lock file of a new holder = %q, %v; want it empty until it answers", data, err)
	}
}

// TestLockHomeIsFreeAfterAKill checks the lock of a killed process leaves with
// it: the file it leaves blocks no start.
func TestLockHomeIsFreeAfterAKill(t *testing.T) {
	if home := os.Getenv("HERACLES_TEST_LOCK"); home != "" {
		lock, err := LockHome(home)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		_, _ = os.Stdout.WriteString("held\n")
		select {}
	}
	home := t.TempDir()
	holder := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLockHomeIsFreeAfterAKill$")
	holder.Env = append(os.Environ(), "HERACLES_TEST_LOCK="+home)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Read(make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	if _, err := LockHome(home); !errors.Is(err, ErrHomeInUse) {
		t.Fatalf("LockHome beside another process = %v, want ErrHomeInUse", err)
	}
	_ = holder.Process.Kill()
	_ = holder.Wait()
	lock, err := LockHome(home)
	if err != nil {
		t.Fatalf("LockHome after a kill: %v", err)
	}
	lock.Close()
}

// TestLockHomeNamesTheOwnerOfAnUnusableFile checks a lock file this user cannot
// open, as one left by a run with sudo, says who must own it and how.
func TestLockHomeNamesTheOwnerOfAnUnusableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every file")
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, lockFile), nil, 0o000); err != nil {
		t.Fatal(err)
	}
	_, err := LockHome(home)
	want := fmt.Sprintf("sudo chown -R %d %s", os.Getuid(), home)
	if err == nil || errors.Is(err, ErrHomeInUse) || !strings.Contains(err.Error(), want) {
		t.Fatalf("LockHome = %v, want the remedy %q", err, want)
	}
}

// TestLockHomeFailures checks a home that cannot be created is an error of its
// own.
func TestLockHomeFailures(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LockHome(filepath.Join(file, "home")); err == nil || errors.Is(err, ErrHomeInUse) {
		t.Fatalf("LockHome under a file = %v, want a creation error", err)
	}
}
