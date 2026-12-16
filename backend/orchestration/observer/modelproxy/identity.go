package modelproxy

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sync"

	"heracles/backend/schema"
)

// tokenBytes is the entropy of one minted identity token.
const tokenBytes = 32

// Caller identifies who made a model call: the actor node of a running
// scenario.
type Caller struct {
	// Scenario is the scenario id the actor runs in.
	Scenario string
	// Node is the actor node's name within that scenario.
	Node string
}

// Registry maps identity tokens to the routes they were issued for. Deploys
// issue a token into an actor's environment, teardowns revoke the scenario's
// tokens, and the proxy resolves a token on every call.
type Registry struct {
	mu     sync.RWMutex
	routes map[string]*route
	tokens map[Caller]string
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{routes: map[string]*route{}, tokens: map[Caller]string{}}
}

// Issue mints a fresh random token for the actor node of scenario, bound to
// its provider chain, and returns it. The caller's previous token stops
// working, and the new one starts from the chain's first provider. It fails
// when a name is not a single path element (both become record directories)
// or the chain is empty or holds a base URL that is not absolute http(s).
func (r *Registry) Issue(scenario, node string, providers []schema.ModelProvider) (string, error) {
	// Refuse names that could escape the per-caller record directory
	for _, name := range []string{scenario, node} {
		if !isPathElement(name) {
			return "", fmt.Errorf("modelproxy: caller name %q is not a single path element", name)
		}
	}
	c := Caller{Scenario: scenario, Node: node}
	rt, err := newRoute(c, providers)
	if err != nil {
		return "", err
	}
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("modelproxy: mint token: %w", err)
	}
	token := hex.EncodeToString(buf)

	// Replace the caller's previous token, if any
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.routes, r.tokens[c])
	r.routes[token] = rt
	r.tokens[c] = token
	return token, nil
}

// Revoke invalidates every token issued for scenario's nodes; a scenario
// with no tokens is a no-op.
func (r *Registry) Revoke(scenario string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for c, token := range r.tokens {
		if c.Scenario == scenario {
			delete(r.routes, token)
			delete(r.tokens, c)
		}
	}
}

// Resolve returns the caller token was issued for, and false for an unknown
// or revoked token.
func (r *Registry) Resolve(token string) (Caller, bool) {
	rt, ok := r.routeOf(token)
	if !ok {
		return Caller{}, false
	}
	return rt.caller, true
}

// Issued reports whether c holds a live token.
func (r *Registry) Issued(c Caller) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.tokens[c]
	return ok
}

// routeOf returns the route token was issued for, and false for an unknown
// or revoked token.
func (r *Registry) routeOf(token string) (*route, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rt, ok := r.routes[token]
	return rt, ok
}

// isPathElement reports whether name is usable as one directory name: not
// empty, not "." or "..", and free of separators.
func isPathElement(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name
}
