package orchestration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
id: demo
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
	o := New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	identities := o.ActorIdentities()
	if identities == nil {
		t.Fatal("ActorIdentities() = nil with the model proxy enabled")
	}

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	token := waitForActorToken(t, dep)
	if got, ok := identities.Resolve(token); !ok || got != (modelproxy.Caller{Scenario: "demo", Node: "attacker"}) {
		t.Fatalf("Resolve(token) = %+v, %v; want demo/attacker", got, ok)
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	deadline := time.After(2 * time.Second)
	for {
		if _, ok := identities.Resolve(token); !ok {
			return
		}
		select {
		case <-deadline:
			t.Fatal("the actor's token still resolves after Destroy")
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

// actorScenario is a scenario whose one node is an actor calling the
// provider at baseURL.
func actorScenario(baseURL string) string {
	return `
id: demo
nodes:
  - name: attacker
    image: agent:latest
    actor: true
    model_providers:
      - {name: local, base_url: "` + baseURL + `", model: qwen3}
`
}

// newActorOrch builds an orchestrator with the model proxy enabled over a
// scenario root holding actorScenario(baseURL).
func newActorOrch(t *testing.T, baseURL string) (*Orchestrator, *recordingDeployer) {
	t.Helper()
	root := t.TempDir()
	writeScenario(t, root, "demo", actorScenario(baseURL))
	cfg := testOrchConfig(root)
	cfg.Observer.ModelProxy.Enabled = true
	cfg.Observer.ModelProxy.Listen = "0.0.0.0:8090"
	cfg.Observer.ModelProxy.WatchBufferEvents = 64
	dep := &recordingDeployer{}
	return New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler)), dep
}

// TestWatchModelExchangesRefusals checks a watch is refused with the
// proxy disabled, on a scenario not running, and on a node holding no actor
// identity.
func TestWatchModelExchangesRefusals(t *testing.T) {
	ignore := func(ModelExchangeEvent) error { return nil }
	off := newTestOrch(t, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	if err := off.WatchModelExchanges(context.Background(), "demo", "attacker", 1024, ignore); !errors.Is(err, ErrModelProxyDisabled) {
		t.Fatalf("disabled proxy: %v, want ErrModelProxyDisabled", err)
	}

	o, dep := newActorOrch(t, "http://localhost:11434/v1")
	if err := o.WatchModelExchanges(context.Background(), "demo", "attacker", 1024, ignore); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("not running: %v, want ErrNotRunning", err)
	}
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	waitForActorToken(t, dep)
	t.Cleanup(func() { _ = destroy(context.Background(), o) })
	if err := o.WatchModelExchanges(context.Background(), "demo", "plc", 1024, ignore); !errors.Is(err, ErrNotAnActor) {
		t.Fatalf("not an actor: %v, want ErrNotAnActor", err)
	}
}

// TestWatchModelExchangesFollowsTheProxy checks a watcher gets, through the
// orchestrator, a call recorded before it subscribed and one made after,
// each once and whole, and ends cleanly when the scenario is destroyed.
func TestWatchModelExchangesFollowsTheProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: hi\n\n")
	}))
	t.Cleanup(upstream.Close)
	o, dep := newActorOrch(t, upstream.URL)
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	token := waitForActorToken(t, dep)
	p, err := modelproxy.New(modelproxy.Config{AllowedPaths: []string{"/chat/completions"}, FailoverErrors: 1, MaxRequestBytes: 1 << 10}, o.ActorIdentities(), o.ModelExchanges(), o.ObserverRuns(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(p)
	t.Cleanup(proxy.Close)
	call := func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, proxy.URL+"/chat/completions", strings.NewReader(`{"stream":true}`))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("call: %v", err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}

	call()
	events := make(chan ModelExchangeEvent, 64)
	result := make(chan error, 1)
	go func() {
		result <- o.WatchModelExchanges(context.Background(), "demo", "attacker", 1024, func(ev ModelExchangeEvent) error {
			events <- ev
			return nil
		})
	}()
	call()

	responses := map[string]string{}
	for finished := 0; finished < 2; {
		select {
		case ev := <-events:
			switch ev.Kind {
			case ModelResponseBytes:
				responses[ev.ID] += string(ev.Data)
			case ModelExchangeFinished:
				finished++
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out; responses so far %v", responses)
		}
	}
	if len(responses) != 2 {
		t.Fatalf("watched %d exchanges, want 2", len(responses))
	}
	for id, body := range responses {
		if body != "data: hi\n\n" {
			t.Fatalf("exchange %s response = %q", id, body)
		}
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("watch ended with %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watch did not end with the run")
	}
}
