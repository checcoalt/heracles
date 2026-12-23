package schema

import (
	"reflect"
	"testing"
)

// TestExtractSecretsMovesEverySecretOut checks the copy carries the
// placeholder where each non-empty secret was, the map holds the values by
// path, and the original is untouched.
func TestExtractSecretsMovesEverySecretOut(t *testing.T) {
	orig := secretTopology()
	stripped, secrets, err := ExtractSecrets(orig, testConfigKeys)
	if err != nil {
		t.Fatalf("ExtractSecrets: %v", err)
	}
	n := stripped.Nodes[0]
	if want := []string{"TOKEN=" + RedactedSecret, "PLAIN", "EMPTY=", "MODE=fast", "DB_PASSWORD=", "API_KEY=" + RedactedSecret}; !reflect.DeepEqual(n.Env, want) {
		t.Errorf("stripped env = %v, want %v", n.Env, want)
	}
	if got := n.Interfaces[0].Radio.Security.Passphrase; got != RedactedSecret {
		t.Errorf("stripped passphrase = %q, want the placeholder", got)
	}
	if got := n.Interfaces[0].Radio.Security.Enterprise.Identity; got != "user" {
		t.Errorf("stripped identity = %q, want it kept", got)
	}
	want := map[string]string{
		"Nodes[Name=ap].Env[TOKEN#0]":                                                        "t0p",
		"Nodes[Name=ap].Env[API_KEY#0]":                                                      "k",
		"Nodes[Name=ap].Interfaces[Name=wlan0].Radio.Security.Passphrase":                    "psk",
		"Nodes[Name=ap].Interfaces[Name=wlan0].Radio.Security.Enterprise.RadiusSharedSecret": "radius",
		"Nodes[Name=ap].Interfaces[Name=wlan0].Radio.Security.Enterprise.Password":           "pw",
		"Nodes[Name=ap].Interfaces[Name=wlan0].Radio.Security.Enterprise.ClientKey":          "key",
		"Nodes[Name=ap].NetworkDevice.VPN.PrivateKey":                                        "wgkey",
		"Nodes[Name=ap].NetworkDevice.Routing.OSPF.Auth.Key":                                 "ospf",
		"Nodes[Name=ap].NetworkDevice.Routing.BGP.Neighbors[Address=10.0.0.1].Password":      "md5",
		"Nodes[Name=ap].ModelProviders[Name=p].APIKey":                                       "sk",
		"Nodes[Name=ap].Protocols[mqtt/client#0].Config[password]":                           "mqtt-pw",
		"Nodes[Name=ap].Protocols[opcua/client#0].Config[password]":                          "ua-pw",
		"Nodes[Name=ap].Protocols[mqtt/broker#0].Config[users]":                              "op:broker-pw",
	}
	if !reflect.DeepEqual(secrets, want) {
		t.Errorf("secrets = %v\nwant %v", secrets, want)
	}
	if !reflect.DeepEqual(orig, secretTopology()) {
		t.Error("the original was modified")
	}
}

// TestExtractSecretsKeepsExportedAndUnsetSecrets checks a provider key
// marked ExportKey stays in the copy, and a secret already the placeholder
// stays without a value.
func TestExtractSecretsKeepsExportedAndUnsetSecrets(t *testing.T) {
	tp := Topology{Nodes: []Node{{
		Name:           "actor",
		ModelProviders: []ModelProvider{{Name: "shared", APIKey: "sk-shared", ExportKey: true}, {Name: "unset", APIKey: RedactedSecret}},
	}}}
	stripped, secrets, err := ExtractSecrets(tp, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stripped, tp) {
		t.Errorf("stripped = %+v, want unchanged %+v", stripped, tp)
	}
	if len(secrets) != 0 {
		t.Errorf("secrets = %v, want none", secrets)
	}
}

// TestExtractSecretsRepeatedEntries checks a repeated env key and a repeated
// protocol and role each get a path of their own, by occurrence, and list
// entries without identity are keyed by index.
func TestExtractSecretsRepeatedEntries(t *testing.T) {
	tp := Topology{Nodes: []Node{{
		Name: "n",
		Env:  []string{"TOKEN=1", "MODE=x", "TOKEN=2"},
		Protocols: []ProtocolBinding{
			{Protocol: "mqtt", Role: "client", Config: map[string]string{"password": "one"}},
			{Protocol: "mqtt", Role: "client", Config: map[string]string{"password": "two"}},
		},
	}}}
	_, secrets, err := ExtractSecrets(tp, testConfigKeys)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"Nodes[Name=n].Env[TOKEN#0]":                              "1",
		"Nodes[Name=n].Env[TOKEN#1]":                              "2",
		"Nodes[Name=n].Protocols[mqtt/client#0].Config[password]": "one",
		"Nodes[Name=n].Protocols[mqtt/client#1].Config[password]": "two",
	}
	if !reflect.DeepEqual(secrets, want) {
		t.Errorf("secrets = %v, want %v", secrets, want)
	}
	if _, secrets, _ = ExtractSecrets(map[string][]OSPFAuth{"a": {{Key: "k"}}}, nil); !reflect.DeepEqual(secrets, map[string]string{"[a][0].Key": "k"}) {
		t.Errorf("map and index paths = %v", secrets)
	}
	if _, secrets, _ = ExtractSecrets([]*OSPFAuth{{Key: "k"}}, nil); !reflect.DeepEqual(secrets, map[string]string{"[0].Key": "k"}) {
		t.Errorf("pointer entry path = %v", secrets)
	}
}

// TestExtractSecretsRefusesUncopyable checks a value JSON cannot copy is an
// error.
func TestExtractSecretsRefusesUncopyable(t *testing.T) {
	if _, _, err := ExtractSecrets(make(chan int), nil); err == nil {
		t.Fatal("ExtractSecrets(chan) succeeded, want a copy error")
	}
}

// TestFillSecretsRoundTrip checks filling an extracted copy, its nodes
// reordered, gives back the original, and reports what it filled.
func TestFillSecretsRoundTrip(t *testing.T) {
	orig := secretTopology()
	orig.Nodes = append(orig.Nodes, Node{Name: "plc", Env: []string{"TOKEN=plc-token"}})
	stripped, secrets, err := ExtractSecrets(orig, testConfigKeys)
	if err != nil {
		t.Fatal(err)
	}
	stripped.Nodes[0], stripped.Nodes[1] = stripped.Nodes[1], stripped.Nodes[0]
	if n := FillSecrets(&stripped, secrets); n != len(secrets) {
		t.Errorf("filled %d, want %d", n, len(secrets))
	}
	stripped.Nodes[0], stripped.Nodes[1] = stripped.Nodes[1], stripped.Nodes[0]
	if !reflect.DeepEqual(stripped, orig) {
		t.Errorf("filled = %+v\nwant %+v", stripped, orig)
	}
}

// TestFillSecretsLeavesWhatItCannotFill checks a placeholder with no stored
// value stays, and a stored value never replaces a secret set in the
// topology.
func TestFillSecretsLeavesWhatItCannotFill(t *testing.T) {
	const freshKey = "API_KEY=fresh" // gitleaks:allow -- a test fixture
	tp := Topology{Nodes: []Node{{Name: "n", Env: []string{"TOKEN=" + RedactedSecret, freshKey}}}}
	stored := map[string]string{"Nodes[Name=n].Env[API_KEY#0]": "stale", "Nodes[Name=gone].Env[TOKEN#0]": "x"}
	if n := FillSecrets(&tp, stored); n != 0 {
		t.Errorf("filled %d, want 0", n)
	}
	if want := []string{"TOKEN=" + RedactedSecret, freshKey}; !reflect.DeepEqual(tp.Nodes[0].Env, want) {
		t.Errorf("env = %v, want %v", tp.Nodes[0].Env, want)
	}
}

// TestUnsetSecrets checks every secret still the placeholder is named, any
// binding config key included, and set or empty ones are not.
func TestUnsetSecrets(t *testing.T) {
	tp := Topology{Nodes: []Node{{
		Name:          "n",
		Env:           []string{"TOKEN=" + RedactedSecret, "MODE=" + RedactedSecret, "API_KEY=set"},
		Protocols:     []ProtocolBinding{{Protocol: "custom", Role: "client", Config: map[string]string{"anything": RedactedSecret, "host": "h"}}},
		NetworkDevice: &NetworkDeviceConfig{VPN: &VpnConfig{PrivateKey: RedactedSecret}},
	}}}
	want := []string{
		"Nodes[Name=n].Env[TOKEN#0]",
		"Nodes[Name=n].NetworkDevice.VPN.PrivateKey",
		"Nodes[Name=n].Protocols[custom/client#0].Config[anything]",
	}
	if got := UnsetSecrets(tp); !reflect.DeepEqual(got, want) {
		t.Errorf("UnsetSecrets = %v, want %v", got, want)
	}
	if got := UnsetSecrets(secretTopology()); len(got) != 0 {
		t.Errorf("UnsetSecrets(set) = %v, want none", got)
	}
}
