package modelproxy

import (
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// chain is the provider chain every test token is issued with.
var chain = []schema.ModelProvider{{Name: "p", BaseURL: "http://localhost:11434/v1", Model: "m"}}

// TestRegistryIssueResolve checks a minted token resolves to its caller,
// two mints never collide, and an unknown token resolves to nothing.
func TestRegistryIssueResolve(t *testing.T) {
	reg := NewRegistry()
	attacker := Caller{Scenario: "plant", Node: "attacker"}
	defender := Caller{Scenario: "plant", Node: "defender"}

	t1, err := reg.Issue(attacker.Scenario, attacker.Node, chain)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	t2, err := reg.Issue(defender.Scenario, defender.Node, chain)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if t1 == t2 {
		t.Fatal("two mints returned the same token")
	}
	if len(t1) != 2*tokenBytes {
		t.Fatalf("token length = %d, want %d hex chars", len(t1), 2*tokenBytes)
	}
	if got, ok := reg.Resolve(t1); !ok || got != attacker {
		t.Fatalf("Resolve(t1) = %+v, %v; want %+v", got, ok, attacker)
	}
	if got, ok := reg.Resolve(t2); !ok || got != defender {
		t.Fatalf("Resolve(t2) = %+v, %v; want %+v", got, ok, defender)
	}
	if _, ok := reg.Resolve("not-a-token"); ok {
		t.Fatal("Resolve accepted an unknown token")
	}
	if _, ok := reg.Resolve(""); ok {
		t.Fatal("Resolve accepted an empty token")
	}
}

// TestRegistryReissueReplacesToken checks issuing again for the same caller
// invalidates its previous token.
func TestRegistryReissueReplacesToken(t *testing.T) {
	reg := NewRegistry()
	old, err := reg.Issue("plant", "attacker", chain)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	fresh, err := reg.Issue("plant", "attacker", chain)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if _, ok := reg.Resolve(old); ok {
		t.Fatal("the replaced token still resolves")
	}
	if _, ok := reg.Resolve(fresh); !ok {
		t.Fatal("the fresh token does not resolve")
	}
}

// TestRegistryRevoke checks revoking a scenario drops only its tokens, as
// Issued reports, and revoking an unknown scenario is a no-op.
func TestRegistryRevoke(t *testing.T) {
	reg := NewRegistry()
	gone, _ := reg.Issue("plant", "attacker", chain)
	kept, _ := reg.Issue("other", "attacker", chain)

	reg.Revoke("missing")
	reg.Revoke("plant")
	if _, ok := reg.Resolve(gone); ok {
		t.Fatal("a revoked scenario's token still resolves")
	}
	if _, ok := reg.Resolve(kept); !ok {
		t.Fatal("another scenario's token was revoked")
	}
	if reg.Issued(Caller{Scenario: "plant", Node: "attacker"}) || !reg.Issued(Caller{Scenario: "other", Node: "attacker"}) {
		t.Fatal("Issued disagrees with the revocation")
	}

	// A revoked caller can be issued a new token
	again, err := reg.Issue("plant", "attacker", chain)
	if err != nil {
		t.Fatalf("Issue after revoke: %v", err)
	}
	if _, ok := reg.Resolve(again); !ok {
		t.Fatal("a token issued after revoke does not resolve")
	}
}

// TestRegistryIssueRejects checks Issue refuses caller names that are not a
// single path element (they become record directories) and provider chains
// the proxy could not route, and mints no token for them.
func TestRegistryIssueRejects(t *testing.T) {
	for _, tc := range []struct {
		name      string
		scenario  string
		node      string
		providers []schema.ModelProvider
		want      string
	}{
		{name: "empty scenario", scenario: "", node: "a", providers: chain, want: "path element"},
		{name: "empty node", scenario: "s", node: "", providers: chain, want: "path element"},
		{name: "dot scenario", scenario: ".", node: "a", providers: chain, want: "path element"},
		{name: "dot-dot node", scenario: "s", node: "..", providers: chain, want: "path element"},
		{name: "escaping scenario", scenario: "../escape", node: "a", providers: chain, want: "path element"},
		{name: "nested node", scenario: "s", node: "a/b", providers: chain, want: "path element"},
		{name: "trailing separator", scenario: "s/", node: "a", providers: chain, want: "path element"},
		{name: "empty chain", scenario: "s", node: "a", providers: nil, want: "at least one model provider"},
		{name: "unparsable base URL", scenario: "s", node: "a", providers: []schema.ModelProvider{{Name: "p", BaseURL: "http://[::1"}}, want: "base_url"},
		{name: "relative base URL", scenario: "s", node: "a", providers: []schema.ModelProvider{{Name: "p", BaseURL: "/v1"}}, want: "base_url"},
		{name: "non-http base URL", scenario: "s", node: "a", providers: []schema.ModelProvider{{Name: "p", BaseURL: "ftp://host/v1"}}, want: "base_url"},
		{name: "http to a LAN host", scenario: "s", node: "a", providers: []schema.ModelProvider{{Name: "p", BaseURL: "http://192.168.1.20:8000/v1"}}, want: "allow_insecure_http"},
		{name: "bad URL after a good one", scenario: "s", node: "a", providers: append(slices.Clone(chain), schema.ModelProvider{Name: "q", BaseURL: "x"}), want: "base_url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			if _, err := reg.Issue(tc.scenario, tc.node, tc.providers); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Issue = %v, want %q", err, tc.want)
			}
			if reg.Issued(Caller{Scenario: tc.scenario, Node: tc.node}) {
				t.Fatal("a refused caller holds a token")
			}
		})
	}
}

// TestRegistryIssueAcceptsAnInsecureOptIn checks a provider reached over
// plain http on the LAN is accepted once it opts in.
func TestRegistryIssueAcceptsAnInsecureOptIn(t *testing.T) {
	lan := []schema.ModelProvider{{Name: "lan", BaseURL: "http://192.168.1.20:8000/v1", Model: "m", AllowInsecureHTTP: true}}
	if _, err := NewRegistry().Issue("plant", "attacker", lan); err != nil {
		t.Fatalf("Issue = %v, want the opted-in provider accepted", err)
	}
}
