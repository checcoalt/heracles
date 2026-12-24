package scenario

import (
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
		{"no method", with(peap, func(r *rawEnterpriseSecurity) { r.EAPMethod = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "eap_method is required"},
		{"tls with password", with(tls, func(r *rawEnterpriseSecurity) { r.Password = "p" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "password is not valid"},
		{"tls without cert", with(tls, func(r *rawEnterpriseSecurity) { r.ClientCert = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "client_cert is required"},
		{"tls without key", with(tls, func(r *rawEnterpriseSecurity) { r.ClientKey = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "client_key is required"},
		{"tls without ca", with(tls, func(r *rawEnterpriseSecurity) { r.CACert = "" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "ca_cert is required"},
		{"peap without password", with(peap, func(r *rawEnterpriseSecurity) { r.Password = "" }), schema.SecurityWPA3Enterprise, schema.RadioRoleStation, "password is required"},
		{"peap with cert", with(peap, func(r *rawEnterpriseSecurity) { r.ClientCert = "c" }), schema.SecurityWPA3Enterprise, schema.RadioRoleStation, "not valid for eap_method"},
		{"md5", with(peap, func(r *rawEnterpriseSecurity) { r.EAPMethod = "md5" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "derives no key"},
		{"leap", with(peap, func(r *rawEnterpriseSecurity) { r.EAPMethod = "leap" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "never implemented a LEAP"},
		{"sim", with(peap, func(r *rawEnterpriseSecurity) { r.EAPMethod = "eap-sim" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "no OT relevance"},
		{"unknown", with(peap, func(r *rawEnterpriseSecurity) { r.EAPMethod = "pwd" }), schema.SecurityWPA2Enterprise, schema.RadioRoleStation, "unknown eap_method"},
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

// TestSameScheme checks a link's two ends must share the mode and PMF, and
// nothing else: credentials are each end's own.
func TestSameScheme(t *testing.T) {
	ap := schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: &schema.EnterpriseSecurity{RadiusServerAddr: "r:1", RadiusSharedSecret: "s"}}
	sta := schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: &schema.EnterpriseSecurity{EAPMethod: schema.EAPMethodTLS, Identity: "id"}}
	if !sameScheme(ap, sta) {
		t.Error("an access point and its station differ")
	}
	if !sameScheme(schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1"}, schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "wrongpass"}) {
		t.Error("two passphrases under one mode differ")
	}
	if sameScheme(schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Pmf: true}, schema.RadioSecurity{Mode: schema.SecurityWPA2PSK}) {
		t.Error("pmf on one end only matches")
	}
	if sameScheme(ap, schema.RadioSecurity{Mode: schema.SecurityWPA2PSK}) {
		t.Error("different modes match")
	}
}
