package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseFlags checks the accepted combinations, and that every refused
// one returns a usageError without printing, for finish to report once.
func TestParseFlags(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		want    options
		wantErr string
	}{
		{name: "no flags", args: nil},
		{name: "explicit config", args: []string{"-config", "x.toml"}, want: options{configPath: "x.toml"}},
		{name: "stray positional", args: []string{"demo"}, wantErr: "usage: heracles"},
		{name: "unknown flag", args: []string{"-nope"}, wantErr: "flag provided but not defined: -nope (heracles -h lists the flags)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := parseFlags(c.args, &out)
			if c.wantErr == "" && (err != nil || got != c.want) {
				t.Fatalf("parseFlags = %+v, %v; want %+v", got, err, c.want)
			}
			if c.wantErr != "" && (!errors.As(err, new(usageError)) || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("parseFlags = %v, want a usage error containing %q", err, c.wantErr)
			}
			if out.Len() != 0 {
				t.Fatalf("parseFlags printed %q, want nothing", out.String())
			}
		})
	}
}

// TestParseFlagsHelp checks -h prints the usage line and every flag, and
// returns flag.ErrHelp.
func TestParseFlagsHelp(t *testing.T) {
	var out bytes.Buffer
	if _, err := parseFlags([]string{"-h"}, &out); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("parseFlags(-h) = %v, want flag.ErrHelp", err)
	}
	for _, want := range []string{"usage: heracles [-config path]", "-config string"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("usage %q lacks %q", out.String(), want)
		}
	}
}

// TestRunReportsAFailureOnce checks every failure before the control plane
// starts ends with exactly one [FAIL] line, whether a stage printed it or
// finish did, and exit code 2 for a refused command line, 1 otherwise.
func TestRunReportsAFailureOnce(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.toml")
	t.Chdir(filepath.Join("..", "..", ".."))
	cases := []struct {
		name     string
		args     []string
		wantCode int
		want     string
	}{
		{"stray positional", []string{"demo"}, 2, "  [FAIL] usage: heracles [-config path]\n"},
		{"unknown flag", []string{"-nope"}, 2, "  [FAIL] flag provided but not defined: -nope (heracles -h lists the flags)\n"},
		{"missing config", []string{"-config", missing}, 1, "  [FAIL] read config "},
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
	if code := finish(&out, run([]string{"-h"}, &out)); code != 0 || !strings.Contains(out.String(), "-config") || strings.Contains(out.String(), tagline) {
		t.Fatalf("exit %d, output %q; want 0 and the usage alone", code, out.String())
	}
}

// repoConfig returns the repository's config.toml.
func repoConfig(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "config.toml"))
	if err != nil {
		t.Fatalf("read repository config.toml: %v", err)
	}
	return data
}

// TestPrepareConfig checks the two stages: an explicit config loads with
// the .env next to it applied first, and a malformed .env fails the
// loading stage with its line, printed once.
func TestPrepareConfig(t *testing.T) {
	cases := []struct {
		name    string
		dotenv  string
		wantErr bool
		want    []string
	}{
		{name: "loads with its .env", dotenv: "HERACLES_T_PREPARE=from-dotenv\n", want: []string{"  > Preparing configuration\n", "  [OK]   Configuration file ", "  > Loading configuration\n", "  [OK]   Configuration loaded from "}},
		{name: "malformed .env", dotenv: "not a pair\n", wantErr: true, want: []string{"  > Loading configuration\n", "  [FAIL] ", ".env:1: expected KEY=VALUE"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			unsetForTest(t, "HERACLES_T_PREPARE")
			t.Chdir(filepath.Join("..", "..", ".."))
			dir := t.TempDir()
			path := filepath.Join(dir, "config.toml")
			// An older file: what it lacks comes from the checkout's
			if err := os.WriteFile(path, []byte("[logging]\nlevel = \"debug\"\n[paths]\nscenarios_dir = \""+dir+"/mine\"\nvm_dir = \""+dir+"/no/parent\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(c.dotenv), 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			cfg, got, err := prepareConfig(&out, options{configPath: path})
			if c.wantErr != (err != nil) || !c.wantErr && (cfg == nil || got != path || cfg.Logging.Level != "debug") {
				t.Fatalf("prepareConfig = %v, %q, %v", cfg != nil, got, err)
			}
			for _, want := range c.want {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("output %q lacks %q", out.String(), want)
				}
			}
			// A directory set by hand is made when its parent exists; the checks judge the other
			if _, err := os.Stat(filepath.Join(dir, "mine")); !c.wantErr && err != nil {
				t.Fatalf("scenarios_dir was not created: %v", err)
			}
			if !c.wantErr && !strings.Contains(out.String(), "[WARN] ") {
				t.Fatalf("output %q does not warn of the vm_dir that cannot be created", out.String())
			}
			if !c.wantErr && os.Getenv("HERACLES_T_PREPARE") != "from-dotenv" {
				t.Fatal("the .env was not applied")
			}
			if c.wantErr && (strings.Count(out.String(), "[FAIL]") != 1 || finish(io.Discard, err) != 1) {
				t.Fatalf("output %q: want one [FAIL] line, and finish to print nothing more", out.String())
			}
		})
	}
}

// TestResolveConfig checks which file is loaded and where the keys it lacks
// come from: an explicit file is used as is, over the checkout's
// configuration; without one the home's is, created on the first run, over
// the checkout's with the home's layout.
func TestResolveConfig(t *testing.T) {
	frameworkRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(frameworkRoot, "config.toml"), repoConfig(t), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "heracles-home")
	t.Setenv("HERACLES_HOME", home)

	explicit := filepath.Join(t.TempDir(), "mine.toml")
	got, defaults, err := resolveConfig(frameworkRoot, explicit)
	if err != nil || got != explicit || defaults.Paths.ScenariosDir != "scenarios" {
		t.Fatalf("resolveConfig(explicit) = %q, %+v, %v", got, defaults, err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("an explicit file touched the home (%v)", err)
	}
	if _, _, err := resolveConfig(t.TempDir(), explicit); err == nil || !strings.Contains(err.Error(), "framework config") {
		t.Fatalf("resolveConfig outside a checkout = %v, want the missing framework config named", err)
	}

	got, defaults, err = resolveConfig(frameworkRoot, "")
	if err != nil || got != filepath.Join(home, "config.toml") || defaults.Paths.ScenariosDir != filepath.Join(home, "scenarios") {
		t.Fatalf("resolveConfig() = %q, %+v, %v", got, defaults, err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatalf("the home's config.toml was not created: %v", err)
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
