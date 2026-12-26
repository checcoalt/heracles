package scenario

import (
	"slices"
	"strings"
	"testing"
)

// conflict is the decided part of a conflict's problem: its code, and the node or
// bus with the field it is on.
type conflict struct{ code, name, field string }

// onChannel returns the YAML fields of a radio with a channel, unless it is a
// station, which has none of its own.
func onChannel(radio string) string {
	if strings.Contains(radio, "role: station") {
		return radio
	}
	return radio + ", frequency_mhz: 2412"
}

// TestConflictsBetweenNodesAreSaved checks each conflict between nodes, links
// or buses is read as a scenario, and is a deploy problem on the element to
// change.
func TestConflictsBetweenNodesAreSaved(t *testing.T) {
	const wired = `
  - {name: a, image: img, interfaces: [{name: eth1}, {name: eth2}]}
  - {name: b, image: img, interfaces: [{name: eth1}]}
  - {name: c, image: img, interfaces: [{name: eth1}]}
`
	radio := func(name, body string) string {
		return "  - {name: " + name + ", image: img, interfaces: [{name: wlan0, radio: {" + onChannel(body) + "}}]}\n"
	}
	const air = "links: [{endpoints: [{node: ap, iface: wlan0}, {node: sta, iface: wlan0}]}]\n"
	ap := radio("ap", "role: ap, ssid: plant")
	cases := map[string]struct {
		body string
		want []conflict
	}{
		"two interfaces, one mac": {
			"nodes:\n  - {name: a, image: img, interfaces: [{name: eth1, mac: \"02:00:00:00:00:01\"}]}\n  - {name: b, image: img, interfaces: [{name: eth1, mac: \"02:00:00:00:00:01\"}]}\n",
			[]conflict{{CodeMACDuplicate, "b", "eth1"}},
		},
		"two cables, one interface": {
			"nodes:" + wired + "links: [{endpoints: [{node: a, iface: eth1}, {node: b, iface: eth1}]}, {endpoints: [{node: c, iface: eth1}, {node: a, iface: eth1}]}]\n",
			[]conflict{{CodeInterfaceTwoLinks, "a", "eth1"}},
		},
		"a cable to a radio": {
			"nodes:" + wired + ap + "links: [{endpoints: [{node: a, iface: eth1}, {node: ap, iface: wlan0}]}]\n",
			[]conflict{{CodeLinkMediumMismatch, "ap", "wlan0"}},
		},
		"a radio to a cable": {
			"nodes:" + wired + ap + "links: [{endpoints: [{node: ap, iface: wlan0}, {node: a, iface: eth1}]}]\n",
			[]conflict{{CodeLinkMediumMismatch, "ap", "wlan0"}},
		},
		"a conditioned radio link": {
			"nodes:\n" + ap + radio("sta", "role: station, ssid: plant") + "links: [{endpoints: [{node: ap, iface: wlan0}, {node: sta, iface: wlan0}], conditioning: {a_to_b: {delay: 10ms}}}]\n",
			[]conflict{{CodeLinkMediumMismatch, "sta", "wlan0"}},
		},
		"another ssid":          {"nodes:\n" + ap + radio("sta", "role: station, ssid: office") + air, []conflict{{CodeRadioMismatch, "sta", "wlan0"}}},
		"another channel":       {"nodes:\n" + radio("ap", "role: mesh, ssid: plant") + "  - {name: sta, image: img, interfaces: [{name: wlan0, radio: {frequency_mhz: 2437, role: mesh, ssid: plant}}]}\n" + air, []conflict{{CodeRadioMismatch, "sta", "wlan0"}}},
		"an associated station": {"nodes:\n" + ap + radio("sta", "role: station, ssid: plant") + air, nil},
		"another security":      {"nodes:\n" + ap + radio("sta", "role: station, ssid: plant, security: {mode: wpa2-psk, passphrase: longenough}") + air, []conflict{{CodeRadioMismatch, "sta", "wlan0"}}},
		"pmf on one radio":      {"nodes:\n" + radio("ap", "role: ap, ssid: plant, security: {mode: wpa2-psk, passphrase: longenough, pmf: true}") + radio("sta", "role: station, ssid: plant, security: {mode: wpa2-psk, passphrase: longenough}") + air, []conflict{{CodeRadioMismatch, "sta", "wlan0"}}},
		"two access points":     {"nodes:\n" + ap + radio("sta", "role: ap, ssid: plant") + air, []conflict{{CodeRadioMismatch, "sta", "wlan0"}}},
		"a mesh and an ap":      {"nodes:\n" + ap + radio("sta", "role: mesh, ssid: plant") + air, []conflict{{CodeRadioMismatch, "sta", "wlan0"}}},
		"a linked monitor":      {"nodes:\n" + ap + radio("sta", "role: monitor") + air, []conflict{{CodeRadioMismatch, "sta", "wlan0"}}},
		"a linked real radio":   {"nodes:\n" + radio("ap", "role: ap, ssid: plant, port: uplink, security: {mode: wpa2-psk, passphrase: longenough}") + radio("sta", "role: station, ssid: plant, security: {mode: wpa2-psk, passphrase: longenough}") + air, []conflict{{CodeRadioMismatch, "ap", "wlan0"}}},
		"a cable to a CAN interface": {
			canNodes + "links: [{endpoints: [{node: a, iface: eth1}, {node: b, iface: can0}]}]\n",
			[]conflict{{CodeLinkMediumMismatch, "b", "can0"}},
		},
		"a CAN interface to a cable": {
			canNodes + "links: [{endpoints: [{node: b, iface: can0}, {node: a, iface: eth1}]}]\n",
			[]conflict{{CodeLinkMediumMismatch, "b", "can0"}},
		},
		"a CAN interface opposite an address": {
			strings.Replace(canNodes, "{name: eth1}", "{name: eth1, address: 10.0.0.1/24}", 1) + "links: [{endpoints: [{node: a, iface: eth1}, {node: b, iface: can0}]}]\n",
			[]conflict{{CodeLinkMediumMismatch, "b", "can0"}},
		},
		"a wired interface on a bus": {
			canNodes + "buses: [{name: x, members: [{node: a, iface: eth1}, {node: b, iface: can0}]}]\n",
			[]conflict{{CodeLinkMediumMismatch, "a", "eth1"}},
		},
		"two buses, one interface": {
			canNodes + "buses: [{name: x, members: [{node: a, iface: can0}, {node: b, iface: can0}]}, {name: y, members: [{node: a, iface: can0}, {node: c, iface: can0}]}]\n",
			[]conflict{{CodeInterfaceTwoLinks, "a", "can0"}},
		},
		"a resolver that is gone":     {"nodes:\n  - {name: a, image: img, resolver: ns}\n", []conflict{{CodeNameTargetUnresolved, "a", "resolver"}}},
		"a resolver that is no dns":   {"nodes:\n  - {name: a, image: img, resolver: b}\n  - {name: b, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}\n", []conflict{{CodeNameTargetUnresolved, "a", "resolver"}}},
		"a dns record that is broken": {"nodes:\n  - {name: ns, runtime: dns, dns: {records: {hmi: gone, plc: gone}}}\n", []conflict{{CodeNameTargetUnresolved, "ns", "hmi"}, {CodeNameTargetUnresolved, "ns", "plc"}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sc, err := Parse([]byte(tc.body))
			if err != nil {
				t.Fatalf("Parse = %v, want the scenario read", err)
			}
			var got []conflict
			for _, p := range DeployProblems(sc, nil) {
				got = append(got, conflict{p.Code, p.Target.Name, p.Target.Field})
				if !strings.Contains(p.Message, p.Target.Name) || p.Remedy == "" || p.Section == "" {
					t.Errorf("problem %+v lacks its target, remedy or section", p)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("DeployProblems = %+v, want %+v", got, tc.want)
			}
		})
	}
}
