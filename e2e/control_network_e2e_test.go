//go:build e2e

// This file covers a network node's own configuration end to end: the
// addresses a router holds on the VLANs of a trunk, and a WireGuard tunnel.
package e2e

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestControlVlanAddressesEndToEnd deploys two routers joined by a trunk, each
// with an address on two of its VLANs, and checks they reach each other on both.
func TestControlVlanAddressesEndToEnd(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-vlan-addresses"
	router := func(name, addr10, addr20 string) *heraclesv1.Node {
		return &heraclesv1.Node{
			Name:    name,
			Runtime: "network",
			Image: &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Packages{
				Packages: &heraclesv1.ImagePackages{Base: "debian:12.15-slim", Apt: []string{"iproute2", "iputils-ping"}},
			}},
			NetworkDevice: &heraclesv1.NetworkDeviceConfig{
				Mode: "router",
				Vlans: []*heraclesv1.VlanRule{{
					Iface: "eth1", Mode: "trunk", VlanIds: []int32{10, 20},
					Addresses: []*heraclesv1.VlanAddress{{VlanId: 10, Address: addr10}, {VlanId: 20, Address: addr20}},
				}},
			},
			Interfaces: []*heraclesv1.Interface{{Name: "eth1"}},
		}
	}
	deployTopology(t, srv, id, &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{
			router("r1", "10.81.10.1/24", "10.81.20.1/24"),
			router("r2", "10.81.10.2/24", "10.81.20.2/24"),
		},
		Links: []*heraclesv1.Link{{
			A: &heraclesv1.Endpoint{Node: "r1", Iface: "eth1"},
			B: &heraclesv1.Endpoint{Node: "r2", Iface: "eth1"},
		}},
	})

	// The sub-interfaces come within a tick of the script's loop
	for _, peer := range []string{"10.81.10.2", "10.81.20.2"} {
		if !waitFor(20*time.Second, time.Second, func() bool {
			return strings.Contains(runShellCommand(t, srv, id, "r1", "ping -c 1 -W 1 "+peer), pingOK)
		}) {
			t.Errorf("r1 never reached %s on its VLAN", peer)
		}
	}
}

// TestControlWireguardTunnelEndToEnd deploys two routers with a WireGuard tunnel
// over their cable, and checks they reach each other inside it and shook hands.
func TestControlWireguardTunnelEndToEnd(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-wireguard"
	r1Key, r1Public := wireguardKeys(t)
	r2Key, r2Public := wireguardKeys(t)
	router := func(name, cable, tunnel, key string, peer *heraclesv1.WireguardPeer) *heraclesv1.Node {
		return &heraclesv1.Node{
			Name:    name,
			Runtime: "network",
			Image: &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Packages{
				Packages: &heraclesv1.ImagePackages{Base: "debian:12.15-slim", Apt: []string{"iproute2", "iptables", "iputils-ping", "wireguard-tools"}},
			}},
			NetworkDevice: &heraclesv1.NetworkDeviceConfig{
				Mode: "router",
				Vpn:  &heraclesv1.VpnConfig{ListenPort: 51820, Address: tunnel, PrivateKey: key, Peers: []*heraclesv1.WireguardPeer{peer}},
			},
			Interfaces: []*heraclesv1.Interface{{Name: "eth1", Address: cable}},
		}
	}
	deployTopology(t, srv, id, &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{
			router("r1", "10.82.0.1/24", "10.200.0.1/24", r1Key,
				&heraclesv1.WireguardPeer{PublicKey: r2Public, AllowedIps: "10.200.0.2/32", Endpoint: "10.82.0.2:51820", PersistentKeepalive: 25}),
			router("r2", "10.82.0.2/24", "10.200.0.2/24", r2Key,
				&heraclesv1.WireguardPeer{PublicKey: r1Public, AllowedIps: "10.200.0.1/32"}),
		},
		Links: []*heraclesv1.Link{{
			A: &heraclesv1.Endpoint{Node: "r1", Iface: "eth1"},
			B: &heraclesv1.Endpoint{Node: "r2", Iface: "eth1"},
		}},
	})

	if !waitFor(20*time.Second, time.Second, func() bool {
		return strings.Contains(runShellCommand(t, srv, id, "r1", "ping -c 1 -W 1 10.200.0.2"), pingOK)
	}) {
		t.Fatalf("r1 never reached r2 through the tunnel:\n%s", runShellCommand(t, srv, id, "r1", "wg show wg0 endpoints; ip addr show wg0"))
	}
	if out := runShellCommand(t, srv, id, "r2", "wg show wg0 endpoints"); !strings.Contains(out, "10.82.0.1:51820") {
		t.Errorf("r2's peer is not r1 over the cable:\n%s", out)
	}
}

// wireguardKeys returns a new WireGuard key pair, private then public, in base64.
func wireguardKeys(t *testing.T) (private, public string) {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generating a key: %v", err)
	}
	return base64.StdEncoding.EncodeToString(key.Bytes()), base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
}
