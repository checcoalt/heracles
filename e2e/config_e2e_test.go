//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestStartupKeepsTheUsersConfig starts the binary on a home whose config.toml
// lacks keys: the file and its directory stay as they are, what is missing comes
// from the checkout with the home's layout (a repository in the home imports),
// and saving a setting leaves in the file only what differs from the defaults.
func TestStartupKeepsTheUsersConfig(t *testing.T) {
	var written string
	srv := harness.Start(t, harness.EditConfig(func(text string) string {
		written = regexp.MustCompile(`(?m)^(local_repository_roots|sample_window)\s*=.*\n`).ReplaceAllString(text, "")
		return written
	}))
	ctx := context.Background()
	home := filepath.Dir(srv.ConfigPath())
	if now, err := os.ReadFile(srv.ConfigPath()); err != nil || !bytes.Equal(now, []byte(written)) {
		t.Fatalf("the startup changed config.toml (%v):\n%s", err, now)
	}
	if files, _ := filepath.Glob(srv.ConfigPath() + "*"); len(files) != 1 {
		t.Fatalf("files beside config.toml: %v", files)
	}
	got, err := srv.Control.GetConfig(ctx, connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	cfg := got.Msg.GetConfig().GetSaved()
	roots, window := cfg.GetLists()["vcs.local_repository_roots"].GetItems(), cfg.GetValues()["host_usage.sample_window"]
	if len(roots) != 1 || roots[0] != filepath.Join(home, "repositories") || window == "" {
		t.Fatalf("defaults = roots %v, sample_window %q", roots, window)
	}
	repoDir, _ := localRepository(t, srv)
	if _, err := srv.VersionControl.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: "e2e-home"})); err != nil {
		t.Fatalf("ImportScenario: %v", err)
	}

	for key, value := range map[string]string{"api.address": "127.0.0.1:99999", "paths.scenarios_dir": "/nonexistent/disk/scenarios"} {
		if _, err := srv.Control.PutConfig(ctx, connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: map[string]string{key: value}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("PutConfig of %s = %s: %v, want InvalidArgument", key, value, err)
		}
	}
	if _, err := srv.Control.PutConfig(ctx, connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: map[string]string{"logging.level": "debug"}})); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	saved, err := os.ReadFile(srv.ConfigPath())
	if err != nil || !bytes.Contains(saved, []byte("address = ")) || !bytes.Contains(saved, []byte(`level = "debug"`)) || bytes.Contains(saved, []byte("scenarios_dir")) {
		t.Fatalf("the saved file does not hold the changes alone (%v):\n%s", err, saved)
	}
}

// TestASecondStartOnTheSameHomeStops starts the binary again on the home of a
// running server: it stops at once, naming the home, and the first goes on.
func TestASecondStartOnTheSameHomeStops(t *testing.T) {
	srv := harness.Start(t)
	home := filepath.Dir(srv.ConfigPath())
	announced := func() string {
		data, err := os.ReadFile(filepath.Join(home, "heracles.lock"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := announced(); got != srv.BaseURL+"\n" {
		t.Fatalf("heracles.lock = %q, want the server's URL %s", got, srv.BaseURL)
	}
	root := harness.RepoRoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	second := exec.CommandContext(ctx, harness.Build(t, root)) // #nosec G204 -- the binary the harness built.
	second.Dir = root
	second.Env = append(os.Environ(), "HERACLES_HOME="+home)
	out, err := second.CombinedOutput()
	if second.ProcessState == nil || second.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "already running on this home: "+home) {
		t.Fatalf("second start: %v\n%s", err, out)
	}
	if got := announced(); got != srv.BaseURL+"\n" {
		t.Fatalf("heracles.lock after the refused start = %q, want the first server's URL", got)
	}
	if _, err := srv.Control.GetConfig(context.Background(), connect.NewRequest(&heraclesv1.GetConfigRequest{})); err != nil {
		t.Fatalf("the first server after the second start: %v", err)
	}
}
