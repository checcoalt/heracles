//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// stripEditingKeys returns a config.toml without the two keys the
// editing-session protection introduced: what a home written by an earlier
// version holds.
func stripEditingKeys(text string) string {
	text = regexp.MustCompile(`(?m)^editing_heartbeat\s*=.*\n`).ReplaceAllString(text, "")
	return regexp.MustCompile(`(?m)^\[editing\]\n(unreachable_after\s*=.*\n)?`).ReplaceAllString(text, "")
}

// canonicalDuration reads key's duration from this checkout's config.toml,
// the file a migration takes its values from.
func canonicalDuration(t *testing.T, key string) time.Duration {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(harness.RepoRoot(t), "config.toml"))
	if err != nil {
		t.Fatalf("read the checkout's config.toml: %v", err)
	}
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `\s*=\s*"([^"]+)"`).FindSubmatch(data)
	if m == nil {
		t.Fatalf("the checkout's config.toml has no %s", key)
	}
	d, err := time.ParseDuration(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestStartupMigratesAHomeFromBeforeTheEditingKeys starts the binary as an
// operator does, on a home whose config.toml predates the editing keys: it
// serves the canonical heartbeat it added, keeps one backup of the previous
// file, changes only the two keys, and says so in its startup output.
func TestStartupMigratesAHomeFromBeforeTheEditingKeys(t *testing.T) {
	srv := harness.Start(t, harness.FromHome(stripEditingKeys))
	ctx := context.Background()

	cfg, err := srv.Control.GetConfig(ctx, connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if want := canonicalDuration(t, "editing_heartbeat"); cfg.Msg.GetConfig().GetUi().GetEditingHeartbeatMs() != want.Milliseconds() {
		t.Fatalf("ui.editing_heartbeat_ms after the migration = %d, want the canonical %d", cfg.Msg.GetConfig().GetUi().GetEditingHeartbeatMs(), want.Milliseconds())
	}

	current, err := os.ReadFile(srv.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"editing_heartbeat", "[editing]", "unreachable_after"} {
		if !strings.Contains(string(current), key) {
			t.Fatalf("the migrated config.toml lacks %s", key)
		}
	}
	backups, err := filepath.Glob(srv.ConfigPath() + ".bak-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups next to the config = %v, %v; want exactly one", backups, err)
	}
	previous, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(previous), "editing_heartbeat") || strings.Contains(string(previous), "unreachable_after") {
		t.Fatal("the backup is not the file from before the migration")
	}
	// Taking the two keys out of the new file gives the previous one back.
	if strings.TrimRight(stripEditingKeys(string(current)), "\n") != strings.TrimRight(string(previous), "\n") {
		t.Fatalf("the migration changed more than the two keys:\n%s", current)
	}
	if out := srv.Output(); !strings.Contains(out, "updated: added ui.editing_heartbeat") || !strings.Contains(out, backups[0]) {
		t.Fatalf("the startup output does not report the migration:\n%s", out)
	}
}

// TestPutConfigRefusesAConcurrentMigrationLock checks the real API cannot
// bypass another process's config lock or publish an update it did not save.
func TestPutConfigRefusesAConcurrentMigrationLock(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	original, err := os.ReadFile(srv.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	before, err := srv.Control.GetConfig(ctx, connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(srv.ConfigPath()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	request := connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: map[string]string{"logging.level": "debug"}})
	if _, err := srv.Control.PutConfig(ctx, request); err == nil || !strings.Contains(err.Error(), "another Heracles writer") {
		t.Fatalf("PutConfig while the lock is held = %v, want a config contention refusal", err)
	}
	current, err := os.ReadFile(srv.ConfigPath())
	if err != nil || !bytes.Equal(current, original) {
		t.Fatalf("the refused update changed the file: %v", err)
	}
	after, err := srv.Control.GetConfig(ctx, connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil || after.Msg.GetConfig().GetLogging().GetLevel() != before.Msg.GetConfig().GetLogging().GetLevel() {
		t.Fatalf("the refused update changed the saved configuration: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	updated, err := srv.Control.PutConfig(ctx, request)
	if err != nil || updated.Msg.GetConfig().GetLogging().GetLevel() != "debug" {
		t.Fatalf("PutConfig after release = %v, want the update applied", err)
	}
}

// stripRepositoryRoots returns a config.toml without
// vcs.local_repository_roots, as a home written before the key existed has it.
func stripRepositoryRoots(text string) string {
	return regexp.MustCompile(`(?m)^\s*local_repository_roots\s*=.*\n`).ReplaceAllString(text, "")
}

// TestStartupMigratesAHomeIntoTheHomeLayout checks a directory a migration
// adds to an older home's configuration lies in the home, not relative to
// the binary's working directory: a repository there can be imported.
func TestStartupMigratesAHomeIntoTheHomeLayout(t *testing.T) {
	srv := harness.Start(t, harness.FromHome(stripRepositoryRoots))
	home := filepath.Dir(srv.ConfigPath())
	current, err := os.ReadFile(srv.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	want := "local_repository_roots = [" + strconv.Quote(filepath.Join(home, "repositories")) + "]"
	if !strings.Contains(string(current), want) {
		t.Fatalf("the migrated config.toml lacks %s:\n%s", want, current)
	}
	if out := srv.Output(); !strings.Contains(out, "updated: added vcs.local_repository_roots") {
		t.Fatalf("the startup output does not report the migration:\n%s", out)
	}
	repoDir, _ := localRepository(t, srv)
	if _, err := srv.VersionControl.ImportScenario(context.Background(), connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: "e2e-migrated-home"})); err != nil {
		t.Fatalf("ImportScenario: %v", err)
	}
}
