package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"heracles/backend/config"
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
		{name: "migrate an explicit config", args: []string{"-config", "x.toml", "-migrate-config"}, want: options{configPath: "x.toml", migrate: true}},
		{name: "stray positional", args: []string{"demo"}, wantErr: "usage: heracles"},
		{name: "unknown flag", args: []string{"-nope"}, wantErr: "flag provided but not defined: -nope (heracles -h lists the flags)"},
		{name: "migrate without config", args: []string{"-migrate-config"}, wantErr: "-migrate-config applies to the file named by -config"},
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
	for _, want := range []string{"usage: heracles [-config path [-migrate-config]]", "-config string", "-migrate-config"} {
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
	cases := []struct {
		name     string
		args     []string
		wantCode int
		want     string
	}{
		{"stray positional", []string{"demo"}, 2, "  [FAIL] usage: heracles [-config path [-migrate-config]]\n"},
		{"unknown flag", []string{"-nope"}, 2, "  [FAIL] flag provided but not defined: -nope (heracles -h lists the flags)\n"},
		{"migrate without config", []string{"-migrate-config"}, 2, "  [FAIL] usage: heracles [-config path [-migrate-config]]: -migrate-config applies to the file named by -config\n"},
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
			dir := t.TempDir()
			path := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(path, repoConfig(t), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(c.dotenv), 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			cfg, got, err := prepareConfig(&out, options{configPath: path})
			if c.wantErr != (err != nil) || !c.wantErr && (cfg == nil || got != path) {
				t.Fatalf("prepareConfig = %v, %q, %v", cfg != nil, got, err)
			}
			for _, want := range c.want {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("output %q lacks %q", out.String(), want)
				}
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

// olderConfigText is the repository's config.toml without the two keys the
// editing-session protection introduced: the configuration a home written
// by an earlier version holds.
func olderConfigText(t *testing.T) []byte {
	t.Helper()
	text := regexp.MustCompile(`(?m)^editing_heartbeat\s*=.*\n`).ReplaceAllString(string(repoConfig(t)), "")
	text = regexp.MustCompile(`(?m)^\[editing\]\n(unreachable_after\s*=.*\n)?`).ReplaceAllString(text, "")
	if strings.Contains(text, "editing_heartbeat") || strings.Contains(text, "unreachable_after") {
		t.Fatal("the editing keys were not stripped from the repository config.toml")
	}
	return []byte(text)
}

// TestResolveConfigPathExplicitFlag checks an explicit -config value is used
// verbatim, bypassing $HERACLES_HOME entirely -- today's strict single-file
// behaviour, still available as an escape hatch.
func TestResolveConfigPathExplicitFlag(t *testing.T) {
	t.Setenv("HERACLES_HOME", filepath.Join(t.TempDir(), "unused"))
	got, migration, err := resolveConfigPath(t.TempDir(), "explicit-config.toml", false)
	if err != nil {
		t.Fatalf("resolveConfigPath() error = %v", err)
	}
	if got != "explicit-config.toml" || migration.Applied() {
		t.Fatalf("resolveConfigPath() = %q, %+v, want the flag value verbatim and no migration", got, migration)
	}
}

// TestResolveConfigPathMigratesAnOlderHome: a home whose config.toml predates
// the editing keys is brought up to date on the way in, from this
// checkout's config.toml, with the previous file kept, and then loads.
func TestResolveConfigPathMigratesAnOlderHome(t *testing.T) {
	frameworkRoot := t.TempDir()
	canonical := repoConfig(t)
	if err := os.WriteFile(filepath.Join(frameworkRoot, "config.toml"), canonical, 0o644); err != nil {
		t.Fatalf("seed framework config.toml: %v", err)
	}
	home := filepath.Join(t.TempDir(), "heracles-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	older := olderConfigText(t)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), older, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERACLES_HOME", home)

	got, migration, err := resolveConfigPath(frameworkRoot, "", false)
	if err != nil {
		t.Fatalf("resolveConfigPath() error = %v", err)
	}
	if got != filepath.Join(home, "config.toml") || !migration.Applied() || len(migration.Added) != 2 {
		t.Fatalf("resolveConfigPath() = %q, %+v; want the home config migrated with two keys", got, migration)
	}
	if _, err := config.Load(got); err != nil {
		t.Fatalf("the migrated home config does not load: %v", err)
	}
	kept, err := os.ReadFile(migration.Backup)
	if err != nil || string(kept) != string(older) {
		t.Fatalf("backup %q = %v, %v; want the previous file as it was", migration.Backup, err == nil, err)
	}
	if !strings.Contains(migrationMessage(migration), "ui.editing_heartbeat") || !strings.Contains(migrationMessage(migration), migration.Backup) {
		t.Fatalf("message = %q", migrationMessage(migration))
	}
	// Starting again finds nothing to do.
	if _, again, err := resolveConfigPath(frameworkRoot, "", false); err != nil || again.Applied() {
		t.Fatalf("second resolveConfigPath() = %+v, %v; want no migration", again, err)
	}
}

// TestResolveConfigPathNeverRewritesAnExplicitFile: a file named by -config
// is loaded as it is; when it lacks the keys, the load failure names them
// and the explicit way to add them, and only -migrate-config rewrites it.
func TestResolveConfigPathNeverRewritesAnExplicitFile(t *testing.T) {
	frameworkRoot := t.TempDir()
	canonical := repoConfig(t)
	if err := os.WriteFile(filepath.Join(frameworkRoot, "config.toml"), canonical, 0o644); err != nil {
		t.Fatalf("seed framework config.toml: %v", err)
	}
	path := filepath.Join(t.TempDir(), "mine.toml")
	older := olderConfigText(t)
	if err := os.WriteFile(path, older, 0o600); err != nil {
		t.Fatal(err)
	}

	got, migration, err := resolveConfigPath(frameworkRoot, path, false)
	if err != nil || got != path || migration.Applied() {
		t.Fatalf("resolveConfigPath(explicit) = %q, %+v, %v", got, migration, err)
	}
	if now, _ := os.ReadFile(path); string(now) != string(older) {
		t.Fatal("an explicit file was rewritten without -migrate-config")
	}
	_, loadErr := config.Load(path)
	if loadErr == nil {
		t.Fatal("an older config loaded without the keys")
	}
	explained := explainMissingKeys(path, filepath.Join(frameworkRoot, "config.toml"), loadErr)
	for _, want := range []string{"ui.editing_heartbeat", "editing.unreachable_after", "-migrate-config", path} {
		if !strings.Contains(explained.Error(), want) {
			t.Fatalf("explanation %q lacks %q", explained, want)
		}
	}
	if !errors.Is(explained, loadErr) {
		t.Fatal("the explanation hides the load error")
	}
	// Any other failure is passed through as it is.
	other := errors.New("boom")
	if got := explainMissingKeys(filepath.Join(t.TempDir(), "absent.toml"), filepath.Join(frameworkRoot, "config.toml"), other); !errors.Is(got, other) || got.Error() != other.Error() {
		t.Fatalf("a load error of a missing file was rewritten: %v", got)
	}

	got, migration, err = resolveConfigPath(frameworkRoot, path, true)
	if err != nil || got != path || !migration.Applied() {
		t.Fatalf("resolveConfigPath(explicit, migrate) = %q, %+v, %v", got, migration, err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("the migrated explicit config does not load: %v", err)
	}
}

// TestResolveConfigPathDefaultsUnderHeraclesHome checks that with no -config
// flag, resolveConfigPath bootstraps $HERACLES_HOME from the current directory's
// own config.toml and returns the home config's path.
func TestResolveConfigPathDefaultsUnderHeraclesHome(t *testing.T) {
	canonical := repoConfig(t)
	frameworkRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(frameworkRoot, "config.toml"), canonical, 0o644); err != nil {
		t.Fatalf("seed framework config.toml: %v", err)
	}
	home := filepath.Join(t.TempDir(), "heracles-home")
	t.Setenv("HERACLES_HOME", home)

	got, migration, err := resolveConfigPath(frameworkRoot, "", false)
	if err != nil {
		t.Fatalf("resolveConfigPath() error = %v", err)
	}
	want := filepath.Join(home, "config.toml")
	if got != want || migration.Applied() {
		t.Fatalf("resolveConfigPath() = %q, %+v, want %q and no migration of a fresh home", got, migration, want)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatalf("bootstrapped config.toml missing: %v", err)
	}
}

// TestMigrationMessageNamesAddedAndReplacedKeys checks the startup line
// lists both kinds of change and the backup.
func TestMigrationMessageNamesAddedAndReplacedKeys(t *testing.T) {
	m := config.Migration{
		Path:     "/srv/heracles/config.toml",
		Added:    []string{`github.app_slug = "example-app"`},
		Replaced: []string{`github.client_id = "Iv23liExample"`, "github.enabled = true"},
		Backup:   "/srv/heracles/config.toml.bak-1",
	}
	want := `Configuration /srv/heracles/config.toml updated: added github.app_slug = "example-app"; rewrote github.client_id = "Iv23liExample", github.enabled = true from this checkout's config.toml; the previous file is kept at /srv/heracles/config.toml.bak-1`
	if got := migrationMessage(m); got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}
