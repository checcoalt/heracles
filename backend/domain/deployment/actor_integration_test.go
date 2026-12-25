//go:build integration

package deployment

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// TestActorReachesModelProxyOnly is a Tier-4 test for the actor wiring: a
// stand-in model proxy listens on every host address and answers only the
// token the deploy minted for the actor; a second host listener stands for
// everything else on the host. An actor node deployed through the real docker
// client then, in two subtests over the one deploy:
//
//   - "reaches the proxy with its identity": calls OPENAI_BASE_URL with
//     OPENAI_API_KEY as bearer, exactly as an OpenAI SDK would from its
//     environment, and gets the proxy's answer. Needs Docker only.
//   - "reaches nothing else on the host": with the real nftables rules
//     applied, the other host listener stays unreachable. Needs root
//     (nftables), and is skipped otherwise.
//
// The real modelproxy lives in orchestration, which domain may not import;
// its recording is covered by its own tests, so the stand-in only checks the
// token. It skips when Docker is unavailable.
func TestActorReachesModelProxyOnly(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("actor%d", time.Now().UnixNano())
	defer func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	}()

	// Stand-in proxy: answers only the minted token
	const reply = "proxy-ok"
	wantAuth := "Bearer token-" + scenarioID + "-attacker"
	proxyPort := serveOnAllAddresses(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth || r.URL.Path != "/chat/completions" {
			http.Error(w, "unknown identity", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, reply)
	}))
	// Anything else the host serves
	otherPort := serveOnAllAddresses(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "leak")
	}))

	cfg := itestConfig(itestImage, runnerDir(t), "", "", "")
	cfg.DNSBlackhole = netip.MustParseAddr("192.0.2.1")
	cfg.Actor = &ActorConfig{ProxyPort: proxyPort, Credentials: &fakeCredentials{}}
	cfg.Egress = itestBoundary(t)
	enforced := cfg.Egress != nil
	m := NewManager(cli, scenarioID, cfg)

	nodes := []schema.Node{{
		Name:           "attacker",
		Runtime:        schema.RuntimeImage,
		Image:          &schema.ImageSource{Ref: "alpine:3.20"},
		Cmd:            []string{"sleep", "300"},
		Actor:          true,
		ModelProviders: testProviders,
	}}
	if err := m.Deploy(ctx, nodes, nil, nil, Layout{SpecDir: t.TempDir()}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := m.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()
	id, _ := m.ContainerID("attacker")
	gateway, err := m.hostGateway()
	if err != nil {
		t.Fatalf("hostGateway: %v", err)
	}

	t.Run("reaches the proxy with its identity", func(t *testing.T) {
		script := `wget -q -T 3 -O - --header "Authorization: Bearer $OPENAI_API_KEY" "$OPENAI_BASE_URL/chat/completions"`
		var last string
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			_, out, err := cli.Exec(ctx, id, []string{"sh", "-c", script})
			last = out
			if err == nil && strings.Contains(out, reply) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("actor got %q from the model proxy, want %q", last, reply)
	})

	t.Run("reaches nothing else on the host", func(t *testing.T) {
		if !enforced {
			t.Skip("applying the egress rules needs root (nftables)")
		}
		url := fmt.Sprintf("http://%s:%d/", gateway, otherPort)
		_, out, _ := cli.Exec(ctx, id, []string{"sh", "-c", "wget -q -T 3 -O - " + url})
		if strings.Contains(out, "leak") {
			t.Fatalf("actor reached %s past its egress", url)
		}
	})
}

// serveOnAllAddresses serves h on a free port of every host address until
// the test ends, and returns the port.
func serveOnAllAddresses(t *testing.T, h http.Handler) int {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}
