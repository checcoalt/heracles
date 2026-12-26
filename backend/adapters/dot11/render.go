package dot11

import (
	"fmt"
	"math"
	"strings"

	"heracles/backend/schema"
)

// hostapdFiles are the AP files hostapd reads by path.
type hostapdFiles struct {
	accept string
	deny   string
}

// eapTLSFiles are the EAP trust and client files wpa_supplicant reads by path.
type eapTLSFiles struct {
	clientCert string
	clientKey  string
	caCert     string
}

// channel is an 802.11 channel as hostapd names it.
type channel struct {
	hwMode string
	number int
}

// ValidateFrequency reports why freqMHz is not a 2.4 GHz or 5 GHz 802.11
// channel this adapter can configure, or nil.
func ValidateFrequency(freqMHz float64) error {
	_, err := channelFor(freqMHz)
	return err
}

// channelFor maps a carrier frequency to its hw_mode and channel number.
func channelFor(freqMHz float64) (channel, error) {
	if math.IsNaN(freqMHz) || freqMHz != math.Trunc(freqMHz) {
		return channel{}, fmt.Errorf("frequency %g MHz must be a whole number of MHz", freqMHz)
	}
	if freqMHz < 0 || freqMHz > 10000 {
		return channel{}, fmt.Errorf("frequency %g MHz is not a 2.4 GHz or 5 GHz channel", freqMHz)
	}
	f := int(freqMHz)
	switch {
	case f == 2484:
		return channel{hwMode: "g", number: 14}, nil
	case f >= 2412 && f <= 2472 && (f-2412)%5 == 0:
		return channel{hwMode: "g", number: (f-2412)/5 + 1}, nil
	case f >= 5160 && f <= 5885 && f%5 == 0:
		return channel{hwMode: "a", number: (f - 5000) / 5}, nil
	}
	return channel{}, fmt.Errorf("frequency %d MHz is not a 2.4 GHz (2412-2472, 2484) or 5 GHz (5160-5885) channel", f)
}

// renderHostapdConf renders hostapd's configuration for r, an access point on iface;
// it fails when r's frequency is no channel.
func renderHostapdConf(iface string, r schema.Radio, files hostapdFiles) (string, error) {
	ch, err := channelFor(r.FrequencyMHz)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	writeHostapdBase(&sb, iface, r, ch)
	writeHostapdACL(&sb, files)
	writeHostapdSecurity(&sb, r.Security)
	return sb.String(), nil
}

// writeHostapdBase writes the interface, driver, bridge, SSID and channel.
func writeHostapdBase(sb *strings.Builder, iface string, r schema.Radio, ch channel) {
	fmt.Fprintf(sb, "interface=%s\n", iface)
	// Pin the nl80211 driver: a build's default probe may pick wext
	sb.WriteString("driver=nl80211\n")
	if r.Bridge != "" {
		fmt.Fprintf(sb, "bridge=%s\n", r.Bridge)
	}
	fmt.Fprintf(sb, "ssid=%s\n", r.SSID)
	fmt.Fprintf(sb, "hw_mode=%s\n", ch.hwMode)
	fmt.Fprintf(sb, "channel=%d\n", ch.number)
	if r.HiddenSSID {
		sb.WriteString("ignore_broadcast_ssid=1\n")
	}
}

// writeHostapdACL writes the MAC accept or deny file directives.
func writeHostapdACL(sb *strings.Builder, files hostapdFiles) {
	switch {
	case files.accept != "":
		sb.WriteString("macaddr_acl=1\n")
		fmt.Fprintf(sb, "accept_mac_file=%s\n", files.accept)
	case files.deny != "":
		sb.WriteString("macaddr_acl=0\n")
		fmt.Fprintf(sb, "deny_mac_file=%s\n", files.deny)
	}
}

// writeHostapdSecurity writes the mode's directives; the AP relays EAP to
// RADIUS and needs no EAP method of its own.
func writeHostapdSecurity(sb *strings.Builder, sec schema.RadioSecurity) {
	switch sec.Mode {
	case schema.SecurityWEP:
		sb.WriteString("wep_default_key=0\n")
		fmt.Fprintf(sb, "wep_key0=\"%s\"\n", sec.Passphrase)
	case schema.SecurityWPA2PSK:
		sb.WriteString("wpa=2\nwpa_key_mgmt=WPA-PSK\nrsn_pairwise=CCMP\n")
		if sec.Pmf {
			sb.WriteString("ieee80211w=2\n")
		}
		fmt.Fprintf(sb, "wpa_passphrase=%s\n", sec.Passphrase)
	case schema.SecurityWPA3SAE:
		// Not sae_password: hostapd reads options such as |mac= inside its value
		sb.WriteString("wpa=2\nwpa_key_mgmt=SAE\nrsn_pairwise=CCMP\nieee80211w=2\n")
		fmt.Fprintf(sb, "wpa_passphrase=%s\n", sec.Passphrase)
	case schema.SecurityWPA2Enterprise, schema.SecurityWPA3Enterprise:
		sb.WriteString("ieee8021x=1\nwpa=2\n")
		if sec.Mode == schema.SecurityWPA3Enterprise {
			sb.WriteString("wpa_key_mgmt=WPA-EAP-SHA256\nieee80211w=2\n")
		} else {
			sb.WriteString("wpa_key_mgmt=WPA-EAP\n")
		}
		sb.WriteString("rsn_pairwise=CCMP\n")
		host, port, _ := strings.Cut(sec.Enterprise.RadiusServerAddr, ":")
		fmt.Fprintf(sb, "auth_server_addr=%s\nauth_server_port=%s\n", host, port)
		fmt.Fprintf(sb, "auth_server_shared_secret=%s\n", sec.Enterprise.RadiusSharedSecret)
	}
}

// renderWpaSupplicantConf renders the network block of the station r.
func renderWpaSupplicantConf(r schema.Radio, files eapTLSFiles) string {
	var sb strings.Builder
	sb.WriteString("network={\n")
	fmt.Fprintf(&sb, "  ssid=\"%s\"\n", r.SSID)
	// A directed probe, so the station also finds an access point hiding its SSID
	sb.WriteString("  scan_ssid=1\n")
	sec := r.Security
	switch sec.Mode {
	case schema.SecurityOpen:
		sb.WriteString("  key_mgmt=NONE\n")
	case schema.SecurityWEP:
		fmt.Fprintf(&sb, "  wep_key0=\"%s\"\n", sec.Passphrase)
		sb.WriteString("  key_mgmt=NONE\n")
	case schema.SecurityWPA2PSK:
		fmt.Fprintf(&sb, "  psk=\"%s\"\n", sec.Passphrase)
		sb.WriteString("  key_mgmt=WPA-PSK\n")
		if sec.Pmf {
			sb.WriteString("  ieee80211w=2\n")
		}
	case schema.SecurityWPA3SAE:
		fmt.Fprintf(&sb, "  sae_password=\"%s\"\n", sec.Passphrase)
		sb.WriteString("  key_mgmt=SAE\n  ieee80211w=2\n")
	case schema.SecurityWPA2Enterprise, schema.SecurityWPA3Enterprise:
		writeSupplicantEAP(&sb, sec, files)
	}
	sb.WriteString("}\n")
	return sb.String()
}

// writeSupplicantEAP writes a station's 802.1X directives for its EAP method.
func writeSupplicantEAP(sb *strings.Builder, sec schema.RadioSecurity, files eapTLSFiles) {
	// The access point offers one key management per mode (writeHostapdSecurity)
	if sec.Mode == schema.SecurityWPA3Enterprise {
		sb.WriteString("  key_mgmt=WPA-EAP-SHA256\n  ieee80211w=2\n")
	} else {
		sb.WriteString("  key_mgmt=WPA-EAP\n")
	}
	ent := sec.Enterprise
	fmt.Fprintf(sb, "  identity=\"%s\"\n", ent.Identity)
	if files.caCert != "" {
		fmt.Fprintf(sb, "  ca_cert=\"%s\"\n", files.caCert)
	}
	switch ent.EAPMethod {
	case schema.EAPMethodTLS:
		sb.WriteString("  eap=TLS\n")
		fmt.Fprintf(sb, "  client_cert=\"%s\"\n", files.clientCert)
		fmt.Fprintf(sb, "  private_key=\"%s\"\n", files.clientKey)
		return
	case schema.EAPMethodPEAPMSCHAPv2:
		sb.WriteString("  eap=PEAP\n")
	case schema.EAPMethodTTLSMSCHAPv2:
		sb.WriteString("  eap=TTLS\n")
	}
	fmt.Fprintf(sb, "  password=\"%s\"\n", ent.Password)
	sb.WriteString("  phase2=\"auth=MSCHAPV2\"\n")
}

// renderWpaSupplicantMeshConf renders a mode=5 (mesh point) network block for r, with
// the mesh ID in ssid=; its peers authenticate by SAE unless the mesh is open.
func renderWpaSupplicantMeshConf(r schema.Radio) string {
	var sb strings.Builder
	sb.WriteString("network={\n")
	fmt.Fprintf(&sb, "  ssid=\"%s\"\n", r.SSID)
	sb.WriteString("  mode=5\n")
	fmt.Fprintf(&sb, "  frequency=%d\n", int(r.FrequencyMHz))
	if r.Security.Mode == schema.SecurityOpen {
		sb.WriteString("  key_mgmt=NONE\n")
	} else {
		fmt.Fprintf(&sb, "  sae_password=\"%s\"\n", r.Security.Passphrase)
		sb.WriteString("  key_mgmt=SAE\n")
	}
	sb.WriteString("}\n")
	return sb.String()
}
