package dot11

import (
	"math"
	"strings"
	"testing"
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

// TestValidateName bounds SSIDs and mesh IDs to 1-32 config-safe bytes.
func TestValidateName(t *testing.T) {
	if err := validateName("ssid", strings.Repeat("a", 32)); err != nil {
		t.Fatalf("32 bytes = %v", err)
	}
	for _, bad := range []string{"", strings.Repeat("a", 33), "a\"b", "a\nb"} {
		if err := validateName("ssid", bad); err == nil || !strings.Contains(err.Error(), "ssid") {
			t.Errorf("validateName(%q) = %v, want an error naming ssid", bad, err)
		}
	}
}

// TestValidateSecurityKey enforces each mode's key length and alphabet.
func TestValidateSecurityKey(t *testing.T) {
	cases := []struct {
		mode SecurityMode
		key  string
		ok   bool
	}{
		{SecurityOpen, "", true},
		{SecurityOpen, "x", false},
		{SecurityWEP, "abcde", true},
		{SecurityWEP, "abcdefghijklm", true},
		{SecurityWEP, "abcd", false},
		{SecurityWEP, "abcd\x01", false},
		{SecurityWPA2PSK, "12345678", true},
		{SecurityWPA2PSK, strings.Repeat("a", 63), true},
		{SecurityWPA2PSK, "1234567", false},
		{SecurityWPA2PSK, strings.Repeat("a", 64), false},
		{SecurityWPA3SAE, "passwörter", false},
		{SecurityWPA2Enterprise, "", true},
		{SecurityWPA3Enterprise, "x", false},
		{"wpa9", "", false},
	}
	for _, c := range cases {
		if err := validateSecurityKey(c.mode, c.key); (err == nil) != c.ok {
			t.Errorf("validateSecurityKey(%s, %q) = %v, want ok=%v", c.mode, c.key, err, c.ok)
		}
	}
}

// TestSecurityValidate requires the enterprise block exactly for enterprise
// modes.
func TestSecurityValidate(t *testing.T) {
	ent := &EnterpriseSecurity{RadiusServerAddr: "10.0.0.2:1812"}
	cases := []struct {
		sec Security
		ok  bool
	}{
		{Security{Mode: SecurityWPA2Enterprise, Enterprise: ent}, true},
		{Security{Mode: SecurityWPA2Enterprise}, false},
		{Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22", Enterprise: ent}, false},
		{Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22\""}, false},
	}
	for _, c := range cases {
		if err := c.sec.validate(); (err == nil) != c.ok {
			t.Errorf("validate(%+v) = %v, want ok=%v", c.sec, err, c.ok)
		}
	}
}

// openAP is a valid open access point the hostapd tests vary.
func openAP() HostapdConfig {
	return HostapdConfig{SSID: "s", FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen}}
}

// TestHostapdConfigValidate refuses a bad interface or bridge name, both MAC
// lists, an unknown frequency and bad security.
func TestHostapdConfigValidate(t *testing.T) {
	if err := openAP().validate("wlan0"); err != nil {
		t.Fatalf("valid AP = %v", err)
	}
	bad := map[string]struct {
		iface string
		mut   func(*HostapdConfig)
	}{
		"bad iface":         {"wl/an0", func(*HostapdConfig) {}},
		"bridge injection":  {"wlan0", func(c *HostapdConfig) { c.Bridge = "br0\nctrl_interface=/tmp" }},
		"bridge too long":   {"wlan0", func(c *HostapdConfig) { c.Bridge = "bridge-name-too-long" }},
		"both mac lists":    {"wlan0", func(c *HostapdConfig) { c.MACAllowlist = []string{"02:00:00:00:00:01"}; c.MACDenylist = c.MACAllowlist }},
		"6 ghz":             {"wlan0", func(c *HostapdConfig) { c.FrequencyMHz = 5955 }},
		"ssid too long":     {"wlan0", func(c *HostapdConfig) { c.SSID = strings.Repeat("s", 33) }},
		"key under open":    {"wlan0", func(c *HostapdConfig) { c.Security.Passphrase = "x" }},
		"ssid injection":    {"wlan0", func(c *HostapdConfig) { c.SSID = "s\nssid=evil" }},
		"empty ssid":        {"wlan0", func(c *HostapdConfig) { c.SSID = "" }},
		"fractional freq":   {"wlan0", func(c *HostapdConfig) { c.FrequencyMHz = 2412.5 }},
		"enterprise no blk": {"wlan0", func(c *HostapdConfig) { c.Security = Security{Mode: SecurityWPA2Enterprise} }},
	}
	for name, tc := range bad {
		cfg := openAP()
		tc.mut(&cfg)
		if err := cfg.validate(tc.iface); err == nil {
			t.Errorf("%s: validate = nil, want error", name)
		}
	}
}

// mustHostapd renders cfg on wlan0 or fails the test.
func mustHostapd(t *testing.T, cfg HostapdConfig, files hostapdFiles) string {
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
	ent := &EnterpriseSecurity{RadiusServerAddr: "10.0.0.2:1812", RadiusSharedSecret: "radius-secret"}
	cases := map[string]struct {
		freq   float64
		sec    Security
		want   []string
		absent []string
	}{
		"open":     {2412, Security{Mode: SecurityOpen}, []string{"interface=wlan0", "driver=nl80211", "ssid=s", "hw_mode=g", "channel=1"}, []string{"wpa=", "bridge="}},
		"wpa2":     {5180, Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22"}, []string{"hw_mode=a", "channel=36", "wpa=2", "wpa_key_mgmt=WPA-PSK", "rsn_pairwise=CCMP", "wpa_passphrase=hunter22"}, []string{"ieee80211w"}},
		"wpa2 pmf": {2484, Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22", Pmf: true}, []string{"channel=14", "ieee80211w=2"}, nil},
		"wpa3":     {5180, Security{Mode: SecurityWPA3SAE, Passphrase: "hunter22"}, []string{"wpa_key_mgmt=SAE", "ieee80211w=2", "sae_password=hunter22"}, nil},
		"wep":      {2412, Security{Mode: SecurityWEP, Passphrase: "abcde"}, []string{"wep_default_key=0", `wep_key0="abcde"`}, []string{"wpa="}},
		"wpa2 ent": {5180, Security{Mode: SecurityWPA2Enterprise, Enterprise: ent}, []string{"ieee8021x=1", "wpa_key_mgmt=WPA-EAP", "auth_server_addr=10.0.0.2", "auth_server_port=1812", "auth_server_shared_secret=radius-secret"}, []string{"ieee80211w"}},
		"wpa3 ent": {5180, Security{Mode: SecurityWPA3Enterprise, Enterprise: ent}, []string{"wpa_key_mgmt=WPA-EAP-SHA256", "ieee80211w=2"}, nil},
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

// TestRenderHostapdConfRejects refuses invalid configs and RADIUS values that
// would inject directives.
func TestRenderHostapdConfRejects(t *testing.T) {
	ent := func(addr, secret string) Security {
		return Security{Mode: SecurityWPA2Enterprise, Enterprise: &EnterpriseSecurity{RadiusServerAddr: addr, RadiusSharedSecret: secret}}
	}
	cases := map[string]Security{
		"malformed radius addr":   ent("10.0.0.2", "s"),
		"radius addr injection":   ent("10.0.0.2:1812\nx=y", "s"),
		"radius secret injection": ent("10.0.0.2:1812", "s\nx=y"),
		"passphrase injection":    {Mode: SecurityWPA2PSK, Passphrase: "hunter2\nssid=evil"},
		"short passphrase":        {Mode: SecurityWPA2PSK, Passphrase: "short"},
	}
	for name, sec := range cases {
		cfg := openAP()
		cfg.Security = sec
		if _, err := renderHostapdConf("wlan0", cfg, hostapdFiles{}); err == nil {
			t.Errorf("%s: renderHostapdConf = nil error", name)
		}
	}
	if _, err := renderHostapdConf("", openAP(), hostapdFiles{}); err == nil {
		t.Error("empty interface: renderHostapdConf = nil error")
	}
}

// tlsFiles are rendered EAP-TLS paths for the station tests.
var tlsFiles = eapTLSFiles{clientCert: "/w/client.pem", clientKey: "/w/client-key.pem", caCert: "/w/ca.pem"}

// TestRenderWpaSupplicantConfModes renders each station security mode.
func TestRenderWpaSupplicantConfModes(t *testing.T) {
	peap := &EnterpriseSecurity{EAPMethod: EAPMethodPEAPMSCHAPv2, Identity: "alice", Password: "pw"}
	ttls := &EnterpriseSecurity{EAPMethod: EAPMethodTTLSMSCHAPv2, Identity: "alice", Password: "pw"}
	tls := &EnterpriseSecurity{EAPMethod: EAPMethodTLS, Identity: "alice"}
	cases := map[string]struct {
		sec    Security
		files  eapTLSFiles
		want   []string
		absent []string
	}{
		"open":     {Security{Mode: SecurityOpen}, eapTLSFiles{}, []string{`  ssid="s"`, "  scan_ssid=1", "  key_mgmt=NONE"}, []string{"psk"}},
		"wep":      {Security{Mode: SecurityWEP, Passphrase: "abcde"}, eapTLSFiles{}, []string{`  wep_key0="abcde"`, "  key_mgmt=NONE"}, nil},
		"wpa2":     {Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22"}, eapTLSFiles{}, []string{`  psk="hunter22"`, "  key_mgmt=WPA-PSK"}, []string{"ieee80211w"}},
		"wpa2 pmf": {Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22", Pmf: true}, eapTLSFiles{}, []string{"  ieee80211w=2"}, nil},
		"wpa3":     {Security{Mode: SecurityWPA3SAE, Passphrase: "hunter22"}, eapTLSFiles{}, []string{`  sae_password="hunter22"`, "  key_mgmt=SAE", "  ieee80211w=2"}, nil},
		"wpa3 ent": {Security{Mode: SecurityWPA3Enterprise, Enterprise: peap}, eapTLSFiles{}, []string{"  key_mgmt=WPA-EAP-SHA256", "  ieee80211w=2"}, nil},
		"peap":     {Security{Mode: SecurityWPA2Enterprise, Enterprise: peap}, eapTLSFiles{}, []string{"  key_mgmt=WPA-EAP", "  eap=PEAP", `  identity="alice"`, `  password="pw"`, `  phase2="auth=MSCHAPV2"`}, []string{"ieee80211w"}},
		"ttls":     {Security{Mode: SecurityWPA2Enterprise, Enterprise: ttls}, eapTLSFiles{}, []string{"  eap=TTLS"}, nil},
		"tls wpa3": {Security{Mode: SecurityWPA3Enterprise, Enterprise: tls}, tlsFiles, []string{"  ieee80211w=2", "  eap=TLS", `  ca_cert="/w/ca.pem"`, `  client_cert="/w/client.pem"`, `  private_key="/w/client-key.pem"`}, []string{"password"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			conf, err := renderWpaSupplicantConf(StationConfig{SSID: "s", Security: c.sec}, c.files)
			if err != nil {
				t.Fatalf("renderWpaSupplicantConf: %v", err)
			}
			if !strings.HasPrefix(conf, "network={\n") || !strings.HasSuffix(conf, "}\n") {
				t.Fatalf("not one network block:\n%s", conf)
			}
			assertLines(t, conf, c.want, c.absent)
		})
	}
}

// TestRenderWpaSupplicantConfRejects refuses incomplete or injected station
// security.
func TestRenderWpaSupplicantConfRejects(t *testing.T) {
	ent := func(e EnterpriseSecurity) Security { return Security{Mode: SecurityWPA2Enterprise, Enterprise: &e} }
	cases := map[string]struct {
		cfg   StationConfig
		files eapTLSFiles
	}{
		"nil enterprise":     {StationConfig{SSID: "s", Security: Security{Mode: SecurityWPA2Enterprise}}, eapTLSFiles{}},
		"no identity":        {StationConfig{SSID: "s", Security: ent(EnterpriseSecurity{EAPMethod: EAPMethodPEAPMSCHAPv2, Password: "pw"})}, eapTLSFiles{}},
		"no password":        {StationConfig{SSID: "s", Security: ent(EnterpriseSecurity{EAPMethod: EAPMethodTTLSMSCHAPv2, Identity: "a"})}, eapTLSFiles{}},
		"identity injection": {StationConfig{SSID: "s", Security: ent(EnterpriseSecurity{EAPMethod: EAPMethodTLS, Identity: "a\"\n"})}, tlsFiles},
		"password injection": {StationConfig{SSID: "s", Security: ent(EnterpriseSecurity{EAPMethod: EAPMethodPEAPMSCHAPv2, Identity: "a", Password: "p\""})}, eapTLSFiles{}},
		"tls without files":  {StationConfig{SSID: "s", Security: ent(EnterpriseSecurity{EAPMethod: EAPMethodTLS, Identity: "a"})}, eapTLSFiles{clientCert: "/c", clientKey: "/k"}},
		"unknown method":     {StationConfig{SSID: "s", Security: ent(EnterpriseSecurity{EAPMethod: "md5", Identity: "a"})}, eapTLSFiles{}},
		"bad wep key":        {StationConfig{SSID: "s", Security: Security{Mode: SecurityWEP, Passphrase: "wrong-length"}}, eapTLSFiles{}},
		"ssid injection":     {StationConfig{SSID: "s\"", Security: Security{Mode: SecurityOpen}}, eapTLSFiles{}},
		"passphrase quote":   {StationConfig{SSID: "s", Security: Security{Mode: SecurityWPA2PSK, Passphrase: `hunter22"`}}, eapTLSFiles{}},
	}
	for name, c := range cases {
		if _, err := renderWpaSupplicantConf(c.cfg, c.files); err == nil {
			t.Errorf("%s: renderWpaSupplicantConf = nil error", name)
		}
	}
}

// TestRenderWpaSupplicantMeshConf renders SAE and open meshes on their
// frequency.
func TestRenderWpaSupplicantMeshConf(t *testing.T) {
	sae, err := renderWpaSupplicantMeshConf(MeshConfig{MeshID: "backhaul", FrequencyMHz: 5180, Security: Security{Mode: SecurityWPA3SAE, Passphrase: "hunter22"}})
	if err != nil {
		t.Fatalf("sae mesh: %v", err)
	}
	assertLines(t, sae, []string{`  ssid="backhaul"`, "  mode=5", "  frequency=5180", `  sae_password="hunter22"`, "  key_mgmt=SAE"}, nil)
	psk, err := renderWpaSupplicantMeshConf(MeshConfig{MeshID: "backhaul", FrequencyMHz: 2412, Security: Security{Mode: SecurityWPA2PSK, Passphrase: "hunter22"}})
	if err != nil {
		t.Fatalf("psk mesh: %v", err)
	}
	assertLines(t, psk, []string{"  key_mgmt=SAE"}, nil)
	open, err := renderWpaSupplicantMeshConf(MeshConfig{MeshID: "backhaul", FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen}})
	if err != nil {
		t.Fatalf("open mesh: %v", err)
	}
	assertLines(t, open, []string{"  key_mgmt=NONE"}, []string{"sae_password"})
}

// TestRenderWpaSupplicantMeshConfRejects refuses WEP, enterprise, a bad
// frequency and injected values.
func TestRenderWpaSupplicantMeshConfRejects(t *testing.T) {
	ent := &EnterpriseSecurity{EAPMethod: EAPMethodTLS, Identity: "a"}
	cases := map[string]MeshConfig{
		"wep":            {MeshID: "m", FrequencyMHz: 2412, Security: Security{Mode: SecurityWEP, Passphrase: "abcde"}},
		"enterprise":     {MeshID: "m", FrequencyMHz: 2412, Security: Security{Mode: SecurityWPA2Enterprise, Enterprise: ent}},
		"bad frequency":  {MeshID: "m", FrequencyMHz: 2400, Security: Security{Mode: SecurityOpen}},
		"mesh injection": {MeshID: "m\"", FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen}},
		"key injection":  {MeshID: "m", FrequencyMHz: 2412, Security: Security{Mode: SecurityWPA3SAE, Passphrase: "hunter22\n"}},
	}
	for name, cfg := range cases {
		if _, err := renderWpaSupplicantMeshConf(cfg); err == nil {
			t.Errorf("%s: renderWpaSupplicantMeshConf = nil error", name)
		}
	}
}

// TestRenderMACList renders MAC-48s one per line and refuses other notations.
func TestRenderMACList(t *testing.T) {
	got, err := renderMACList([]string{"02:00:00:00:00:01", "02:00:00:00:00:AB"})
	if err != nil || got != "02:00:00:00:00:01\n02:00:00:00:00:AB\n" {
		t.Fatalf("renderMACList = %q, %v", got, err)
	}
	for _, bad := range []string{"not-a-mac", "02:00:00:00:00:00:00:01", "02-00-00-00-00-01", "0200.0000.0001", "02:00:00:00:00:01\n02:00:00:00:00:02"} {
		if _, err := renderMACList([]string{bad}); err == nil {
			t.Errorf("renderMACList(%q) = nil error", bad)
		}
	}
}
