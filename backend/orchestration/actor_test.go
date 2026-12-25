package orchestration

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/observer/modelproxy"
)

// TestDeployActorMintsAndRevokesIdentity checks an actor deployed through
// the orchestrator carries a token the shared registry resolves to its
// scenario and node, and that Destroy revokes it.
func TestDeployActorMintsAndRevokesIdentity(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
nodes:
  - name: attacker
    image: agent:latest
    actor: true
    model_providers:
      - {name: local, base_url: "http://localhost:11434/v1", model: qwen3}
`)
	cfg := testOrchConfig(root)
	cfg.Observer.ModelProxy.Enabled = true
	cfg.Observer.ModelProxy.Listen = "0.0.0.0:8090"
	dep := &recordingDeployer{}
	o := newOrch(cfg, testConfigFile(root), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	identities := o.ActorIdentities()
	if identities == nil {
		t.Fatal("ActorIdentities() = nil with the model proxy enabled")
	}

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	token := waitForActorToken(t, dep)
	proxy := modelproxy.New(modelproxy.Config{}, identities, nil, slog.New(slog.DiscardHandler))
	// The proxy admits a known token before it looks at the path, which none may reach here
	known := func() bool {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		return rec.Code != http.StatusUnauthorized
	}
	if !known() {
		t.Fatal("the model proxy refuses the token the actor was deployed with")
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	deadline := time.After(2 * time.Second)
	for {
		if !known() {
			return
		}
		select {
		case <-deadline:
			t.Fatal("the actor's token is still admitted after Destroy")
		case <-time.After(time.Millisecond):
		}
	}
}

// TestActorIdentitiesDisabled checks no registry exists while the model
// proxy is disabled.
func TestActorIdentitiesDisabled(t *testing.T) {
	o := newTestOrch(t, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	if o.ActorIdentities() != nil {
		t.Fatal("ActorIdentities() != nil with the model proxy disabled")
	}
	if o.actorConfig() != nil {
		t.Fatal("actorConfig() != nil with the model proxy disabled")
	}
}

// waitForActorToken returns the OPENAI_API_KEY value of the first deployed
// container, waiting for the deploy to reach it.
func waitForActorToken(t *testing.T, dep *recordingDeployer) string {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		if deployed, _ := dep.snapshot(); len(deployed) == 1 {
			for _, entry := range deployed[0].Env {
				if token, ok := strings.CutPrefix(entry, "OPENAI_API_KEY="); ok {
					return token
				}
			}
			t.Fatalf("actor env = %q, want an OPENAI_API_KEY", deployed[0].Env)
		}
		select {
		case <-deadline:
			t.Fatal("the actor was never deployed")
		case <-time.After(time.Millisecond):
		}
	}
}
