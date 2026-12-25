package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/config"
)

// TestCheckArgs checks -h alone prints the usage, naming HERACLES_HOME, and
// that any other argument is a usageError, returned unprinted for finish to
// report once.
func TestCheckArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		help     bool
		wantOut  string
		wantFail string
	}{
		{name: "no argument"},
		{name: "help", args: []string{"-h"}, help: true, wantOut: "HERACLES_HOME"},
		{name: "stray positional", args: []string{"demo"}, wantFail: `unexpected argument "demo"`},
		{name: "configuration file", args: []string{"-config", "x.toml"}, wantFail: `unexpected argument "-config"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			help, err := checkArgs(c.args, &out)
			if help != c.help || !strings.Contains(out.String(), c.wantOut) || c.wantOut == "" && out.Len() != 0 {
				t.Fatalf("checkArgs = %v, printed %q", help, out.String())
			}
			if (err != nil) != (c.wantFail != "") || err != nil && (!errors.As(err, new(usageError)) || !strings.Contains(err.Error(), c.wantFail)) {
				t.Fatalf("checkArgs = %v, want a usage error %q", err, c.wantFail)
			}
		})
	}
}

// TestRunReportsAFailureOnce checks every failure before the control plane
// starts ends with exactly one [FAIL] line, whether a stage printed it or
// finish did, and exit code 2 for a refused command line, 1 otherwise.
func TestRunReportsAFailureOnce(t *testing.T) {
	t.Setenv("HERACLES_HOME", filepath.Join(t.TempDir(), "home"))
	t.Chdir(t.TempDir())
	cases := []struct {
		name     string
		args     []string
		wantCode int
		want     string
	}{
		{"stray positional", []string{"demo"}, 2, "  [FAIL] unexpected argument"},
		{"outside a checkout", nil, 1, "  [FAIL] load the shipped configuration: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			code := finish(&out, run(c.args, &out))
			if code != c.wantCode || strings.Count(out.String(), "[FAIL]") != 1 || !strings.Contains(out.String(), c.want) {
				t.Fatalf("exit %d, output %q; want %d and one [FAIL] line containing %q", code, out.String(), c.wantCode, c.want)
			}
		})
	}
}

// TestRunHelp checks -h prints the usage, no banner, and exits 0.
func TestRunHelp(t *testing.T) {
	var out bytes.Buffer
	if code := finish(&out, run([]string{"-h"}, &out)); code != 0 || out.String() != usage {
		t.Fatalf("exit %d, output %q; want 0 and the usage alone", code, out.String())
	}
}

// TestASecondStartTouchesNothing checks a second start on a home in use stops
// at once, naming the home, before it writes anything in it.
func TestASecondStartTouchesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERACLES_HOME", home)
	t.Chdir(filepath.Join("..", "..", ".."))
	lock, err := config.LockHome(home)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	var out bytes.Buffer
	if code := finish(&out, run(nil, &out)); code != 1 || !strings.Contains(out.String(), "  [FAIL] another Heracles is already running on this home: "+home) {
		t.Fatalf("exit %d, output %q; want 1 and the home named", code, out.String())
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 1 {
		t.Fatalf("the refused start left %v (%v), want only the lock", files, err)
	}
}

// TestPrepareConfig checks the stage: the home's config.toml loads over the
// checkout's with the .env beside it applied, and a malformed .env fails the
// stage with its line, printed once, and gives the home up.
func TestPrepareConfig(t *testing.T) {
	cases := []struct {
		name    string
		dotenv  string
		wantErr bool
		want    []string
	}{
		{name: "loads with its .env", dotenv: "HERACLES_T_PREPARE=from-dotenv\n", want: []string{"  > Loading configuration\n", "  [OK]   Configuration loaded from "}},
		{name: "malformed .env", dotenv: "not a pair\n", wantErr: true, want: []string{"  > Loading configuration\n", "  [FAIL] ", ".env:1: expected KEY=VALUE"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			unsetForTest(t, "HERACLES_T_PREPARE")
			t.Chdir(filepath.Join("..", "..", ".."))
			dir := t.TempDir()
			t.Setenv("HERACLES_HOME", dir)
			path := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(path, []byte("[logging]\nlevel = \"debug\"\n[paths]\nscenarios_dir = \""+dir+"/mine\"\nvm_dir = \""+dir+"/no/parent\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(c.dotenv), 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			lock, file, cfg, err := prepareConfig(&out)
			if c.wantErr != (err != nil) || !c.wantErr && (file.Path != path || cfg.Logging.Level != "debug" || cfg.Paths.NodeTypesDir != "nodes") {
				t.Fatalf("prepareConfig = %+v, %+v, %v", file, cfg, err)
			}
			for _, want := range c.want {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("output %q lacks %q", out.String(), want)
				}
			}
			if c.wantErr {
				if strings.Count(out.String(), "[FAIL]") != 1 || finish(io.Discard, err) != 1 {
					t.Fatalf("output %q: want one [FAIL] line, and finish to print nothing more", out.String())
				}
				lock, err := config.LockHome(dir)
				if err != nil {
					t.Fatalf("the failed start still holds the home: %v", err)
				}
				lock.Close()
				return
			}
			defer lock.Close()
			// A directory set by hand is made when its parent exists; the checks judge the other
			if _, err := os.Stat(filepath.Join(dir, "mine")); err != nil {
				t.Fatalf("scenarios_dir was not created: %v", err)
			}
			if !strings.Contains(out.String(), "[WARN] ") {
				t.Fatalf("output %q does not warn of the vm_dir that cannot be created", out.String())
			}
			if os.Getenv("HERACLES_T_PREPARE") != "from-dotenv" {
				t.Fatal("the .env was not applied")
			}
		})
	}
}

// TestCreateStorage checks a missing directory is created when its parent
// exists, one that is there is left alone, and each failure is returned while
// the others are still made.
func TestCreateStorage(t *testing.T) {
	root := t.TempDir()
	there, orphan, last := filepath.Join(root, "there"), filepath.Join(root, "no", "parent"), filepath.Join(root, "last")
	if err := os.Mkdir(there, 0o700); err != nil {
		t.Fatal(err)
	}
	err := createStorage(there, orphan, last)
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), orphan) {
		t.Errorf("createStorage = %v, want the directory without a parent named", err)
	}
	if info, err := os.Stat(last); err != nil || !info.IsDir() {
		t.Errorf("the directory after the failure was not created: %v", err)
	}
	if info, err := os.Stat(there); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("an existing directory changed: %v, %v", info, err)
	}
	if err := createStorage(there); err != nil {
		t.Errorf("createStorage(existing) = %v", err)
	}
}
