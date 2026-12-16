package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeDotEnv writes body to a .env file in a fresh directory and returns
// its path.
func writeDotEnv(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	return path
}

// unsetForTest unsets each key for the test, restoring it afterwards.
func unsetForTest(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
}

// TestLoadDotEnvSetsUnsetVariables checks comments and blank lines are
// skipped, an export prefix is dropped, one matching pair of quotes is
// stripped and an unmatched quote is kept.
func TestLoadDotEnvSetsUnsetVariables(t *testing.T) {
	keys := map[string]string{
		"HERACLES_T_PLAIN":  "abc123",
		"HERACLES_T_EXPORT": "one two",
		"HERACLES_T_SINGLE": "x",
		"HERACLES_T_OPEN":   `"open`,
		"HERACLES_T_EMPTY":  "",
	}
	unsetForTest(t, "HERACLES_T_PLAIN", "HERACLES_T_EXPORT", "HERACLES_T_SINGLE", "HERACLES_T_OPEN", "HERACLES_T_EMPTY")
	body := "# comment\n\nHERACLES_T_PLAIN=abc123\nexport HERACLES_T_EXPORT=\"one two\"\nHERACLES_T_SINGLE='x'\nHERACLES_T_OPEN=\"open\nHERACLES_T_EMPTY=\n"
	if err := loadDotEnv(writeDotEnv(t, body)); err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	for k, want := range keys {
		got, set := os.LookupEnv(k)
		if !set || got != want {
			t.Errorf("%s = %q (set %v), want %q", k, got, set, want)
		}
	}
}

// TestLoadDotEnvKeepsTheEnvironment checks a variable already set, even
// to the empty string, wins over the file.
func TestLoadDotEnvKeepsTheEnvironment(t *testing.T) {
	t.Setenv("HERACLES_T_SHELL", "from-shell")
	t.Setenv("HERACLES_T_BLANK", "")
	if err := loadDotEnv(writeDotEnv(t, "HERACLES_T_SHELL=from-file\nHERACLES_T_BLANK=from-file\n")); err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	if got := os.Getenv("HERACLES_T_SHELL"); got != "from-shell" {
		t.Errorf("HERACLES_T_SHELL = %q, want the shell value", got)
	}
	if got := os.Getenv("HERACLES_T_BLANK"); got != "" {
		t.Errorf("HERACLES_T_BLANK = %q, want the shell's empty value", got)
	}
}

// TestLoadDotEnvMissingFileIsNotAnError checks a host without a .env
// starts as before.
func TestLoadDotEnvMissingFileIsNotAnError(t *testing.T) {
	if err := loadDotEnv(filepath.Join(t.TempDir(), ".env")); err != nil {
		t.Fatalf("loadDotEnv = %v, want nil", err)
	}
}

// TestLoadDotEnvRejects checks every malformed file fails with its line
// number, and that the message never repeats the line, which may hold a
// secret.
func TestLoadDotEnvRejects(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"line without equals", "OK=1\nsk-secret-value\n", ":2: expected KEY=VALUE"},
		{"empty key", "=sk-secret-value\n", ":1: empty key"},
		{"export without key", "export =sk-secret-value\n", ":1: empty key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			unsetForTest(t, "OK")
			err := loadDotEnv(writeDotEnv(t, c.body))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("loadDotEnv = %v, want an error containing %q", err, c.want)
			}
			if strings.Contains(err.Error(), "sk-secret-value") {
				t.Fatalf("the error %q repeats the line", err)
			}
		})
	}
}

// TestLoadDotEnvReportsAReadError checks a path that cannot be read as a
// file is an error, not a missing file.
func TestLoadDotEnvReportsAReadError(t *testing.T) {
	if err := loadDotEnv(t.TempDir()); err == nil {
		t.Fatal("loadDotEnv(directory) = nil, want an error")
	}
}
