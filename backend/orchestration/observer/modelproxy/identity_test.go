package modelproxy

import (
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// chain is the provider chain every test token is issued with.
var chain = []schema.ModelProvider{{Name: "p", BaseURL: "http://localhost:11434/v1", Model: "m"}}

// TestRegistryIssue checks a minted token resolves to its caller,
// two mints never collide, and an unknown token resolves to nothing.
func TestRegistryIssuerouteOf(t *testing.T) {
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
	if got, ok := reg.routeOf(t1); !ok || got.caller != attacker {
		t.Fatalf("routeOf(t1) = %+v, %v; want %+v", got, ok, attacker)
	}
	if got, ok := reg.routeOf(t2); !ok || got.caller != defender {
		t.Fatalf("routeOf(t2) = %+v, %v; want %+v", got, ok, defender)
	}
	if _, ok := reg.routeOf("not-a-token"); ok {
		t.Fatal("routeOf accepted an unknown token")
	}
	if _, ok := reg.routeOf(""); ok {
		t.Fatal("routeOf accepted an empty token")
	}
}

// TestRegistryReissueKeepsToken checks issuing again for the same caller gives the token it
// holds, now bound to the new providers and starting from the first of them.
func TestRegistryReissueKeepsToken(t *testing.T) {
	reg := NewRegistry()
	first, err := reg.Issue("plant", "attacker", chain)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	before, _ := reg.routeOf(first)
	before.report(0, failed, 1)
	second, err := reg.Issue("plant", "attacker", []schema.ModelProvider{{Name: "other", BaseURL: "https://other"}})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if second != first {
		t.Fatal("issuing again replaced the token, which the node's old container still holds")
	}
	rt, ok := reg.routeOf(first)
	if !ok {
		t.Fatal("the token does not resolve")
	}
	if index, up := rt.current(); index != 0 || up.Name != "other" {
		t.Fatalf("current = %d %q, want the first of the new providers", index, up.Name)
	}
}

// TestRegistryRevoke checks revoking a scenario drops only its tokens,
// and revoking an unknown scenario is a no-op.
func TestRegistryRevoke(t *testing.T) {
	reg := NewRegistry()
	gone, _ := reg.Issue("plant", "attacker", chain)
	kept, _ := reg.Issue("other", "attacker", chain)

	reg.Revoke("missing")
	reg.Revoke("plant")
	if _, ok := reg.routeOf(gone); ok {
		t.Fatal("a revoked scenario's token still resolves")
	}
	if _, ok := reg.routeOf(kept); !ok {
		t.Fatal("another scenario's token was revoked")
	}

	// A revoked caller is issued a new token
	again, err := reg.Issue("plant", "attacker", chain)
	if err != nil {
		t.Fatalf("Issue after revoke: %v", err)
	}
	if _, ok := reg.routeOf(again); !ok || again == gone {
		t.Fatal("a caller issued again after revoke needs a new token that resolves")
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
			if len(reg.tokens) != 0 {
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
