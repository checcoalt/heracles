package deployment

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"heracles/backend/schema"
)

// The environment an actor's agent reads its model endpoint from: the
// OpenAI SDK convention, which every OpenAI-compatible client honours.
const (
	actorBaseURLEnv = "OPENAI_BASE_URL"
	actorAPIKeyEnv  = "OPENAI_API_KEY" // #nosec G101 -- a variable name, not a credential.
)

// hostLoopback names the host in an egress entry: containerView rewrites a
// loopback address to the host's address on the scenario network, and
// applyEgressRules turns an entry aimed there into a host-side hole.
const hostLoopback = "127.0.0.1"

// ActorConfig wires actor nodes to the experiment observer's model proxy.
type ActorConfig struct {
	// ProxyPort is the port the model proxy listens on, on every host
	// address, so each scenario reaches it through its own network gateway.
	ProxyPort int
	// Credentials mints and revokes the identity tokens actors present to
	// the proxy.
	Credentials ActorCredentials
}

// ActorCredentials mints and revokes actor identity tokens. The observer's
// modelproxy.Registry satisfies it; tests supply a fake.
type ActorCredentials interface {
	// Issue mints a token for node of scenarioID bound to its ordered
	// provider chain, replacing any token that node held before.
	Issue(scenarioID, node string, providers []schema.ModelProvider) (string, error)
	// Revoke invalidates every token issued for scenarioID's nodes.
	Revoke(scenarioID string)
}

// errNoModelProxy is the deploy failure of an actor on a backend whose model
// proxy is disabled.
var errNoModelProxy = errors.New("node is an actor but the model proxy is disabled (observer.model_proxy.enabled)")

// actorEgress is an actor's derived egress: the model proxy on the host and
// nothing else. nil when the proxy is disabled, since the deploy then fails
// on the actor's environment anyway.
func (m *Manager) actorEgress() *schema.Egress {
	if m.cfg.Actor == nil {
		return nil
	}
	return &schema.Egress{
		Mode:  schema.EgressAllowlist,
		Allow: []string{hostLoopback + ":" + strconv.Itoa(m.cfg.Actor.ProxyPort)},
	}
}

// actorEnv returns env with the model proxy's base URL and a freshly minted
// identity token for node, replacing any authored value of those two
// variables so an actor can never be pointed past the proxy.
func (m *Manager) actorEnv(node schema.Node, env []string) ([]string, error) {
	if m.cfg.Actor == nil {
		return nil, errNoModelProxy
	}
	gateway, err := m.hostGateway()
	if err != nil {
		return nil, err
	}
	token, err := m.cfg.Actor.Credentials.Issue(m.scenarioID, node.Name, node.ModelProviders)
	if err != nil {
		return nil, fmt.Errorf("issue actor identity: %w", err)
	}
	// Drop authored values of the two wired variables before appending ours
	out := slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return key == actorBaseURLEnv || key == actorAPIKeyEnv
	})
	return append(out,
		actorBaseURLEnv+"=http://"+gateway+":"+strconv.Itoa(m.cfg.Actor.ProxyPort),
		actorAPIKeyEnv+"="+token,
	), nil
}

// revokeActors invalidates every identity this scenario's actors hold. A
// no-op when the model proxy is disabled.
func (m *Manager) revokeActors() {
	if m.cfg.Actor != nil {
		m.cfg.Actor.Credentials.Revoke(m.scenarioID)
	}
}
