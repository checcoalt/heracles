package schema

import (
	"reflect"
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
