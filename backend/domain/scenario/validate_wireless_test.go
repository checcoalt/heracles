package scenario

import (
	"fmt"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestRadioValidateNamesAndChannel refuses a bridge name the kernel would not
// accept, an SSID over 32 bytes, and a frequency that is not a 2.4 or 5 GHz
// channel. The radio's own name is its interface's (TestInterfaceValidate).
func TestRadioValidateNamesAndChannel(t *testing.T) {
	base := rawRadio{Role: "ap", SSID: "net", FrequencyMHz: 2412, Bridge: "br-ap"}
	if _, err := base.validate(); err != nil {
		t.Fatalf("valid radio = %v", err)
	}
	cases := map[string]struct {
		mut  func(*rawRadio)
		want string
	}{
		"bridge injection": {func(r *rawRadio) { r.Bridge = "br0\nctrl_interface=/tmp" }, "bridge"},
		"ssid too long":    {func(r *rawRadio) { r.SSID = strings.Repeat("s", 33) }, "ssid"},
		"6 ghz":            {func(r *rawRadio) { r.FrequencyMHz = 5955 }, "frequency_mhz"},
		"not a channel":    {func(r *rawRadio) { r.FrequencyMHz = 2400 }, "frequency_mhz"},
		"fractional":       {func(r *rawRadio) { r.FrequencyMHz = 2412.5 }, "frequency_mhz"},
		// hostapd reads its MAC list files in colon-hex only
		"dashed allowlist mac": {func(r *rawRadio) { r.MACAllowlist = []string{"02-00-00-00-00-01"} }, "mac_allowlist"},
		"dotted denylist mac":  {func(r *rawRadio) { r.MACDenylist = []string{"0200.0000.0001"} }, "mac_denylist"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := base
			c.mut(&r)
			if _, err := r.validate(); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("validate = %v, want an error naming %s", err, c.want)
			}
		})
	}
}

// TestSaveRefusesWhatTheRadioDaemonsRefuse checks a value hostapd or wpa_supplicant
// would refuse is refused with its node, its interface, its field and the reason, never
// with the value of a secret.
func TestSaveRefusesWhatTheRadioDaemonsRefuse(t *testing.T) {
	const (
		text = "newline, carriage return, NUL, or double quote"
		long = "at most 253 bytes"
	)
	psk := func(mode, key string) string {
		return fmt.Sprintf("role: ap, ssid: net, security: {mode: %s, passphrase: %q}", mode, key)
	}
	radius := func(secret string) string {
		return fmt.Sprintf(`role: ap, ssid: net, security: {mode: wpa2-enterprise, enterprise: {radius_server_addr: "10.0.0.2:1812", radius_shared_secret: %q}}`, secret)
	}
	peap := func(identity, password string) string {
		return fmt.Sprintf(`role: station, ssid: net, security: {mode: wpa2-enterprise, enterprise: {eap_method: peap-mschapv2, identity: %q, password: %q}}`, identity, password)
	}
	cases := map[string]struct{ radio, field, reason string }{
		"wpa2 passphrase with an accent":        {psk("wpa2-psk", "exampl\u00e9-key"), "passphrase", "printable ASCII"},
		"wpa2 passphrase with a quote":          {psk("wpa2-psk", `example"key`), "passphrase", text},
		"wpa3 passphrase with a control":        {psk("wpa3-sae", "example\x01key"), "passphrase", "printable ASCII"},
		"wpa3 passphrase with a newline":        {psk("wpa3-sae", "example\nkey"), "passphrase", text},
		"wep key with an accent":                {psk("wep", "exa\u00e9"), "key", "printable ASCII"},
		"ssid with a quote":                     {`role: ap, ssid: 'n"et'`, "ssid", text},
		"radius secret with a newline":          {radius("example\nssid=x"), "radius_shared_secret", text},
		"radius secret with a quote":            {radius(`example"s`), "radius_shared_secret", text},
		"radius secret too long":                {radius(strings.Repeat("x", 254)), "radius_shared_secret", long},
		"identity with a quote":                 {peap(`example"id`, "example"), "identity", text},
		"identity too long":                     {peap(strings.Repeat("x", 254), "example"), "identity", long},
		"password with a carriage return":       {peap("id", "example\r"), "password", text},
		"password too long":                     {peap("id", strings.Repeat("x", 254)), "password", long},
		"mesh with wpa2-psk, which has no mesh": {"role: mesh, ssid: net, security: {mode: wpa2-psk, passphrase: example-key}", "wpa2-psk", "not valid for role mesh"},
		"bridge to a wired interface":           {"role: ap, ssid: net, bridge: eth1", "bridge", "is an interface"},
		"bridge to the radio itself":            {"role: ap, ssid: net, bridge: wlan0", "bridge", "is an interface"},
		"bridge to the management interface":    {"role: ap, ssid: net, bridge: eth0", "bridge", "is an interface"},
		"bridge to the loopback":                {"role: ap, ssid: net, bridge: lo", "bridge", "is an interface"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte("nodes:\n  - {name: air-1, image: img, interfaces: [{name: wlan0, radio: {frequency_mhz: 2412, " + c.radio + "}}, {name: eth1}]}\n"))
			if err == nil {
				t.Fatal("Parse accepted it")
			}
			for _, want := range []string{`"air-1"`, `"wlan0"`, c.field, c.reason} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Parse = %v, want it to say %s", err, want)
				}
			}
			if strings.Contains(err.Error(), "exampl") || strings.Contains(err.Error(), "xxxx") {
				t.Errorf("Parse = %v, which shows the value", err)
			}
		})
	}
	for name, radio := range map[string]string{
		"the longest credentials":     peap(strings.Repeat("x", 253), strings.Repeat("x", 253)),
		"credentials with an accent":  peap("op\u00e9rateur", "caf\u00e9"),
		"a passphrase of every sort":  psk("wpa3-sae", "a b#c|mac='~"),
		"a bridge the node will have": "role: ap, ssid: net, bridge: br0",
	} {
		if _, err := Parse([]byte("nodes:\n  - {name: air-1, image: img, interfaces: [{name: wlan0, radio: {frequency_mhz: 2412, " + radio + "}}]}\n")); err != nil {
			t.Errorf("%s: Parse = %v", name, err)
		}
	}
}

// TestBridgeIsNoInterfaceTheNodeMakes checks an access point of a network node is
// bridged to a bridge of the node or a new one, never to a tunnel, a VLAN's
// sub-interface or a VRRP instance, which are no bridges.
func TestBridgeIsNoInterfaceTheNodeMakes(t *testing.T) {
	const router = `mode: router, vpn: {listen_port: 51820, address: 10.9.0.1/24, private_key: k},
      vlans: [{iface: eth1, mode: trunk, vlan_ids: [10], addresses: [{vlan_id: 10, address: 10.0.10.1/24}]}],
      routing: {vrrp: [{vrid: 7, iface: eth1, priority: 100, virtual_ips: [10.0.0.254/24]}]}`
	for _, c := range []struct {
		device, bridge string
		ok             bool
	}{
		{router, "wg0", false},
		{router, "eth1.10", false},
		{router, "vrrp4-7", false},
		{router, "br-lan", true},
		{"mode: switch", "br0", true},
	} {
		_, err := Parse([]byte(`
nodes:
  - name: gw
    runtime: network
    image: {packages: {apt: [iproute2]}}
    interfaces: [{name: eth1, address: 10.0.0.1/24}, {name: wlan0, radio: {role: ap, ssid: net, frequency_mhz: 2412, bridge: ` + c.bridge + `}}]
    network_device: {` + c.device + "}\n"))
		if c.ok && err != nil || !c.ok && (err == nil || !strings.Contains(err.Error(), "is an interface")) {
			t.Errorf("bridge %s: Parse = %v, want ok=%v", c.bridge, err, c.ok)
		}
	}
}

// TestRawEnterpriseSecurityValidateRejects checks every refusal of an
// 802.1X block, each for its own reason: an access point's block holds only
// its RADIUS settings, a station's only its own credentials.
func TestRawEnterpriseSecurityValidateRejects(t *testing.T) {
	ap := rawEnterpriseSecurity{RadiusServerAddr: "10.0.0.2:1812", RadiusSharedSecret: "s"}
	tls := rawEnterpriseSecurity{Identity: "id", EAPMethod: "tls", ClientCert: "c", ClientKey: "k", CACert: "ca"}
	peap := rawEnterpriseSecurity{Identity: "id", EAPMethod: "peap-mschapv2", Password: "p"}
	with := func(base rawEnterpriseSecurity, edit func(*rawEnterpriseSecurity)) *rawEnterpriseSecurity {
		edit(&base)
		return &base
	}
	cases := []struct {
		name   string
		re     *rawEnterpriseSecurity
		mode   schema.SecurityMode
		role   schema.RadioRole
		reason string
	}{
		{"missing block", nil, schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "requires an enterprise block"},
		{"block on psk", &tls, schema.SecurityWPA2PSK, schema.RadioRoleStation, "only valid for"},
		{"ap without radius", with(ap, func(r *rawEnterpriseSecurity) { r.RadiusServerAddr = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "radius_server_addr is required"},
		{"radius without port", with(ap, func(r *rawEnterpriseSecurity) { r.RadiusServerAddr = "10.0.0.2" }), schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "port \"\" must be"},
		{"radius over ipv6", with(ap, func(r *rawEnterpriseSecurity) { r.RadiusServerAddr = "[fd00::1]:1812" }), schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "not an IPv4 address"},
		{"radius by name", with(ap, func(r *rawEnterpriseSecurity) { r.RadiusServerAddr = "radius:1812" }), schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "not an IPv4 address"},
		{"radius port out of range", with(ap, func(r *rawEnterpriseSecurity) { r.RadiusServerAddr = "10.0.0.2:99999" }), schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "port"},
		{"ap without secret", with(ap, func(r *rawEnterpriseSecurity) { r.RadiusSharedSecret = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "radius_shared_secret is required"},
		{"ap with a station credential", with(ap, func(r *rawEnterpriseSecurity) { r.Identity = "id" }), schema.SecurityWPA2Enterprise, schema.RadioRoleAP, "only relays EAP"},
		{"station with radius", with(peap, func(r *rawEnterpriseSecurity) { r.RadiusServerAddr = "10.0.0.2:1812" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "belong to the access point"},
		{"no identity", with(tls, func(r *rawEnterpriseSecurity) { r.Identity = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "identity is required"},
		{"no method", with(peap, func(r *rawEnterpriseSecurity) { r.EAPMethod = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "unknown eap_method"},
		{"tls with password", with(tls, func(r *rawEnterpriseSecurity) { r.Password = "p" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "password is not valid"},
		{"tls without cert", with(tls, func(r *rawEnterpriseSecurity) { r.ClientCert = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "client_cert is required"},
		{"tls without key", with(tls, func(r *rawEnterpriseSecurity) { r.ClientKey = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "client_key is required"},
		{"tls without ca", with(tls, func(r *rawEnterpriseSecurity) { r.CACert = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "ca_cert is required"},
		{"peap without password", with(peap, func(r *rawEnterpriseSecurity) { r.Password = "" }), schema.SecurityWPA3Enterprise, schema.RadioRoleStation, "password is required"},
		{"peap with cert", with(peap, func(r *rawEnterpriseSecurity) { r.ClientCert = "c" }), schema.SecurityWPA3Enterprise, schema.RadioRoleStation, "not valid for eap_method"},
		{"md5", with(peap, func(r *rawEnterpriseSecurity) { r.EAPMethod = "md5" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "unknown eap_method"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateEnterprise(tc.re, tc.mode, tc.role); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("err = %v, want one containing %q", err, tc.reason)
			}
		})
	}
	if got, err := validateEnterprise(&ap, schema.SecurityWPA2Enterprise, schema.RadioRoleAP); err != nil || got.RadiusServerAddr != ap.RadiusServerAddr || got.EAPMethod != "" {
		t.Fatalf("valid ap block = %+v, %v", got, err)
	}
	if got, err := validateEnterprise(&tls, schema.SecurityWPA2Enterprise, schema.RadioRoleStation); err != nil || got.EAPMethod != schema.EAPMethodTLS {
		t.Fatalf("valid tls block = %+v, %v", got, err)
	}
	if got, err := validateEnterprise((*rawEnterpriseSecurity)(nil), schema.SecurityWPA2PSK, schema.RadioRoleStation); err != nil || got != nil {
		t.Fatalf("no block on psk = %+v, %v", got, err)
	}
}

// TestPasswordEAPAllowsServerCA checks a password EAP method keeps the
// station's CA certificate, which pins the server it trusts.
func TestPasswordEAPAllowsServerCA(t *testing.T) {
	for _, method := range []schema.EAPMethod{"peap-mschapv2", "ttls-mschapv2"} {
		raw := &rawEnterpriseSecurity{Identity: "operator", Password: "pw", EAPMethod: method, CACert: "dedicated-ca"}
		security, err := validateEnterprise(raw, schema.SecurityWPA2Enterprise, schema.RadioRoleStation)
		if err != nil || security.CACert != raw.CACert {
			t.Fatalf("%s server trust was lost: %+v, %v", method, security, err)
		}
	}
}
