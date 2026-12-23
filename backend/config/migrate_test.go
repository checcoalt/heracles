package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

// repoConfig returns the repository's own config.toml, the canonical file a
// migration takes its values from.
func repoConfig(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "config.toml"))
	if err != nil {
		t.Fatalf("read repository config.toml: %v", err)
	}
	return data
}

// canonicalLine returns the "key = value" line of key in data, as written.
func canonicalLine(t *testing.T, data []byte, key string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `\s*=.*$`).Find(data)
	if m == nil {
		t.Fatalf("the repository config.toml has no %s line", key)
	}
	return string(m)
}

// foreign is what an unmodelled tool may leave in a personal config.toml: a
// key inside a modelled table and a whole table of its own, both of which a
// migration must carry through untouched.
const foreign = "\n[foreign_tool]\nflag = true\nnotes = \"kept as it was\"\n"

// olderConfig writes a configuration from before the editing keys to a temp
// directory: the canonical text with the heartbeat line and the editing
// table removed as asked (dropHeartbeat, dropEditing), an extra unmodelled
// key in [ui], and an unmodelled table at the end. It returns the paths of
// the file and of the canonical config.toml it was derived from, and the
// text written.
func olderConfig(t *testing.T, dropHeartbeat, dropEditing bool) (path, canonical string, text []byte) {
	t.Helper()
	dir := t.TempDir()
	canonical = filepath.Join(dir, "canonical.toml")
	repo := repoConfig(t)
	if err := os.WriteFile(canonical, repo, 0o644); err != nil {
		t.Fatal(err)
	}
	s := string(repo)
	if dropHeartbeat {
		s = regexp.MustCompile(`(?m)^editing_heartbeat\s*=.*\n`).ReplaceAllString(s, "")
	}
	if dropEditing {
		s = regexp.MustCompile(`(?m)^\[editing\]\n(unreachable_after\s*=.*\n)?`).ReplaceAllString(s, "")
	}
	s = strings.Replace(s, "[ui]\n", "[ui]\nexperimental_toggle = 7\n", 1)
	s += foreign
	path = filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, canonical, []byte(s)
}

// setKey replaces the value of key in text with value, keeping the rest.
func setKey(t *testing.T, text []byte, key, value string) []byte {
	t.Helper()
	re := regexp.MustCompile(`(?m)^(` + regexp.QuoteMeta(key) + `\s*=\s*).*$`)
	if !re.Match(text) {
		t.Fatalf("no %s line to set", key)
	}
	return re.ReplaceAll(text, []byte("${1}"+value))
}

// backupsOf lists the backups kept next to path.
func backupsOf(t *testing.T, path string) []string {
	t.Helper()
	backups, err := filepath.Glob(path + ".bak-*")
	if err != nil {
		t.Fatal(err)
	}
	return backups
}

// requireUntouched asserts path still holds text and has no backup: a
// migration that did not happen left nothing behind.
func requireUntouched(t *testing.T, path string, text []byte) {
	t.Helper()
	now, err := os.ReadFile(path)
	if err != nil || string(now) != string(text) {
		t.Fatalf("the file changed (%v)", err)
	}
	if backups := backupsOf(t, path); len(backups) != 0 {
		t.Fatalf("backups left behind: %v", backups)
	}
	if stray, _ := filepath.Glob(path + ".*-*"); len(stray) != 0 {
		t.Fatalf("temporary files left behind: %v", stray)
	}
}

// TestMigrateAddsTheMissingKeysFromTheCanonicalConfig checks Migrate adds the missing keys with their canonical values.
func TestMigrateAddsTheMissingKeysFromTheCanonicalConfig(t *testing.T) {
	path, canonical, older := olderConfig(t, true, true)
	repo := repoConfig(t)
	heartbeat := canonicalLine(t, repo, "editing_heartbeat")
	unreachable := canonicalLine(t, repo, "unreachable_after")

	m, err := Migrate(path, canonical)
	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if !m.Applied() || m.Path != path || len(m.Added) != 2 || m.Added[0] != "ui."+heartbeat || m.Added[1] != "editing."+unreachable {
		t.Fatalf("Migrate() = %+v", m)
	}
	migrated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(migrated)
	// The heartbeat sits inside the [ui] table, after its last key; the
	// editing table was appended; nothing else moved: taking the two
	// additions out gives the older file back, unmodelled parts included.
	ui := strings.Index(text, "[ui]\n")
	next := strings.Index(text[ui+5:], "\n[")
	if ui < 0 || next < 0 || !strings.Contains(text[ui:ui+5+next], "\n"+heartbeat+"\n") {
		t.Fatalf("the heartbeat is not inside the [ui] table:\n%s", text)
	}
	if !strings.HasSuffix(text, "\n[editing]\n"+unreachable+"\n") {
		t.Fatalf("the editing table was not appended:\n%s", text[len(text)-200:])
	}
	stripped := strings.Replace(text, "\n"+heartbeat+"\n", "\n", 1)
	stripped = strings.TrimSuffix(stripped, "\n[editing]\n"+unreachable+"\n")
	if stripped != string(older) {
		t.Fatalf("the migration changed more than the two keys:\n%s", stripped)
	}
	kept, err := os.ReadFile(m.Backup)
	if err != nil || string(kept) != string(older) {
		t.Fatalf("backup %q = %v, %v; want the original byte for byte", m.Backup, err == nil, err)
	}
	if filepath.Dir(m.Backup) != filepath.Dir(path) || !strings.HasPrefix(filepath.Base(m.Backup), "config.toml.bak-") {
		t.Fatalf("backup at %q", m.Backup)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("the migrated config does not load: %v", err)
	}
	want, err := Parse(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.EditingHeartbeat != want.UI.EditingHeartbeat || cfg.Editing.UnreachableAfter != want.Editing.UnreachableAfter {
		t.Fatalf("migrated timings = %v/%v, want the canonical %v/%v", cfg.UI.EditingHeartbeat, cfg.Editing.UnreachableAfter, want.UI.EditingHeartbeat, want.Editing.UnreachableAfter)
	}
	var raw map[string]any
	if _, err := toml.Decode(text, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["foreign_tool"].(map[string]any)["notes"] != "kept as it was" || raw["ui"].(map[string]any)["experimental_toggle"] != int64(7) {
		t.Fatalf("unmodelled settings were lost: %+v", raw["foreign_tool"])
	}
	mode, err := os.Stat(path)
	if err != nil || mode.Mode().Perm() != 0o600 {
		t.Fatalf("the migrated file's mode = %v, %v; want the original 0600", mode.Mode(), err)
	}
}

// TestMigrateAddsOnlyWhatIsMissing checks Migrate adds only the keys that are missing.
func TestMigrateAddsOnlyWhatIsMissing(t *testing.T) {
	t.Run("the editing table, keeping a custom heartbeat", func(t *testing.T) {
		path, canonical, older := olderConfig(t, false, true)
		older = setKey(t, older, "editing_heartbeat", `"20s"`)
		if err := os.WriteFile(path, older, 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := Migrate(path, canonical)
		if err != nil || len(m.Added) != 1 || !strings.HasPrefix(m.Added[0], "editing.unreachable_after") {
			t.Fatalf("Migrate() = %+v, %v", m, err)
		}
		cfg, err := Load(path)
		if err != nil || cfg.UI.EditingHeartbeat.String() != "20s" {
			t.Fatalf("the custom heartbeat was not kept: %v, %v", cfg, err)
		}
		migrated, _ := os.ReadFile(path)
		if strings.Count(string(migrated), "editing_heartbeat") != 1 {
			t.Fatal("the heartbeat was duplicated")
		}
	})
	t.Run("the heartbeat, keeping a custom unreachable_after", func(t *testing.T) {
		path, canonical, older := olderConfig(t, true, false)
		older = setKey(t, older, "unreachable_after", `"90s"`)
		if err := os.WriteFile(path, older, 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := Migrate(path, canonical)
		if err != nil || len(m.Added) != 1 || !strings.HasPrefix(m.Added[0], "ui.editing_heartbeat") {
			t.Fatalf("Migrate() = %+v, %v", m, err)
		}
		cfg, err := Load(path)
		if err != nil || cfg.Editing.UnreachableAfter.String() != "1m30s" {
			t.Fatalf("the custom unreachable_after was not kept: %v, %v", cfg, err)
		}
	})
}

// TestMigrateLeavesAnUpdatedConfigAloneAndIsIdempotent checks a complete configuration is left alone and a second run is a no-op.
func TestMigrateLeavesAnUpdatedConfigAloneAndIsIdempotent(t *testing.T) {
	path, canonical, text := olderConfig(t, false, false)
	text = setKey(t, text, "editing_heartbeat", `"20s"`)
	text = setKey(t, text, "unreachable_after", `"90s"`)
	if err := os.WriteFile(path, text, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Migrate(path, canonical)
	if err != nil || m.Applied() || m.Backup != "" {
		t.Fatalf("Migrate() of an updated config = %+v, %v", m, err)
	}
	requireUntouched(t, path, text)

	// An older file is migrated once; the second run finds nothing to do and
	// keeps no second backup.
	path, canonical, _ = olderConfig(t, true, true)
	first, err := Migrate(path, canonical)
	if err != nil || !first.Applied() {
		t.Fatalf("first Migrate() = %+v, %v", first, err)
	}
	after, _ := os.ReadFile(path)
	second, err := Migrate(path, canonical)
	if err != nil || second.Applied() || second.Backup != "" {
		t.Fatalf("second Migrate() = %+v, %v", second, err)
	}
	again, _ := os.ReadFile(path)
	if string(again) != string(after) {
		t.Fatal("the second run rewrote the file")
	}
	if backups := backupsOf(t, path); len(backups) != 1 || backups[0] != first.Backup {
		t.Fatalf("backups after two runs = %v", backups)
	}
}

// canonicalClientID is the github.client_id of the repository config.toml.
func canonicalClientID(t *testing.T) string {
	t.Helper()
	cfg, err := Parse(repoConfig(t))
	if err != nil || cfg.GitHub.ClientID == "" {
		t.Fatalf("the repository config.toml names no GitHub App (%v)", err)
	}
	return cfg.GitHub.ClientID
}

// withGitHubApp returns text with the [github] table disabled and naming
// clientID instead of the canonical enabled App.
func withGitHubApp(t *testing.T, text []byte, clientID string) []byte {
	t.Helper()
	githubApp := fmt.Sprintf("[github]\nenabled = true\nclient_id = %q\n", canonicalClientID(t))
	if !strings.Contains(string(text), githubApp) {
		t.Fatal("the [github] table does not open with the canonical enabled App")
	}
	return []byte(strings.Replace(string(text), githubApp, fmt.Sprintf("[github]\nenabled = false\nclient_id = %q\n", clientID), 1))
}

// TestMigrateAdoptsTheDefaultAppWhenNoneIsConfigured checks an empty github.client_id takes the canonical App.
func TestMigrateAdoptsTheDefaultAppWhenNoneIsConfigured(t *testing.T) {
	path, canonical, text := olderConfig(t, false, false)
	// A home created before the framework shipped its App's client ID.
	older := withGitHubApp(t, text, "")
	if err := os.WriteFile(path, older, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Migrate(path, canonical)
	if err != nil || !m.Applied() || len(m.Added) != 0 || m.Backup == "" {
		t.Fatalf("Migrate() = %+v, %v", m, err)
	}
	want := []string{fmt.Sprintf("github.client_id = %q", canonicalClientID(t)), "github.enabled = true"}
	if !reflect.DeepEqual(m.Replaced, want) {
		t.Fatalf("Replaced = %v, want %v", m.Replaced, want)
	}
	// Only the two lines changed: every other line and value stays.
	migrated, err := os.ReadFile(path)
	if err != nil || string(migrated) != string(text) {
		t.Fatalf("migrated file differs from the original beyond the App keys (%v)", err)
	}
	cfg, err := Load(path)
	if err != nil || !cfg.GitHub.Enabled || cfg.GitHub.ClientID != canonicalClientID(t) {
		t.Fatalf("Load() after the migration = %+v, %v", cfg.GitHub, err)
	}
	if again, err := Migrate(path, canonical); err != nil || again.Applied() {
		t.Fatalf("second Migrate() = %+v, %v", again, err)
	}
}

// TestMigrateKeepsAConfiguredOrAbsentApp checks a configured or absent client ID is kept.
func TestMigrateKeepsAConfiguredOrAbsentApp(t *testing.T) {
	// An App the user named stays, and so does turning the integration off.
	path, canonical, text := olderConfig(t, false, false)
	own := withGitHubApp(t, text, "Iv1.exampleOtherApp")
	if err := os.WriteFile(path, own, 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := Migrate(path, canonical); err != nil || m.Applied() {
		t.Fatalf("Migrate() of a configured App = %+v, %v", m, err)
	}
	requireUntouched(t, path, own)

	// A framework that ships no App has none to adopt.
	path, canonical, text = olderConfig(t, false, false)
	if err := os.WriteFile(canonical, withGitHubApp(t, repoConfig(t), ""), 0o644); err != nil {
		t.Fatal(err)
	}
	none := withGitHubApp(t, text, "")
	if err := os.WriteFile(path, none, 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := Migrate(path, canonical); err != nil || m.Applied() {
		t.Fatalf("Migrate() without a framework App = %+v, %v", m, err)
	}
	requireUntouched(t, path, none)
}

// olderOpenPLCConfig writes a home configuration from before the
// framework built the openplc-runner image: openplc_image names image and
// neither openplc_context nor openplc_dockerfile exists.
func olderOpenPLCConfig(t *testing.T, image string) (path, canonical string) {
	t.Helper()
	path, canonical, text := olderConfig(t, false, false)
	s := string(setKey(t, text, "openplc_image", strconv.Quote(image)))
	for _, key := range []string{"openplc_context", "openplc_dockerfile"} {
		line := canonicalLine(t, text, key)
		if !strings.Contains(s, line+"\n") {
			t.Fatalf("fixture has no %s line", key)
		}
		s = strings.Replace(s, line+"\n", "", 1)
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, canonical
}

// TestMigrateAdoptsTheBuiltOpenPLCImageOverTheUpstreamOne checks the upstream OpenPLC image is replaced by the built one.
func TestMigrateAdoptsTheBuiltOpenPLCImageOverTheUpstreamOne(t *testing.T) {
	path, canonical := olderOpenPLCConfig(t, "ghcr.io/autonomy-logic/openplc-runtime:latest")
	m, err := Migrate(path, canonical)
	if err != nil || !m.Applied() {
		t.Fatalf("Migrate() = %+v, %v", m, err)
	}
	if want := []string{`deployment.openplc_image = "heracles/openplc-runner:latest"`}; !reflect.DeepEqual(m.Replaced, want) {
		t.Fatalf("Replaced = %v, want %v", m.Replaced, want)
	}
	want := []string{`deployment.openplc_context = "runners"`, `deployment.openplc_dockerfile = "openplc-runner/Dockerfile"`}
	if !reflect.DeepEqual(m.Added, want) {
		t.Fatalf("Added = %v, want %v", m.Added, want)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Deployment.OpenPLCImage != "heracles/openplc-runner:latest" || cfg.Deployment.OpenPLCContext != "runners" {
		t.Fatalf("Load() after the migration = %+v, %v", cfg.Deployment, err)
	}
	if again, err := Migrate(path, canonical); err != nil || again.Applied() {
		t.Fatalf("second Migrate() = %+v, %v", again, err)
	}
}

// TestMigrateKeepsAnOpenPLCImageOfTheUsersOwn checks an OpenPLC image of the user's own is kept.
func TestMigrateKeepsAnOpenPLCImageOfTheUsersOwn(t *testing.T) {
	path, canonical := olderOpenPLCConfig(t, "registry.example/openplc-runner:pinned")
	m, err := Migrate(path, canonical)
	if err != nil || len(m.Replaced) != 0 || len(m.Added) != 2 {
		t.Fatalf("Migrate() = %+v, %v; want only the two missing keys added", m, err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Deployment.OpenPLCImage != "registry.example/openplc-runner:pinned" {
		t.Fatalf("Load() after the migration = %+v, %v", cfg.Deployment, err)
	}
}

// TestMigrateRefusesAMalformedDocument checks Migrate refuses a document that is not TOML, writing nothing.
func TestMigrateRefusesAMalformedDocument(t *testing.T) {
	path, canonical, text := olderConfig(t, true, true)
	text = append(text, []byte("\n[broken\n")...)
	if err := os.WriteFile(path, text, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Migrate(path, canonical)
	if err == nil || !strings.Contains(err.Error(), "parse config") || !strings.Contains(err.Error(), path) {
		t.Fatalf("Migrate() of a malformed document = %v", err)
	}
	requireUntouched(t, path, text)
	if _, err := MissingKeys(text, canonical); err == nil {
		t.Fatal("MissingKeys accepted a malformed document")
	}
}

// TestMigrateNeverCorrectsAnExplicitInvalidValue checks an invalid value already present is reported, never replaced.
func TestMigrateNeverCorrectsAnExplicitInvalidValue(t *testing.T) {
	t.Run("zero duration present", func(t *testing.T) {
		path, canonical, text := olderConfig(t, true, false)
		text = setKey(t, text, "unreachable_after", `"0s"`)
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Migrate(path, canonical)
		if err == nil || !strings.Contains(err.Error(), "editing.unreachable_after must be positive") || !strings.Contains(err.Error(), path) {
			t.Fatalf("Migrate() with a zero duration = %v", err)
		}
		requireUntouched(t, path, text)
	})
	t.Run("negative duration present", func(t *testing.T) {
		path, canonical, text := olderConfig(t, true, false)
		text = setKey(t, text, "unreachable_after", `"-5s"`)
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Migrate(path, canonical)
		if err == nil || !strings.Contains(err.Error(), "must be positive") {
			t.Fatalf("Migrate() with a negative duration = %v", err)
		}
		requireUntouched(t, path, text)
	})
	t.Run("malformed duration present", func(t *testing.T) {
		path, canonical, text := olderConfig(t, false, true)
		text = setKey(t, text, "editing_heartbeat", `"soon"`)
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Migrate(path, canonical)
		if err == nil || !strings.Contains(err.Error(), "parse config") || !strings.Contains(err.Error(), "nothing was changed") {
			t.Fatalf("Migrate() with a malformed duration = %v", err)
		}
		requireUntouched(t, path, text)
	})
	t.Run("both present and invalid is not a migration", func(t *testing.T) {
		path, canonical, text := olderConfig(t, false, false)
		text = setKey(t, text, "unreachable_after", `"0s"`)
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := Migrate(path, canonical)
		if err != nil || m.Applied() {
			t.Fatalf("Migrate() with every key present = %+v, %v; want nothing to do", m, err)
		}
		requireUntouched(t, path, text)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "must be positive") {
			t.Fatalf("Load() of the invalid config = %v", err)
		}
	})
}

// TestMigrateRefusesACustomValueTheCanonicalAdditionCannotMatch checks an addition inconsistent with a user value refuses the migration.
func TestMigrateRefusesACustomValueTheCanonicalAdditionCannotMatch(t *testing.T) {
	path, canonical, text := olderConfig(t, false, true)
	text = setKey(t, text, "editing_heartbeat", `"2m"`)
	if err := os.WriteFile(path, text, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Migrate(path, canonical)
	if err == nil {
		t.Fatal("Migrate() accepted an unreachable_after shorter than the custom heartbeat")
	}
	for _, want := range []string{path, "editing.unreachable_after", "must be longer than ui.editing_heartbeat", "nothing was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q lacks %q", err, want)
		}
	}
	requireUntouched(t, path, text)
}

// TestMigrateFailsWithoutWritingWhenTheBackupCannotBeKept checks a backup that cannot be written stops the migration.
func TestMigrateFailsWithoutWritingWhenTheBackupCannotBeKept(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	path, canonical, text := olderConfig(t, true, true)
	dir := filepath.Dir(path)
	// The lock is a stable sidecar, already present on a subsequent startup.
	lock, err := lockConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	_, err = Migrate(path, canonical)
	if err == nil || !strings.Contains(err.Error(), "keep a backup") {
		t.Fatalf("Migrate() in a read-only directory = %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	requireUntouched(t, path, text)
}

// TestReplaceFileRefusesAConcurrentChange checks replaceFile refuses a file changed since it was read.
func TestReplaceFileRefusesAConcurrentChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	orig := []byte("a = 1\n")
	if err := os.WriteFile(path, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	// Someone else writes the file between the read and the replacement.
	changed := []byte("a = 2\n")
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	err := replaceFile(path, orig, []byte("a = 1\nb = 2\n"), 0o600)
	if !errors.Is(err, errConfigChanged) {
		t.Fatalf("replaceFile() after a concurrent change = %v, want errConfigChanged", err)
	}
	now, _ := os.ReadFile(path)
	if string(now) != string(changed) {
		t.Fatal("the concurrent change was overwritten")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("files left in the directory: %d", len(entries))
	}
	// Unchanged, the replacement goes through and is complete.
	if err := replaceFile(path, changed, []byte("a = 2\nb = 2\n"), 0o600); err != nil {
		t.Fatalf("replaceFile() = %v", err)
	}
	if now, _ := os.ReadFile(path); string(now) != "a = 2\nb = 2\n" {
		t.Fatalf("file after the replacement = %q", now)
	}
}

// TestInsertKeysPlacementAndRefusals checks where insertKeys places each key and which tables it refuses.
func TestInsertKeysPlacementAndRefusals(t *testing.T) {
	key := canonicalKey{table: "ui", key: "editing_heartbeat"}
	lines := map[canonicalKey]string{key: `editing_heartbeat = "15s"`}
	t.Run("after the last key of the table, before the next header", func(t *testing.T) {
		doc := "[ui]\na = 1\n\n# trailing comment\n[other]\nb = 2\n"
		var raw map[string]any
		md, err := toml.Decode(doc, &raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := insertKeys([]byte(doc), md, []canonicalKey{key}, lines)
		if err != nil {
			t.Fatal(err)
		}
		want := "[ui]\na = 1\nediting_heartbeat = \"15s\"\n\n# trailing comment\n[other]\nb = 2\n"
		if string(got) != want {
			t.Fatalf("insertKeys() =\n%s\nwant\n%s", got, want)
		}
	})
	t.Run("a file without a final newline and the document's CRLF endings", func(t *testing.T) {
		doc := "[other]\r\nb = 2\r\n[ui]\r\na = 1"
		var raw map[string]any
		md, err := toml.Decode(doc, &raw)
		if err != nil {
			t.Fatal(err)
		}
		editing := canonicalKey{table: "editing", key: "unreachable_after"}
		got, err := insertKeys([]byte(doc), md, []canonicalKey{key, editing}, map[canonicalKey]string{key: lines[key], editing: `unreachable_after = "60s"`})
		if err != nil {
			t.Fatal(err)
		}
		want := "[other]\r\nb = 2\r\n[ui]\r\na = 1\r\nediting_heartbeat = \"15s\"\r\n\r\n[editing]\r\nunreachable_after = \"60s\"\r\n"
		if string(got) != want {
			t.Fatalf("insertKeys() = %q, want %q", got, want)
		}
	})
	t.Run("a table not opened by a header is refused", func(t *testing.T) {
		doc := "ui.a = 1\n"
		var raw map[string]any
		md, err := toml.Decode(doc, &raw)
		if err != nil {
			t.Fatal(err)
		}
		_, err = insertKeys([]byte(doc), md, []canonicalKey{key}, lines)
		if err == nil || !strings.Contains(err.Error(), "not opened by a [ui] header") {
			t.Fatalf("insertKeys() over dotted keys = %v", err)
		}
	})
	nested := canonicalKey{table: "outer.inner", key: "max_results"}
	nestedLines := map[canonicalKey]string{nested: "max_results = 5", {table: "outer", key: "b"}: "b = 2"}
	t.Run("a nested table, before the next header", func(t *testing.T) {
		doc := "[outer]\na = 1\n\n[ outer . inner ] # spaced\nenabled = true\n[other]\nb = 2\n"
		var raw map[string]any
		md, err := toml.Decode(doc, &raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := insertKeys([]byte(doc), md, []canonicalKey{nested}, nestedLines)
		if err != nil {
			t.Fatal(err)
		}
		want := "[outer]\na = 1\n\n[ outer . inner ] # spaced\nenabled = true\nmax_results = 5\n[other]\nb = 2\n"
		if string(got) != want {
			t.Fatalf("insertKeys() =\n%s\nwant\n%s", got, want)
		}
	})
	t.Run("the parent table ends where its nested table opens", func(t *testing.T) {
		doc := "[outer]\na = 1\n[outer.inner]\nenabled = true\n"
		var raw map[string]any
		md, err := toml.Decode(doc, &raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := insertKeys([]byte(doc), md, []canonicalKey{{table: "outer", key: "b"}}, nestedLines)
		if err != nil {
			t.Fatal(err)
		}
		want := "[outer]\na = 1\nb = 2\n[outer.inner]\nenabled = true\n"
		if string(got) != want {
			t.Fatalf("insertKeys() =\n%s\nwant\n%s", got, want)
		}
	})
	t.Run("a table opened only by its nested table's header gets its own", func(t *testing.T) {
		doc := "[outer.inner]\nenabled = true\n"
		var raw map[string]any
		md, err := toml.Decode(doc, &raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := insertKeys([]byte(doc), md, []canonicalKey{{table: "outer", key: "b"}}, nestedLines)
		if err != nil {
			t.Fatal(err)
		}
		want := "[outer.inner]\nenabled = true\n\n[outer]\nb = 2\n"
		if string(got) != want {
			t.Fatalf("insertKeys() =\n%s\nwant\n%s", got, want)
		}
	})
	for name, doc := range map[string]string{
		"inline":                        "outer = {inner = {enabled = true}}\n",
		"dotted":                        "outer.inner.enabled = true\n",
		"dotted beside a nested header": "outer.x = 1\n[outer.inner]\nenabled = true\n",
	} {
		t.Run("a table defined "+name+" is refused", func(t *testing.T) {
			var raw map[string]any
			md, err := toml.Decode(doc, &raw)
			if err != nil {
				t.Fatal(err)
			}
			_, err = insertKeys([]byte(doc), md, []canonicalKey{{table: "outer", key: "b"}}, nestedLines)
			if err == nil || !strings.Contains(err.Error(), "not opened by a [outer] header") {
				t.Fatalf("insertKeys() = %v, want a refusal", err)
			}
		})
	}
	t.Run("an absent nested table is appended under its dotted header", func(t *testing.T) {
		doc := "[outer]\na = 1\n"
		var raw map[string]any
		md, err := toml.Decode(doc, &raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := insertKeys([]byte(doc), md, []canonicalKey{nested}, nestedLines)
		if err != nil {
			t.Fatal(err)
		}
		want := "[outer]\na = 1\n\n[outer.inner]\nmax_results = 5\n"
		if string(got) != want {
			t.Fatalf("insertKeys() =\n%s\nwant\n%s", got, want)
		}
	})
}

// TestMissingKeysNamesWhatAConfigLacks checks MissingKeys names the canonical keys a document lacks.
func TestMissingKeysNamesWhatAConfigLacks(t *testing.T) {
	repo := repoConfig(t)
	_, canonical, older := olderConfig(t, true, true)
	if missing, err := MissingKeys(repo, canonical); err != nil || len(missing) != 0 {
		t.Fatalf("MissingKeys(canonical) = %v, %v", missing, err)
	}
	missing, err := MissingKeys(older, canonical)
	if err != nil || strings.Join(missing, ",") != "ui.editing_heartbeat,editing.unreachable_after" {
		t.Fatalf("MissingKeys(older) = %v, %v", missing, err)
	}
	_, _, partial := olderConfig(t, false, true)
	if missing, err := MissingKeys(partial, canonical); err != nil || strings.Join(missing, ",") != "editing.unreachable_after" {
		t.Fatalf("MissingKeys(partial) = %v, %v", missing, err)
	}
	// Present with an invalid value is present, not missing.
	invalid := setKey(t, repo, "unreachable_after", `"0s"`)
	if missing, err := MissingKeys(invalid, canonical); err != nil || len(missing) != 0 {
		t.Fatalf("MissingKeys(invalid value) = %v, %v", missing, err)
	}
	if _, err := MissingKeys([]byte("= not toml"), canonical); err == nil || !strings.Contains(err.Error(), "parse config") {
		t.Fatalf("MissingKeys(malformed) = %v", err)
	}
	if _, err := MissingKeys(repo, filepath.Join(t.TempDir(), "absent.toml")); err == nil || !strings.Contains(err.Error(), "read framework config") {
		t.Fatalf("MissingKeys without a canonical file = %v", err)
	}
}

// TestMigrateNeedsAWellFormedCanonicalConfig checks Migrate refuses a canonical file that is absent, malformed or has a key outside any table, and a missing configuration.
func TestMigrateNeedsAWellFormedCanonicalConfig(t *testing.T) {
	path, canonical, text := olderConfig(t, true, true)
	for name, tc := range map[string]struct{ canonical, want string }{
		"absent":               {filepath.Join(t.TempDir(), "absent.toml"), "read framework config"},
		"malformed":            {"= not toml\n", "parse framework config"},
		"a key outside tables": {"stray = 1\n[ui]\na = 1\n", `"stray" outside any table`},
	} {
		t.Run(name, func(t *testing.T) {
			bad := tc.canonical
			if !filepath.IsAbs(bad) {
				bad = filepath.Join(t.TempDir(), "canonical.toml")
				if err := os.WriteFile(bad, []byte(tc.canonical), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, err := Migrate(path, bad)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), bad) {
				t.Fatalf("Migrate() with a %s canonical file = %v, want %q", name, err, tc.want)
			}
			requireUntouched(t, path, text)
		})
	}
	_, err := Migrate(filepath.Join(t.TempDir(), "absent.toml"), canonical)
	if err == nil || !strings.Contains(err.Error(), "read config") {
		t.Fatalf("Migrate() of a missing file = %v", err)
	}
}

// partialGitHubConfig writes an enabled [github] table that ends at
// attempt_poll_interval, without vcs.recovery_dir and the editing keys.
func partialGitHubConfig(t *testing.T) (path, canonical string, text []byte) {
	t.Helper()
	path, canonical, text = olderConfig(t, true, true)
	s := string(text)
	s = regexp.MustCompile(`(?s)(attempt_poll_interval\s*=[^\n]*\n).*?(\n\[)`).ReplaceAllString(s, "${1}${2}")
	s = regexp.MustCompile(`(?m)^recovery_dir\s*=.*\n`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`(?s)(\[github\]\nenabled = )false`).ReplaceAllString(s, "${1}true")
	// A client ID of the user's own, unlike the template's default.
	s = regexp.MustCompile(`(?m)^client_id = "[^"]*"`).ReplaceAllString(s, `client_id = "Iv1.exampleOtherApp"`)
	for _, gone := range []string{"fetch_max_bytes", "pull_request_rename_limit", "recovery_dir", "editing_heartbeat", "unreachable_after"} {
		if strings.Contains(s, gone) {
			t.Fatalf("%s was not taken out of the repository config.toml", gone)
		}
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, canonical, []byte(s)
}

// TestMigrateCompletesAPartialGitHubSection checks a [github] section lacking the later keys is completed.
func TestMigrateCompletesAPartialGitHubSection(t *testing.T) {
	path, canonical, older := partialGitHubConfig(t)
	if _, err := Parse(older); err == nil {
		t.Fatal("the earlier configuration parsed without the keys")
	}

	m, err := Migrate(path, canonical)
	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if !m.Applied() || len(m.Added) != 18 {
		t.Fatalf("Migrate() added %d keys: %v", len(m.Added), m.Added)
	}
	for _, want := range []string{"github.fetch_max_bytes = ", "github.pull_request_rename_limit = ", "vcs.recovery_dir = ", "ui.editing_heartbeat = ", "editing.unreachable_after = "} {
		found := false
		for _, added := range m.Added {
			found = found || strings.HasPrefix(added, want)
		}
		if !found {
			t.Fatalf("Migrate() did not add %s: %v", want, m.Added)
		}
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("the migrated config does not load: %v", err)
	}
	want, err := Parse(repoConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.GitHub.Enabled || cfg.GitHub.ClientID != "Iv1.exampleOtherApp" {
		t.Fatalf("the user's GitHub settings were not kept: %+v", cfg.GitHub)
	}
	if cfg.GitHub.FetchMaxBytes != want.GitHub.FetchMaxBytes || cfg.GitHub.PullRequestRenameLimit != want.GitHub.PullRequestRenameLimit || cfg.VCS.RecoveryDir != want.VCS.RecoveryDir {
		t.Fatalf("migrated limits = %+v / %q, want the canonical ones", cfg.GitHub, cfg.VCS.RecoveryDir)
	}
	migrated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(migrated)
	github := strings.Index(text, "[github]\n")
	next := strings.Index(text[github:], "\n[shell]")
	if github < 0 || next < 0 || !strings.Contains(text[github:github+next], "\nfetch_max_bytes = ") || !strings.Contains(text[github:github+next], "\npull_request_rename_limit = ") {
		t.Fatalf("the GitHub keys are not inside the [github] table:\n%s", text)
	}
	kept, err := os.ReadFile(m.Backup)
	if err != nil || !bytes.Equal(kept, older) {
		t.Fatalf("backup %q = %v, %v; want the original byte for byte", m.Backup, err == nil, err)
	}
	if again, err := Migrate(path, canonical); err != nil || again.Applied() {
		t.Fatalf("second Migrate() = %+v, %v; want nothing to do", again, err)
	}
}

// withoutKey returns text, the canonical config.toml, without the line that
// sets k inside its table.
func withoutKey(t *testing.T, text string, k canonicalKey) string {
	t.Helper()
	lines := strings.SplitAfter(text, "\n")
	header := headerOf(k.table)
	keyLine := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(k.key) + `\s*=`)
	in := false
	for i, line := range lines {
		switch {
		case header.MatchString(line):
			in = true
		case in && anyHeader.MatchString(line):
			in = false
		case in && keyLine.MatchString(line):
			return strings.Join(append(lines[:i:i], lines[i+1:]...), "")
		}
	}
	t.Fatalf("no %s line in the canonical config.toml", k)
	return ""
}

// TestEveryCanonicalKeyMigratesOnItsOwn: the keys a migration can add are
// read from the repository's config.toml, never listed in code, so a key a
// version introduces anywhere in a plain table is covered the moment it is
// in the file. Removing each one alone from the canonical text gives a
// document the migration brings back to the canonical content.
func TestEveryCanonicalKeyMigratesOnItsOwn(t *testing.T) {
	_, canonical, _ := olderConfig(t, false, false)
	keys, lines, err := canonicalKeys(canonical, nil)
	if err != nil {
		t.Fatalf("canonicalKeys() error = %v", err)
	}
	names := make(map[string]bool, len(keys))
	for _, k := range keys {
		names[k.String()] = true
		if strings.HasPrefix(k.table, "hardware.") {
			t.Fatalf("canonicalKeys() lists %s, which belongs to the user", k)
		}
	}
	for _, want := range []string{"ui.editing_heartbeat", "editing.unreachable_after", "github.fetch_max_bytes", "github.pull_request_rename_limit", "vcs.recovery_dir", "api.allowed_origins", "hardware.idle_cmd", "observer.model_proxy.listen"} {
		if !names[want] {
			t.Fatalf("canonicalKeys() lacks %s: %v", want, keys)
		}
	}
	text := string(repoConfig(t))
	var full map[string]any
	if _, err := toml.Decode(text, &full); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		t.Run(k.String(), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(withoutKey(t, text, k)), 0o600); err != nil {
				t.Fatal(err)
			}
			m, err := Migrate(path, canonical)
			if err != nil {
				t.Fatalf("Migrate() error = %v", err)
			}
			if len(m.Added) != 1 || m.Added[0] != k.table+"."+lines[k] {
				t.Fatalf("Migrate() added %v, want %s only", m.Added, k)
			}
			var back map[string]any
			if _, err := toml.DecodeFile(path, &back); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(back, full) {
				t.Fatalf("the migrated document differs from the canonical one at %s", k)
			}
		})
	}
}

// TestMigrateLeavesTablesAndArraysOfTablesAlone: the inventories under
// [hardware] and the entries of an array of tables are the user's own, so an
// entry the canonical file has and a configuration lacks, or the other way
// round, is never something to add.
func TestMigrateLeavesTablesAndArraysOfTablesAlone(t *testing.T) {
	path, canonical, text := olderConfig(t, false, false)
	// The canonical file holds an array of tables the configuration has
	// with one key fewer
	entries := "\n[[sample.entries]]\nid = \"a\"\nkind = \"x\"\n"
	canonicalText, err := os.ReadFile(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonical, append(canonicalText, entries...), 0o644); err != nil {
		t.Fatal(err)
	}
	s := string(text) + strings.Replace(entries, "kind = \"x\"\n", "", 1)
	s = strings.Replace(s, `# uplink-a = "enp3s0"`, `uplink-a = "enp3s0"`, 1)
	if !strings.Contains(s, `uplink-a = "enp3s0"`) || strings.Contains(s, "kind = ") {
		t.Fatal("the fixture was not prepared")
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	if missing, err := MissingKeys([]byte(s), canonical); err != nil || len(missing) != 0 {
		t.Fatalf("MissingKeys() = %v, %v; want nothing inside the entries or the inventories", missing, err)
	}
	if m, err := Migrate(path, canonical); err != nil || m.Applied() {
		t.Fatalf("Migrate() = %+v, %v; want nothing to do", m, err)
	}
	requireUntouched(t, path, []byte(s))
}

// TestMigrateRenamesRetiredMillisecondKeys checks a configuration with the
// retired *_ms keys keeps each value under its duration key, adds nothing
// for them, and loads.
func TestMigrateRenamesRetiredMillisecondKeys(t *testing.T) {
	dir := t.TempDir()
	canonical := filepath.Join(dir, "canonical.toml")
	repo := repoConfig(t)
	if err := os.WriteFile(canonical, repo, 0o644); err != nil {
		t.Fatal(err)
	}
	old := string(repo)
	for _, r := range []struct{ line, retired string }{
		{canonicalLine(t, repo, "handshake_timeout"), "handshake_timeout_ms = 7000"},
		{canonicalLine(t, repo, "io_snapshot_interval"), "io_snapshot_interval_ms = 250 # tuned"},
		{canonicalLine(t, repo, "restart"), "restart_ms = 250"},
	} {
		old = strings.Replace(old, r.line, r.retired, 1)
	}
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	m, err := Migrate(path, canonical)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if len(m.Added) != 0 || len(m.Replaced) != 3 {
		t.Fatalf("migration = %+v, want three renames and nothing added", m)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load after migration: %v", err)
	}
	if cfg.Hardware.HandshakeTimeout != 7*time.Second || cfg.Logging.IOSnapshotInterval != 250*time.Millisecond ||
		cfg.CAN.Restart != 250*time.Millisecond {
		t.Fatalf("migrated values = %+v %+v %+v", cfg.Hardware, cfg.Logging, cfg.CAN)
	}
}

// TestMigrateKeepsARetiredKeyBesideItsSuccessor checks a table holding both
// a retired *_ms key and its duration key still migrates: the retired line
// stays as it is, ignored by Parse, and the user's duration is kept.
func TestMigrateKeepsARetiredKeyBesideItsSuccessor(t *testing.T) {
	path, canonical, _ := olderConfig(t, false, false)
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	both := strings.Replace(string(text), "[logging]\n", "[logging]\nio_snapshot_interval_ms = 250\n", 1)
	if err := os.WriteFile(path, []byte(both), 0o600); err != nil {
		t.Fatal(err)
	}

	m, err := Migrate(path, canonical)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if m.Applied() {
		t.Fatalf("migration = %+v, want nothing to do", m)
	}
	requireUntouched(t, path, []byte(both))
}

// TestWriteBackupNamesEachCopyApart checks backups taken in the same second
// get distinct names, each holding the original with its mode.
func TestWriteBackupNamesEachCopyApart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := []byte("[logging]\nlevel = \"info\"\n")
	seen := map[string]bool{}
	for range 3 {
		name, err := writeBackup(path, orig, 0o640)
		if err != nil {
			t.Fatalf("writeBackup: %v", err)
		}
		if seen[name] {
			t.Fatalf("backup name %q reused", name)
		}
		seen[name] = true
		data, err := os.ReadFile(name)
		info, statErr := os.Stat(name)
		if err != nil || statErr != nil || !bytes.Equal(data, orig) || info.Mode().Perm() != 0o640 {
			t.Fatalf("backup %q = %q (%v, %v)", name, data, err, statErr)
		}
	}
}

// retiredAssistant is what a home written by an earlier version may still
// hold: the sections of the operator assistant this repository no longer
// ships, with an array of tables, a nested table, retired millisecond keys
// and values the earlier version would have refused.
const retiredAssistant = `
[apollo]
enabled = true
max_tool_calls_per_turn = 0
connectivity_timeout_ms = 5000

[[apollo.providers]]
id = "local"
kind = "openai_compat"
base_url = "http://198.51.100.7/v1"
api_key_env = "LOCAL_API_KEY"
models = ["m"]
default_model = "m"

[apollo.web_search]
enabled = true
timeout_ms = 8000
`

// TestOldHomeKeepsTheRetiredAssistantSections checks a home that still has
// the retired assistant sections loads, ignoring them like any unmodelled
// table, that a migration adds what it lacks while leaving those lines
// exactly as they were, and that no edit path reaches them.
func TestOldHomeKeepsTheRetiredAssistantSections(t *testing.T) {
	path, canonical, older := olderConfig(t, true, false)
	text := string(older) + retiredAssistant
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(append(repoConfig(t), retiredAssistant...)); err != nil {
		t.Fatalf("Parse with the retired sections: %v", err)
	}
	m, err := Migrate(path, canonical)
	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if len(m.Added) != 1 || !strings.HasPrefix(m.Added[0], "ui.editing_heartbeat") || len(m.Replaced) != 0 {
		t.Fatalf("Migrate() = %+v, want only the heartbeat added", m)
	}
	migrated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(migrated), retiredAssistant) {
		t.Fatalf("the retired sections changed:\n%s", migrated)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load after migration: %v", err)
	}
	for _, p := range []string{"apollo.enabled", "apollo.providers.local.base_url", "apollo.web_search.enabled"} {
		if err := SetPath(cfg, p, "true"); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Errorf("SetPath(%q) = %v, want an unknown field", p, err)
		}
	}
	if err := RemovePath(cfg, "apollo.providers.local"); err == nil {
		t.Error("RemovePath(apollo.providers.local) = nil error, want one")
	}
}
