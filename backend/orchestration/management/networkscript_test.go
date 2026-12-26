package management

import (
	"errors"
	"testing"

	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// TestNetworkScriptIsTheDeploysWithoutSecrets checks the script is the one the
// deploy renders, each secret replaced, and that the caller's device keeps its own.
func TestNetworkScriptIsTheDeploysWithoutSecrets(t *testing.T) {
	device := func(key string) schema.NetworkDeviceConfig {
		return schema.NetworkDeviceConfig{
			Mode: schema.NetworkModeRouter,
			VPN:  &schema.VpnConfig{ListenPort: 51820, Address: "10.99.0.1/24", PrivateKey: key},
			Routing: &schema.RoutingConfig{BGP: &schema.BGPConfig{
				ASN:       65001,
				Neighbors: []schema.BGPNeighbor{{Address: "10.0.0.2", RemoteASN: 65002, Password: key}},
			}},
		}
	}
	saved, redacted := device("s3cret"), device(schema.RedactedSecret)
	got, err := (&Library{}).NetworkScript(saved)
	if err != nil {
		t.Fatalf("NetworkScript: %v", err)
	}
	if want := render.NetworkScript(&redacted); got != want {
		t.Errorf("script = %q, want %q", got, want)
	}
	if saved.VPN.PrivateKey != "s3cret" || saved.Routing.BGP.Neighbors[0].Password != "s3cret" {
		t.Errorf("the device lost its secrets: %+v", saved)
	}
}

// TestNetworkScriptRefusesAnInvalidDevice checks a device a save refuses has no
// script.
func TestNetworkScriptRefusesAnInvalidDevice(t *testing.T) {
	device := schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch, RateLimit: []schema.RateLimitRule{{Iface: "eth1", Rate: "fast"}}}
	if script, err := (&Library{}).NetworkScript(device); !errors.Is(err, ErrInvalidContent) || script != "" {
		t.Fatalf("NetworkScript = %q, %v; want ErrInvalidContent", script, err)
	}
}
