package schema

import (
	"reflect"
	"strings"
	"testing"
)

// secretTopology is one node carrying every kind of secret, next to public
// values of the same structs.
func secretTopology() Topology {
	return Topology{Nodes: []Node{{
		Name: "ap",
		Env:  []string{"TOKEN=t0p", "PLAIN", "EMPTY=", "MODE=fast", "DB_PASSWORD=", "API_KEY=k"},
		Interfaces: []Interface{{
			Name: "wlan0",
			Radio: &Radio{Security: RadioSecurity{
				Mode:       SecurityWPA2Enterprise,
				Passphrase: "psk",
				Enterprise: &EnterpriseSecurity{RadiusSharedSecret: "radius", Password: "pw", ClientKey: "key", Identity: "user"},
			}},
		}},
		NetworkDevice: &NetworkDeviceConfig{
			VPN: &VpnConfig{PrivateKey: "wgkey", Peers: []WireguardPeer{{PublicKey: "pub"}}},
			Routing: &RoutingConfig{
				OSPF: &OSPFConfig{Auth: &OSPFAuth{KeyID: 1, Key: "ospf"}},
				BGP:  &BGPConfig{Neighbors: []BGPNeighbor{{Address: "10.0.0.1", Password: "md5"}, {Address: "10.0.0.2"}}},
			},
		},
		ModelProviders: []ModelProvider{{Name: "p", APIKey: "sk"}},
		Protocols: []ProtocolBinding{
			{Protocol: "mqtt", Role: "client", Config: map[string]string{"host": "broker", "password": "mqtt-pw"}},
			{Protocol: "opcua", Role: "client", Config: map[string]string{"password": "ua-pw", "username": "op"}},
			{Protocol: "mqtt", Role: "broker", Config: map[string]string{"users": "op:broker-pw", "password": ""}},
		},
	}}}
}

// testConfigKeys marks the binding config secrets secretTopology carries,
// as the mqtt and opcua descriptors do.
var testConfigKeys = SecretConfigKeys{
	"mqtt":  {"password": true, "users": true},
	"opcua": {"password": true, "users": true},
}

// TestRedactSecretsHidesEverySecret checks every non-empty tagged secret and
// every non-empty env value with a secret-looking name is replaced in the
// copy, empty secrets and public values stay, and the original is untouched.
func TestRedactSecretsHidesEverySecret(t *testing.T) {
	orig := secretTopology()
	red, err := RedactSecrets(orig, testConfigKeys)
	if err != nil {
		t.Fatalf("RedactSecrets: %v", err)
	}
	n := red.Nodes[0]
	sec := n.Interfaces[0].Radio.Security
	routing := n.NetworkDevice.Routing
	for name, got := range map[string]string{
		"passphrase":     sec.Passphrase,
		"radius":         sec.Enterprise.RadiusSharedSecret,
		"password":       sec.Enterprise.Password,
		"client key":     sec.Enterprise.ClientKey,
		"wireguard":      n.NetworkDevice.VPN.PrivateKey,
		"ospf key":       routing.OSPF.Auth.Key,
		"bgp password":   routing.BGP.Neighbors[0].Password,
		"api key":        n.ModelProviders[0].APIKey,
		"mqtt password":  n.Protocols[0].Config["password"],
		"opcua password": n.Protocols[1].Config["password"],
		"broker users":   n.Protocols[2].Config["users"],
	} {
		if got != RedactedSecret {
			t.Errorf("%s = %q, want redacted", name, got)
		}
	}
	if want := []string{"TOKEN=" + RedactedSecret, "PLAIN", "EMPTY=", "MODE=fast", "DB_PASSWORD=", "API_KEY=" + RedactedSecret}; !reflect.DeepEqual(n.Env, want) {
		t.Errorf("env = %v, want %v", n.Env, want)
	}
	if routing.BGP.Neighbors[1].Password != "" {
		t.Error("an empty secret was redacted")
	}
	if n.Protocols[2].Config["password"] != "" {
		t.Error("an empty binding config secret was redacted")
	}
	if n.Protocols[0].Config["host"] != "broker" || n.Protocols[1].Config["username"] != "op" {
		t.Error("a public binding config value was redacted")
	}
	if sec.Enterprise.Identity != "user" || n.NetworkDevice.VPN.Peers[0].PublicKey != "pub" || routing.OSPF.Auth.KeyID != 1 {
		t.Error("a public value was redacted")
	}
	if !reflect.DeepEqual(orig, secretTopology()) {
		t.Error("the original was modified")
	}
}

// TestRedactSecretsConfigKeysArePerProtocol checks a binding config key is
// redacted only for the protocols that mark it secret, so no catalog keeps
// every config value public.
func TestRedactSecretsConfigKeysArePerProtocol(t *testing.T) {
	bindings := []ProtocolBinding{
		{Protocol: "mqtt", Config: map[string]string{"password": "pw"}},
		{Protocol: "modbus_tcp", Config: map[string]string{"password": "not-a-secret"}},
	}
	red, err := RedactSecrets(bindings, SecretConfigKeys{"mqtt": {"password": true}})
	if err != nil {
		t.Fatal(err)
	}
	if red[0].Config["password"] != RedactedSecret || red[1].Config["password"] != "not-a-secret" {
		t.Errorf("redacted = %+v", red)
	}
	if red, _ = RedactSecrets(bindings, nil); red[0].Config["password"] != "pw" {
		t.Errorf("without keys = %+v, want unchanged", red)
	}
}

// TestSecretEnvName checks which env names mark their value as a secret: a
// secret word as a name part, or a compound one anywhere in the name, in any
// case.
func TestSecretEnvName(t *testing.T) {
	for name, want := range map[string]bool{
		"TOKEN":             true,
		"GITHUB_TOKEN":      true,
		"db_password":       true,
		"DBPASSWORD":        true,
		"MYSQL_ROOT_PASSWD": true,
		"WIFI_PASSPHRASE":   true,
		"CLIENT_SECRET":     true,
		"AWS_ACCESS_KEY":    true,
		"API_KEY":           true,
		"APIKEY":            true,
		"SSH_KEYS":          true,
		"MQTT_PASS":         true,
		"WPA-PSK":           true,
		"app.credentials":   true,
		"PRIVATEKEY":        true,
		"AUTHTOKEN":         true,
		"MODE":              false,
		"PLAIN":             false,
		"MONKEY":            false,
		"KEYBOARD_LAYOUT":   false,
		"PASSIVE":           false,
		"PWD":               false,
		"PATH":              false,
		"":                  false,
	} {
		if got := SecretEnvName(name); got != want {
			t.Errorf("SecretEnvName(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestSecretConfigKeysOf checks only the config fields marked Secret are
// collected, under their protocol.
func TestSecretConfigKeysOf(t *testing.T) {
	protocols := []ProtocolType{
		{ID: "mqtt", Config: []FieldSpec{{Key: "host"}, {Key: "password", Secret: true}, {Key: "users", Secret: true}}},
		{ID: "modbus_tcp", Config: []FieldSpec{{Key: "unit_id"}}},
	}
	want := SecretConfigKeys{"mqtt": {"password": true, "users": true}}
	if got := SecretConfigKeysOf(protocols); !reflect.DeepEqual(got, want) {
		t.Errorf("SecretConfigKeysOf = %v, want %v", got, want)
	}
}

// TestRedactSecretsWalksMaps checks secrets inside map values are redacted.
func TestRedactSecretsWalksMaps(t *testing.T) {
	red, err := RedactSecrets(map[string]OSPFAuth{"a": {KeyID: 1, Key: "k"}}, nil)
	if err != nil || red["a"].Key != RedactedSecret || red["a"].KeyID != 1 {
		t.Fatalf("RedactSecrets(map) = %+v, %v", red, err)
	}
}

// TestRedactSecretsRefusesUncopyable checks a value JSON cannot copy is an
// error.
func TestRedactSecretsRefusesUncopyable(t *testing.T) {
	if _, err := RedactSecrets(make(chan int), nil); err == nil || !strings.Contains(err.Error(), "copy for redaction") {
		t.Fatalf("RedactSecrets(chan) = %v, want a copy error", err)
	}
}

// TestRestoreSecretsRoundTrip checks a redacted copy, edited and reordered,
// gets its secrets back by identity, keeps a changed secret, and leaves
// entries with no counterpart untouched.
func TestRestoreSecretsRoundTrip(t *testing.T) {
	cases := map[string]struct {
		current Topology
		edit    func(*Topology)
		want    func() Topology
	}{
		"unchanged copy restores every secret": {
			current: secretTopology(),
			edit:    func(*Topology) {},
			want:    secretTopology,
		},
		"reordered nodes match by name": {
			current: Topology{Nodes: []Node{{Name: "plc", Env: []string{"K=v"}}, secretTopology().Nodes[0]}},
			edit:    func(tp *Topology) { tp.Nodes[0], tp.Nodes[1] = tp.Nodes[1], tp.Nodes[0] },
			want: func() Topology {
				return Topology{Nodes: []Node{secretTopology().Nodes[0], {Name: "plc", Env: []string{"K=v"}}}}
			},
		},
		"a changed secret is kept": {
			current: secretTopology(),
			edit:    func(tp *Topology) { tp.Nodes[0].Interfaces[0].Radio.Security.Enterprise.Password = "new-pw" },
			want: func() Topology {
				tp := secretTopology()
				tp.Nodes[0].Interfaces[0].Radio.Security.Enterprise.Password = "new-pw"
				return tp
			},
		},
		"a repeated env key keeps each value": {
			current: Topology{Nodes: []Node{{Name: "n", Env: []string{"KEY=1", "OTHER=x", "KEY=2"}}}},
			edit:    func(*Topology) {},
			want: func() Topology {
				return Topology{Nodes: []Node{{Name: "n", Env: []string{"KEY=1", "OTHER=x", "KEY=2"}}}}
			},
		},
		"reordered bindings match by protocol and role": {
			current: secretTopology(),
			edit: func(tp *Topology) {
				p := tp.Nodes[0].Protocols
				p[0], p[2] = p[2], p[0]
			},
			want: func() Topology {
				tp := secretTopology()
				p := tp.Nodes[0].Protocols
				p[0], p[2] = p[2], p[0]
				return tp
			},
		},
		"a repeated protocol and role keeps each binding's secret": {
			current: Topology{Nodes: []Node{{Name: "n", Protocols: []ProtocolBinding{
				{Protocol: "mqtt", Role: "client", Config: map[string]string{"password": "one"}},
				{Protocol: "mqtt", Role: "client", Config: map[string]string{"password": "two"}},
			}}}},
			edit: func(*Topology) {},
			want: func() Topology {
				return Topology{Nodes: []Node{{Name: "n", Protocols: []ProtocolBinding{
					{Protocol: "mqtt", Role: "client", Config: map[string]string{"password": "one"}},
					{Protocol: "mqtt", Role: "client", Config: map[string]string{"password": "two"}},
				}}}}
			},
		},
		"extra entries without identity are left alone": {
			current: Topology{Nodes: []Node{{Name: "r", NetworkDevice: &NetworkDeviceConfig{CustomLines: []string{"a"}}}}},
			edit: func(tp *Topology) {
				tp.Nodes[0].NetworkDevice.CustomLines = append(tp.Nodes[0].NetworkDevice.CustomLines, "b")
			},
			want: func() Topology {
				return Topology{Nodes: []Node{{Name: "r", NetworkDevice: &NetworkDeviceConfig{CustomLines: []string{"a", "b"}}}}}
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			next, err := RedactSecrets(tc.current, testConfigKeys)
			if err != nil {
				t.Fatal(err)
			}
			tc.edit(&next)
			if err := RestoreSecrets(&next, tc.current); err != nil {
				t.Fatalf("RestoreSecrets: %v", err)
			}
			if want := tc.want(); !reflect.DeepEqual(next, want) {
				t.Errorf("restored = %+v\nwant %+v", next, want)
			}
		})
	}
}

// TestRestoreSecretsRefusesAPlaceholderWithoutValue checks a placeholder
// with no current value to put back is an error naming where it is.
func TestRestoreSecretsRefusesAPlaceholderWithoutValue(t *testing.T) {
	current := secretTopology()
	redactedRadio := []Interface{{Name: "w", Radio: &Radio{Security: RadioSecurity{Passphrase: RedactedSecret}}}}
	cases := map[string]struct {
		next     Topology
		wantPath string
	}{
		"new node": {
			Topology{Nodes: []Node{{Name: "new", Interfaces: redactedRadio}}},
			"topology.Nodes[0].Interfaces[0].Radio.Security.Passphrase",
		},
		"new env key": {
			Topology{Nodes: []Node{{Name: "ap", Env: []string{"OTHER=" + RedactedSecret}}}},
			"OTHER",
		},
		"env key on a new node": {
			Topology{Nodes: []Node{{Name: "new", Env: []string{"TOKEN=" + RedactedSecret}}}},
			"TOKEN",
		},
		"one more occurrence than current": {
			Topology{Nodes: []Node{{Name: "ap", Env: []string{"TOKEN=" + RedactedSecret, "TOKEN=" + RedactedSecret}}}},
			"TOKEN",
		},
		"placeholder after a second equals sign": {
			Topology{Nodes: []Node{{Name: "ap", Env: []string{"TOKEN=a=" + RedactedSecret}}}},
			"TOKEN=a",
		},
		"secret under a new block": {
			Topology{Nodes: []Node{{Name: "plc", NetworkDevice: &NetworkDeviceConfig{VPN: &VpnConfig{PrivateKey: RedactedSecret}}}}},
			"VPN.PrivateKey",
		},
		"binding whose role changed": {
			Topology{Nodes: []Node{{Name: "ap", Protocols: []ProtocolBinding{
				{Protocol: "mqtt", Role: "subscriber", Config: map[string]string{"password": RedactedSecret}},
			}}}},
			`Protocols[0].Config["password"]`,
		},
		"config key the current binding lacks": {
			Topology{Nodes: []Node{{Name: "ap", Protocols: []ProtocolBinding{
				{Protocol: "opcua", Role: "client", Config: map[string]string{"users": RedactedSecret}},
			}}}},
			`Config["users"]`,
		},
		"renamed list entry": {
			Topology{Nodes: []Node{{Name: "ap", ModelProviders: []ModelProvider{{Name: "other", APIKey: RedactedSecret}}}}},
			"ModelProviders[0].APIKey",
		},
	}
	current.Nodes = append(current.Nodes, Node{Name: "plc"})
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := RestoreSecrets(&tc.next, current)
			if err == nil || !strings.Contains(err.Error(), tc.wantPath) {
				t.Fatalf("RestoreSecrets() = %v, want an error naming %s", err, tc.wantPath)
			}
		})
	}
}
