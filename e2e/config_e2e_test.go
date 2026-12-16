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

// stripRecoveryDir returns a config.toml without vcs.recovery_dir, as a
// home written before the recovery archives existed has it.
func stripRecoveryDir(text string) string {
	return regexp.MustCompile(`(?m)^\s*recovery_dir\s*=.*\n`).ReplaceAllString(text, "")
}

// TestStartupMigratesAHomeIntoTheHomeLayout checks a directory a migration
// adds to an older home's configuration lies in the home, not relative to
// the binary's working directory: the removal of a linked scenario writes
// its recovery archive there.
func TestStartupMigratesAHomeIntoTheHomeLayout(t *testing.T) {
	srv := harness.Start(t, harness.FromHome(stripRecoveryDir))
	home := filepath.Dir(srv.ConfigPath())
	current, err := os.ReadFile(srv.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	want := "recovery_dir = " + strconv.Quote(filepath.Join(home, "var", "recovery"))
	if !strings.Contains(string(current), want) {
		t.Fatalf("the migrated config.toml lacks %s:\n%s", want, current)
	}
	if out := srv.Output(); !strings.Contains(out, "updated: added vcs.recovery_dir") {
		t.Fatalf("the startup output does not report the migration:\n%s", out)
	}
	// The directory is the home's: a scenario with Git storage can be
	// removed, which writes its recovery archive there.
	repoDir, _ := localRepository(t, srv)
	const id = "e2e-migrated-home-removal"
	ctx := context.Background()
	if _, err := srv.VersionControl.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: id})); err != nil {
		t.Fatalf("ImportScenario: %v", err)
	}
	report, err := srv.VersionControl.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: id}))
	if err != nil || report.Msg.GetRecoveryDir() != filepath.Join(home, "var", "recovery") {
		t.Fatalf("InspectRemoval = %+v, %v; want the home's recovery directory", report, err)
	}
	deleted, err := srv.Management.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: report.Msg.GetRevision(), RemovalToken: report.Msg.GetToken()}))
	if err != nil || deleted.Msg.GetRecovery() == "" {
		t.Fatalf("Delete of a linked scenario in a migrated home = %+v, %v", deleted, err)
	}
	if _, err := os.Stat(filepath.Join(home, "var", "recovery", deleted.Msg.GetRecovery())); err != nil {
		t.Fatalf("the recovery archive is not in the home: %v", err)
	}
}
