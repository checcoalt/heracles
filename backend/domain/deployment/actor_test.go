package deployment

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/adapters/nftables"
	"heracles/backend/schema"
)

// testProxyPort is the model proxy port every actor test wires.
const testProxyPort = 8090

// fakeCredentials mints predictable tokens and records issues, their
// provider chains and revocations.
type fakeCredentials struct {
	issued    []string
	providers [][]schema.ModelProvider
	revoked   []string
	issueErr  bool
}

// Issue returns "token-<scenario>-<node>", or an error when issueErr is set.
func (f *fakeCredentials) Issue(scenarioID, node string, providers []schema.ModelProvider) (string, error) {
	if f.issueErr {
		return "", errors.New("mint failed")
	}
	f.issued = append(f.issued, node)
	f.providers = append(f.providers, providers)
	return "token-" + scenarioID + "-" + node, nil
}

// Revoke records scenarioID.
func (f *fakeCredentials) Revoke(scenarioID string) {
	f.revoked = append(f.revoked, scenarioID)
}

// testProviders is the provider chain every test actor declares.
var testProviders = []schema.ModelProvider{
	{Name: "cloud", BaseURL: "https://api.example.com/v1", Model: "big", APIKey: "k"},
	{Name: "local", BaseURL: "http://localhost:11434/v1", Model: "small"},
}

// actorNode returns the image actor node "attacker" with testProviders,
// authoring env.
func actorNode(env ...string) schema.Node {
	return schema.Node{Name: "attacker", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "agent"}, Actor: true, ModelProviders: testProviders, Env: env}
}

// actorManager returns a Manager wired to creds, with fake egress rules and
// the DNS blackhole set, over dep.
func actorManager(dep Deployer, creds ActorCredentials, egress EgressRules) *Manager {
	cfg := testManagerConfig()
	cfg.Egress = egress
	cfg.DNSBlackhole = netip.MustParseAddr("192.0.2.1")
	cfg.Actor = &ActorConfig{ProxyPort: testProxyPort, Credentials: creds}
	return NewManager(dep, testScenarioID, cfg)
}

// TestDeployWiresActorToModelProxy checks an actor's container gets the
// proxy's base URL on its network gateway and its own token, bound to its
// provider chain, its authored
// values of those variables are replaced while the rest of its env stays,
// its only egress is a host-side hole on the proxy port, and its names
// resolve through the blackhole.
func TestDeployWiresActorToModelProxy(t *testing.T) {
	dep := &fakeDeployer{}
	creds := &fakeCredentials{}
	egress := &fakeEgressRules{}
	nodes := []schema.Node{
		actorNode("OPENAI_BASE_URL=http://elsewhere", "MODEL=m", "OPENAI_API_KEY=leaked"),
		{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img1"}},
	}
	m := actorManager(dep, creds, egress)
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	// The fake network is 172.30.0.0/16, so the host answers on 172.30.0.1
	wantEnv := []string{"MODEL=m", "OPENAI_BASE_URL=http://172.30.0.1:8090", "OPENAI_API_KEY=token-" + testScenarioID + "-attacker"}
	if got := dep.specOf(t, nodes[0].Name).Env; !reflect.DeepEqual(got, wantEnv) {
		t.Fatalf("actor env = %q, want %q", got, wantEnv)
	}
	if got := dep.specOf(t, "plc1").Env; len(got) != 0 {
		t.Fatalf("non-actor env = %q, want none", got)
	}
	if !reflect.DeepEqual(creds.issued, []string{"attacker"}) {
		t.Fatalf("issued = %v, want only the actor", creds.issued)
	}
	if !reflect.DeepEqual(creds.providers, [][]schema.ModelProvider{testProviders}) {
		t.Fatalf("issued providers = %+v, want the actor's chain", creds.providers)
	}
	want := []nftables.NodeEgress{
		egressRule(t, nftables.EgressAllowlist, nil, []string{"172.30.0.1:8090"}),
		egressRule(t, nftables.EgressNone, nil, nil),
	}
	if !reflect.DeepEqual(egress.appliedNodes, want) {
		t.Fatalf("appliedNodes = %+v, want %+v", egress.appliedNodes, want)
	}
	if got := dep.deployed[0].DNS; len(got) != 1 || got[0].String() != "192.0.2.1" {
		t.Fatalf("actor DNS = %v, want the blackhole", got)
	}
}

// TestDeployRevokesActorIdentities checks a deploy clears the scenario's
// stale identities before minting, and teardown revokes them again.
func TestDeployRevokesActorIdentities(t *testing.T) {
	creds := &fakeCredentials{}
	m := actorManager(&fakeDeployer{}, creds, nil)
	if err := m.Deploy(context.Background(), []schema.Node{actorNode()}, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if !reflect.DeepEqual(creds.revoked, []string{testScenarioID}) {
		t.Fatalf("revoked after deploy = %v, want the stale sweep only", creds.revoked)
	}
	if err := m.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() = %v", err)
	}
	if !reflect.DeepEqual(creds.revoked, []string{testScenarioID, testScenarioID}) {
		t.Fatalf("revoked after teardown = %v, want a second revocation", creds.revoked)
	}
}

// TestRedeployActorReissuesIdentity checks a rebuilt actor gets a fresh
// token minted for it.
func TestRedeployActorReissuesIdentity(t *testing.T) {
	creds := &fakeCredentials{}
	nodes := []schema.Node{actorNode()}
	m := actorManager(&fakeDeployer{}, creds, nil)
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if _, err := m.RedeployNode(context.Background(), nodes[0], nodes, nil, nil, Layout{}); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	if !reflect.DeepEqual(creds.issued, []string{"attacker", "attacker"}) {
		t.Fatalf("issued = %v, want one mint per container", creds.issued)
	}
}

// TestDeployActorFailures checks an actor fails its deploy, rolling back,
// when the model proxy is disabled or no token can be minted.
func TestDeployActorFailures(t *testing.T) {
	t.Run("proxy disabled", func(t *testing.T) {
		dep := &fakeDeployer{}
		m := testManager(dep)
		err := m.Deploy(context.Background(), []schema.Node{actorNode()}, nil, nil, Layout{}, nil)
		if err == nil || !strings.Contains(err.Error(), "model proxy") {
			t.Fatalf("Deploy() = %v, want a refusal naming the model proxy", err)
		}
		if len(dep.deployed) != 0 {
			t.Fatalf("deployed = %v, want none", dep.deployed)
		}
	})
	t.Run("mint fails", func(t *testing.T) {
		m := actorManager(&fakeDeployer{}, &fakeCredentials{issueErr: true}, nil)
		err := m.Deploy(context.Background(), []schema.Node{actorNode()}, nil, nil, Layout{}, nil)
		if err == nil || !strings.Contains(err.Error(), "actor identity") {
			t.Fatalf("Deploy() = %v, want an identity failure", err)
		}
	})
}

// TestActorEgress checks an actor's derived egress is the proxy on the host
// loopback when wired, and nothing when the proxy is disabled.
func TestActorEgress(t *testing.T) {
	wired := actorManager(&fakeDeployer{}, &fakeCredentials{}, nil)
	got := wired.egressOf(actorNode())
	if got == nil || got.Mode != schema.EgressAllowlist || !slices.Equal(got.Allow, []string{"127.0.0.1:8090"}) {
		t.Fatalf("egressOf(actor) = %+v", got)
	}
	if got := (&Manager{}).egressOf(actorNode()); got != nil {
		t.Fatalf("egressOf(actor) without a proxy = %+v, want nil", got)
	}
	if got := wired.allowlistHosts(actorNode()); got != nil {
		t.Fatalf("allowlistHosts(actor) = %v, want no name to pin", got)
	}
}
