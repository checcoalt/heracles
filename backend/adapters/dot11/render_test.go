package dot11

import (
	"math"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestChannelFor maps the 2.4 and 5 GHz channels and refuses everything else.
func TestChannelFor(t *testing.T) {
	ok := map[float64]channel{
		2412: {"g", 1}, 2437: {"g", 6}, 2472: {"g", 13}, 2484: {"g", 14},
		5160: {"a", 32}, 5180: {"a", 36}, 5885: {"a", 177},
	}
	for f, want := range ok {
		got, err := channelFor(f)
		if err != nil || got != want {
			t.Errorf("channelFor(%g) = %+v, %v; want %+v", f, got, err, want)
		}
		if err := ValidateFrequency(f); err != nil {
			t.Errorf("ValidateFrequency(%g) = %v", f, err)
		}
	}
	for _, f := range []float64{0, -1, 2400, 2407, 2413, 2477, 2480, 4999, 5000, 5155, 5890, 5955, 2412.5, math.NaN(), math.Inf(1), 1e300} {
		if _, err := channelFor(f); err == nil {
			t.Errorf("channelFor(%g) = nil error", f)
		}
	}
}

// openAP is a valid open access point the hostapd tests vary.
func openAP() schema.Radio {
	return schema.Radio{SSID: "s", FrequencyMHz: 2412, Security: schema.RadioSecurity{Mode: schema.SecurityOpen}}
}

// mustHostapd renders cfg on wlan0 or fails the test.
func mustHostapd(t *testing.T, cfg schema.Radio, files hostapdFiles) string {
	t.Helper()
	conf, err := renderHostapdConf("wlan0", cfg, files)
	if err != nil {
		t.Fatalf("renderHostapdConf: %v", err)
	}
	return conf
}

// assertLines fails unless every want line appears in conf and no absent
// line does.
func assertLines(t *testing.T, conf string, want, absent []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(conf, w+"\n") {
			t.Errorf("config missing %q:\n%s", w, conf)
		}
	}
	for _, a := range absent {
		if strings.Contains(conf, a) {
			t.Errorf("config has %q:\n%s", a, conf)
		}
	}
}

// TestRenderHostapdConfModes renders each security mode's directives.
func TestRenderHostapdConfModes(t *testing.T) {
	ent := &schema.EnterpriseSecurity{RadiusServerAddr: "10.0.0.2:1812", RadiusSharedSecret: "radius-secret"}
	cases := map[string]struct {
		freq   float64
		sec    schema.RadioSecurity
		want   []string
		absent []string
	}{
		"open":     {2412, schema.RadioSecurity{Mode: schema.SecurityOpen}, []string{"interface=wlan0", "driver=nl80211", "ssid=s", "hw_mode=g", "channel=1"}, []string{"wpa=", "bridge="}},
		"wpa2":     {5180, schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "hunter22"}, []string{"hw_mode=a", "channel=36", "wpa=2", "wpa_key_mgmt=WPA-PSK", "rsn_pairwise=CCMP", "wpa_passphrase=hunter22"}, []string{"ieee80211w"}},
		"wpa2 pmf": {2484, schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "hunter22", Pmf: true}, []string{"channel=14", "ieee80211w=2"}, nil},
		"wpa3":     {5180, schema.RadioSecurity{Mode: schema.SecurityWPA3SAE, Passphrase: "hunter22|mac=x"}, []string{"wpa_key_mgmt=SAE", "ieee80211w=2", "wpa_passphrase=hunter22|mac=x"}, nil},
		"wep":      {2412, schema.RadioSecurity{Mode: schema.SecurityWEP, Passphrase: "abcde"}, []string{"wep_default_key=0", `wep_key0="abcde"`}, []string{"wpa="}},
		"wpa2 ent": {5180, schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: ent}, []string{"ieee8021x=1", "wpa_key_mgmt=WPA-EAP", "auth_server_addr=10.0.0.2", "auth_server_port=1812", "auth_server_shared_secret=radius-secret"}, []string{"ieee80211w"}},
		"wpa3 ent": {5180, schema.RadioSecurity{Mode: schema.SecurityWPA3Enterprise, Enterprise: ent}, []string{"wpa_key_mgmt=WPA-EAP-SHA256", "ieee80211w=2"}, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := openAP()
			cfg.FrequencyMHz, cfg.Security = c.freq, c.sec
			assertLines(t, mustHostapd(t, cfg, hostapdFiles{}), c.want, c.absent)
		})
	}
}

// TestRenderHostapdConfOptions renders the bridge, hidden SSID and MAC ACL
// file directives.
func TestRenderHostapdConfOptions(t *testing.T) {
	cfg := openAP()
	cfg.Bridge, cfg.HiddenSSID = "br-ap", true
	assertLines(t, mustHostapd(t, cfg, hostapdFiles{}), []string{"bridge=br-ap", "ignore_broadcast_ssid=1"}, []string{"macaddr_acl"})
	assertLines(t, mustHostapd(t, openAP(), hostapdFiles{accept: "/w/hostapd.accept"}), []string{"macaddr_acl=1", "accept_mac_file=/w/hostapd.accept"}, []string{"deny_mac_file"})
	assertLines(t, mustHostapd(t, openAP(), hostapdFiles{deny: "/w/hostapd.deny"}), []string{"macaddr_acl=0", "deny_mac_file=/w/hostapd.deny"}, []string{"accept_mac_file"})
}

// tlsFiles are rendered EAP-TLS paths for the station tests.
var tlsFiles = eapTLSFiles{clientCert: "/w/client.pem", clientKey: "/w/client-key.pem", caCert: "/w/ca.pem"}

// TestRenderWpaSupplicantConfModes renders each station security mode.
func TestRenderWpaSupplicantConfModes(t *testing.T) {
	peap := &schema.EnterpriseSecurity{EAPMethod: schema.EAPMethodPEAPMSCHAPv2, Identity: "alice", Password: "pw"}
	ttls := &schema.EnterpriseSecurity{EAPMethod: schema.EAPMethodTTLSMSCHAPv2, Identity: "alice", Password: "pw"}
	tls := &schema.EnterpriseSecurity{EAPMethod: schema.EAPMethodTLS, Identity: "alice"}
	cases := map[string]struct {
		sec    schema.RadioSecurity
		files  eapTLSFiles
		want   []string
		absent []string
	}{
		"open":     {schema.RadioSecurity{Mode: schema.SecurityOpen}, eapTLSFiles{}, []string{`  ssid="s"`, "  scan_ssid=1", "  key_mgmt=NONE"}, []string{"psk"}},
		"wep":      {schema.RadioSecurity{Mode: schema.SecurityWEP, Passphrase: "abcde"}, eapTLSFiles{}, []string{`  wep_key0="abcde"`, "  key_mgmt=NONE"}, nil},
		"wpa2":     {schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "hunter22"}, eapTLSFiles{}, []string{`  psk="hunter22"`, "  key_mgmt=WPA-PSK"}, []string{"ieee80211w"}},
		"wpa2 pmf": {schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "hunter22", Pmf: true}, eapTLSFiles{}, []string{"  ieee80211w=2"}, nil},
		"wpa3":     {schema.RadioSecurity{Mode: schema.SecurityWPA3SAE, Passphrase: "hunter22"}, eapTLSFiles{}, []string{`  sae_password="hunter22"`, "  key_mgmt=SAE", "  ieee80211w=2"}, nil},
		"wpa3 ent": {schema.RadioSecurity{Mode: schema.SecurityWPA3Enterprise, Enterprise: peap}, eapTLSFiles{}, []string{"  key_mgmt=WPA-EAP-SHA256", "  ieee80211w=2"}, nil},
		"peap":     {schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: peap}, eapTLSFiles{}, []string{"  key_mgmt=WPA-EAP", "  eap=PEAP", `  identity="alice"`, `  password="pw"`, `  phase2="auth=MSCHAPV2"`}, []string{"ieee80211w"}},
		"ttls":     {schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: ttls}, eapTLSFiles{}, []string{"  eap=TTLS"}, nil},
		"tls wpa3": {schema.RadioSecurity{Mode: schema.SecurityWPA3Enterprise, Enterprise: tls}, tlsFiles, []string{"  ieee80211w=2", "  eap=TLS", `  ca_cert="/w/ca.pem"`, `  client_cert="/w/client.pem"`, `  private_key="/w/client-key.pem"`}, []string{"password"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			conf := renderWpaSupplicantConf(schema.Radio{SSID: "s", Security: c.sec}, c.files)
			if !strings.HasPrefix(conf, "network={\n") || !strings.HasSuffix(conf, "}\n") {
				t.Fatalf("not one network block:\n%s", conf)
			}
			assertLines(t, conf, c.want, c.absent)
		})
	}
}

// TestRenderWpaSupplicantMeshConf renders SAE and open meshes on their
// frequency.
func TestRenderWpaSupplicantMeshConf(t *testing.T) {
	sae := renderWpaSupplicantMeshConf(schema.Radio{SSID: "backhaul", FrequencyMHz: 5180, Security: schema.RadioSecurity{Mode: schema.SecurityWPA3SAE, Passphrase: "hunter22"}})
	assertLines(t, sae, []string{`  ssid="backhaul"`, "  mode=5", "  frequency=5180", `  sae_password="hunter22"`, "  key_mgmt=SAE"}, nil)
	open := renderWpaSupplicantMeshConf(schema.Radio{SSID: "backhaul", FrequencyMHz: 2412, Security: schema.RadioSecurity{Mode: schema.SecurityOpen}})
	assertLines(t, open, []string{"  key_mgmt=NONE"}, []string{"sae_password"})
}
