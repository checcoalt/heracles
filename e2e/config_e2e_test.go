//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestStartupLeavesAnOlderHomeAlone starts the binary as an operator does, on
// a home whose config.toml lacks keys and still holds a section this version
// dropped: the file and its directory stay as they are, what is missing comes
// from the checkout with the home's layout (a repository in the home imports),
// and saving a setting writes the whole configuration.
func TestStartupLeavesAnOlderHomeAlone(t *testing.T) {
	var older string
	srv := harness.Start(t, harness.FromHome(func(text string) string {
		older = regexp.MustCompile(`(?m)^(local_repository_roots|unreachable_after)\s*=.*\n`).ReplaceAllString(text, "") +
			"\n[ui]\nediting_heartbeat = \"5s\"\n"
		return older
	}))
	ctx := context.Background()
	home := filepath.Dir(srv.ConfigPath())
	if now, err := os.ReadFile(srv.ConfigPath()); err != nil || !bytes.Equal(now, []byte(older)) {
		t.Fatalf("the startup changed config.toml (%v):\n%s", err, now)
	}
	if files, _ := filepath.Glob(srv.ConfigPath() + "*"); len(files) != 1 {
		t.Fatalf("files beside config.toml: %v", files)
	}
	got, err := srv.Control.GetConfig(ctx, connect.NewRequest(&heraclesv1.GetConfigRequest{}))
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	cfg := got.Msg.GetConfig()
	roots, after := cfg.GetLists()["vcs.local_repository_roots"].GetItems(), cfg.GetValues()["editing.unreachable_after"]
	if len(roots) != 1 || roots[0] != filepath.Join(home, "repositories") || after == "" {
		t.Fatalf("defaults = roots %v, unreachable_after %q", roots, after)
	}
	repoDir, _ := localRepository(t, srv)
	if _, err := srv.VersionControl.ImportScenario(ctx, connect.NewRequest(&heraclesv1.ImportScenarioRequest{RepositoryPath: repoDir, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioId: "e2e-older-home"})); err != nil {
		t.Fatalf("ImportScenario: %v", err)
	}

	if _, err := srv.Control.PutConfig(ctx, connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: map[string]string{"api.address": "127.0.0.1:99999"}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("PutConfig of a port out of range = %v, want InvalidArgument", err)
	}
	if _, err := srv.Control.PutConfig(ctx, connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: map[string]string{"logging.level": "debug"}})); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	saved, err := os.ReadFile(srv.ConfigPath())
	if err != nil || !bytes.Contains(saved, []byte("unreachable_after")) || bytes.Contains(saved, []byte("[ui]")) {
		t.Fatalf("the saved file is not the whole configuration (%v):\n%s", err, saved)
	}
}
