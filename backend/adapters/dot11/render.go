package dot11

import (
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"unicode"

	"heracles/backend/adapters/netlink"
)

// HostapdConfig is what an access point broadcasts and accepts.
type HostapdConfig struct {
	// SSID is the network name, 1-32 bytes.
	SSID string
	// FrequencyMHz is the channel's carrier frequency.
	FrequencyMHz float64
	// Security is the network's authentication and encryption.
	Security Security
	// Bridge is an existing bridge hostapd enslaves the AP interface to;
	// empty leaves it unbridged.
	Bridge string
	// HiddenSSID stops beacons from announcing the SSID.
	HiddenSSID bool
	// MACAllowlist admits only these MAC-48 addresses; exclusive with
	// MACDenylist.
	MACAllowlist []string
	// MACDenylist rejects these MAC-48 addresses.
	MACDenylist []string
}

// StationConfig is the network a station associates to.
type StationConfig struct {
	// SSID is the network name, 1-32 bytes.
	SSID string
	// Security is the network's authentication and encryption.
	Security Security
}

// MeshConfig is the 802.11s mesh a radio joins.
type MeshConfig struct {
	// MeshID is the mesh name every peer agrees on, 1-32 bytes.
	MeshID string
	// FrequencyMHz is the channel's carrier frequency.
	FrequencyMHz float64
	// Security is the peering's authentication: open, or SAE for both
	// SecurityWPA2PSK and SecurityWPA3SAE.
	Security Security
}

// SecurityMode selects authentication and encryption; values use the
// scenario's spellings.
type SecurityMode string

const (
	// SecurityOpen is no authentication and no encryption.
	SecurityOpen SecurityMode = "open"
	// SecurityWEP is the obsolete static-key cipher (WEP-40/WEP-104).
	SecurityWEP SecurityMode = "wep"
	// SecurityWPA2PSK is WPA2-Personal with CCMP.
	SecurityWPA2PSK SecurityMode = "wpa2-psk"
	// SecurityWPA3SAE is WPA3-Personal (SAE) with mandatory management-frame
	// protection.
	SecurityWPA3SAE SecurityMode = "wpa3-sae"
	// SecurityWPA2Enterprise is 802.1X/RADIUS authentication per station.
	SecurityWPA2Enterprise SecurityMode = "wpa2-enterprise"
	// SecurityWPA3Enterprise is SecurityWPA2Enterprise with mandatory
	// management-frame protection.
	SecurityWPA3Enterprise SecurityMode = "wpa3-enterprise"
)

// Security is a network's authentication and encryption.
type Security struct {
	// Mode selects the scheme.
	Mode SecurityMode
	// Passphrase is the WEP key or the WPA passphrase; empty for open and
	// enterprise modes.
	Passphrase string
	// Pmf enables management-frame protection under SecurityWPA2PSK.
	Pmf bool
	// Enterprise is the 802.1X/RADIUS block, non-nil iff Mode is an
	// enterprise mode.
	Enterprise *EnterpriseSecurity
}

// EnterpriseSecurity is a network's 802.1X/RADIUS configuration. The AP reads
// the RADIUS fields; the station reads the EAP fields.
type EnterpriseSecurity struct {
	// RadiusServerAddr is the RADIUS server's IPv4 address and port (AP side).
	RadiusServerAddr string
	// RadiusSharedSecret authenticates the AP to the RADIUS server (AP side).
	RadiusSharedSecret string
	// EAPMethod is how the station authenticates (station side).
	EAPMethod EAPMethod
	// Identity is the station's EAP identity (station side).
	Identity string
	// Password is the station's MSCHAPv2 credential (station side).
	Password string
	// ClientCert is the station's PEM certificate under EAPMethodTLS.
	ClientCert string
	// ClientKey is the station's PEM private key under EAPMethodTLS.
	ClientKey string
	// CACert is the PEM CA certificate the station trusts for the EAP server.
	CACert string
}

// EAPMethod is the EAP method a station authenticates with.
type EAPMethod string

const (
	// EAPMethodTLS is EAP-TLS: mutual certificate authentication.
	EAPMethodTLS EAPMethod = "tls"
	// EAPMethodPEAPMSCHAPv2 is PEAP with an inner MSCHAPv2 exchange.
	EAPMethodPEAPMSCHAPv2 EAPMethod = "peap-mschapv2"
	// EAPMethodTTLSMSCHAPv2 is EAP-TTLS with an inner MSCHAPv2 exchange.
	EAPMethodTTLSMSCHAPv2 EAPMethod = "ttls-mschapv2"
)

// maxSSIDBytes is the 802.11 limit on an SSID or mesh ID.
const maxSSIDBytes = 32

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

// validateConfigValue rejects newline, CR, NUL and double quote, which would
// break out of a config line.
func validateConfigValue(field, value string) error {
	if strings.ContainsAny(value, "\n\r\x00\"") {
		return fmt.Errorf("%s must not contain a newline, carriage return, NUL, or double quote", field)
	}
	return nil
}

// validateName checks an SSID or mesh ID: 1-32 bytes of config-safe text.
func validateName(field, name string) error {
	if name == "" || len(name) > maxSSIDBytes {
		return fmt.Errorf("%s must be 1-%d bytes, got %d", field, maxSSIDBytes, len(name))
	}
	return validateConfigValue(field, name)
}

// validateSecurityKey checks key against the length and alphabet mode
// mandates.
func validateSecurityKey(mode SecurityMode, key string) error {
	switch mode {
	case SecurityOpen:
		if key != "" {
			return errors.New("security key must be empty for an open network")
		}
	case SecurityWEP:
		if len(key) != 5 && len(key) != 13 {
			return fmt.Errorf("wep key must be 5 or 13 ASCII characters (wep-40/wep-104), got %d", len(key))
		}
		if !printableASCII(key) {
			return errors.New("wep key must be printable ASCII")
		}
	case SecurityWPA2PSK, SecurityWPA3SAE:
		if len(key) < 8 || len(key) > 63 {
			return fmt.Errorf("wpa passphrase must be 8-63 characters, got %d", len(key))
		}
		if !printableASCII(key) {
			return errors.New("wpa passphrase must be printable ASCII")
		}
	case SecurityWPA2Enterprise, SecurityWPA3Enterprise:
		if key != "" {
			return fmt.Errorf("security key must be empty for %s: authentication is per station via radius, not a shared passphrase", mode)
		}
	default:
		return fmt.Errorf("unknown security mode %q", mode)
	}
	return nil
}

// printableASCII reports whether s holds only printable ASCII, the alphabet
// IEEE 802.11 allows in a passphrase.
func printableASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// enterprise reports whether mode authenticates through 802.1X.
func (m SecurityMode) enterprise() bool {
	return m == SecurityWPA2Enterprise || m == SecurityWPA3Enterprise
}

// validate checks the passphrase against the mode and that Enterprise is set
// exactly for enterprise modes.
func (s Security) validate() error {
	if err := validateConfigValue("security key", s.Passphrase); err != nil {
		return err
	}
	if err := validateSecurityKey(s.Mode, s.Passphrase); err != nil {
		return err
	}
	switch {
	case s.Mode.enterprise() && s.Enterprise == nil:
		return fmt.Errorf("%s requires an enterprise radius configuration", s.Mode)
	case !s.Mode.enterprise() && s.Enterprise != nil:
		return fmt.Errorf("an enterprise configuration is only valid for an enterprise mode, not %s", s.Mode)
	}
	return nil
}

// validate checks everything hostapd would otherwise reject at start for an
// AP on iface.
func (c HostapdConfig) validate(iface string) error {
	if err := netlink.ValidateIfaceName(iface); err != nil {
		return err
	}
	if c.Bridge != "" {
		if err := netlink.ValidateIfaceName(c.Bridge); err != nil {
			return fmt.Errorf("bridge: %w", err)
		}
	}
	if err := validateName("ssid", c.SSID); err != nil {
		return err
	}
	if _, err := channelFor(c.FrequencyMHz); err != nil {
		return err
	}
	if len(c.MACAllowlist) > 0 && len(c.MACDenylist) > 0 {
		return errors.New("hostapd accepts only one of a mac allowlist or a mac denylist, not both")
	}
	return c.Security.validate()
}

// splitRadiusAddr splits a RADIUS host:port into hostapd's two directives.
func splitRadiusAddr(addr string) (host, port string, err error) {
	host, port, err = net.SplitHostPort(addr)
	if err != nil {
		return "", "", fmt.Errorf("radius server address %q: want host:port: %w", addr, err)
	}
	return host, port, nil
}

// renderHostapdConf renders hostapd's configuration for an AP on iface.
func renderHostapdConf(iface string, cfg HostapdConfig, files hostapdFiles) (string, error) {
	if err := cfg.validate(iface); err != nil {
		return "", err
	}
	ch, _ := channelFor(cfg.FrequencyMHz)
	var sb strings.Builder
	writeHostapdBase(&sb, iface, cfg, ch)
	writeHostapdACL(&sb, files)
	if err := writeHostapdSecurity(&sb, cfg.Security); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// writeHostapdBase writes the interface, driver, bridge, SSID and channel.
func writeHostapdBase(sb *strings.Builder, iface string, cfg HostapdConfig, ch channel) {
	fmt.Fprintf(sb, "interface=%s\n", iface)
	// Pin the nl80211 driver: a build's default probe may pick wext
	sb.WriteString("driver=nl80211\n")
	if cfg.Bridge != "" {
		fmt.Fprintf(sb, "bridge=%s\n", cfg.Bridge)
	}
	fmt.Fprintf(sb, "ssid=%s\n", cfg.SSID)
	fmt.Fprintf(sb, "hw_mode=%s\n", ch.hwMode)
	fmt.Fprintf(sb, "channel=%d\n", ch.number)
	if cfg.HiddenSSID {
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
func writeHostapdSecurity(sb *strings.Builder, sec Security) error {
	switch sec.Mode {
	case SecurityWEP:
		sb.WriteString("wep_default_key=0\n")
		fmt.Fprintf(sb, "wep_key0=\"%s\"\n", sec.Passphrase)
	case SecurityWPA2PSK:
		sb.WriteString("wpa=2\nwpa_key_mgmt=WPA-PSK\nrsn_pairwise=CCMP\n")
		if sec.Pmf {
			sb.WriteString("ieee80211w=2\n")
		}
		fmt.Fprintf(sb, "wpa_passphrase=%s\n", sec.Passphrase)
	case SecurityWPA3SAE:
		sb.WriteString("wpa=2\nwpa_key_mgmt=SAE\nrsn_pairwise=CCMP\nieee80211w=2\n")
		fmt.Fprintf(sb, "sae_password=%s\n", sec.Passphrase)
	case SecurityWPA2Enterprise, SecurityWPA3Enterprise:
		ent := sec.Enterprise
		if err := validateConfigValue("radius_server_addr", ent.RadiusServerAddr); err != nil {
			return err
		}
		if err := validateConfigValue("radius_shared_secret", ent.RadiusSharedSecret); err != nil {
			return err
		}
		host, port, err := splitRadiusAddr(ent.RadiusServerAddr)
		if err != nil {
			return err
		}
		sb.WriteString("ieee8021x=1\nwpa=2\n")
		if sec.Mode == SecurityWPA3Enterprise {
			sb.WriteString("wpa_key_mgmt=WPA-EAP-SHA256\nieee80211w=2\n")
		} else {
			sb.WriteString("wpa_key_mgmt=WPA-EAP\n")
		}
		sb.WriteString("rsn_pairwise=CCMP\n")
		fmt.Fprintf(sb, "auth_server_addr=%s\nauth_server_port=%s\n", host, port)
		fmt.Fprintf(sb, "auth_server_shared_secret=%s\n", ent.RadiusSharedSecret)
	}
	return nil
}

// renderWpaSupplicantConf renders one station network block.
func renderWpaSupplicantConf(cfg StationConfig, files eapTLSFiles) (string, error) {
	if err := validateName("ssid", cfg.SSID); err != nil {
		return "", err
	}
	if err := cfg.Security.validate(); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("network={\n")
	fmt.Fprintf(&sb, "  ssid=\"%s\"\n", cfg.SSID)
	// A directed probe, so the station also finds an access point hiding its SSID
	sb.WriteString("  scan_ssid=1\n")
	sec := cfg.Security
	switch sec.Mode {
	case SecurityOpen:
		sb.WriteString("  key_mgmt=NONE\n")
	case SecurityWEP:
		fmt.Fprintf(&sb, "  wep_key0=\"%s\"\n", sec.Passphrase)
		sb.WriteString("  key_mgmt=NONE\n")
	case SecurityWPA2PSK:
		fmt.Fprintf(&sb, "  psk=\"%s\"\n", sec.Passphrase)
		sb.WriteString("  key_mgmt=WPA-PSK\n")
		if sec.Pmf {
			sb.WriteString("  ieee80211w=2\n")
		}
	case SecurityWPA3SAE:
		fmt.Fprintf(&sb, "  sae_password=\"%s\"\n", sec.Passphrase)
		sb.WriteString("  key_mgmt=SAE\n  ieee80211w=2\n")
	case SecurityWPA2Enterprise, SecurityWPA3Enterprise:
		if err := writeSupplicantEAP(&sb, sec.Mode, sec.Enterprise, files); err != nil {
			return "", err
		}
	}
	sb.WriteString("}\n")
	return sb.String(), nil
}

// writeSupplicantEAP writes a station's 802.1X directives for its EAP method.
func writeSupplicantEAP(sb *strings.Builder, mode SecurityMode, ent *EnterpriseSecurity, files eapTLSFiles) error {
	if err := validateConfigValue("identity", ent.Identity); err != nil {
		return err
	}
	if ent.Identity == "" {
		return fmt.Errorf("%s requires a station identity", ent.EAPMethod)
	}
	if ent.CACert != "" && files.caCert == "" {
		return fmt.Errorf("%s requires the configured ca certificate written before rendering", ent.EAPMethod)
	}
	var method string
	switch ent.EAPMethod {
	case EAPMethodPEAPMSCHAPv2, EAPMethodTTLSMSCHAPv2:
		if err := validateConfigValue("password", ent.Password); err != nil {
			return err
		}
		if ent.Password == "" {
			return fmt.Errorf("%s requires a station password", ent.EAPMethod)
		}
		method = "TTLS"
		if ent.EAPMethod == EAPMethodPEAPMSCHAPv2 {
			method = "PEAP"
		}
	case EAPMethodTLS:
		if files.clientCert == "" || files.clientKey == "" || files.caCert == "" {
			return fmt.Errorf("%s requires a client certificate, client key, and ca certificate written before rendering", ent.EAPMethod)
		}
		method = "TLS"
	default:
		return fmt.Errorf("unknown eap method %q", ent.EAPMethod)
	}
	// The access point offers one key management per mode (writeHostapdSecurity)
	if mode == SecurityWPA3Enterprise {
		sb.WriteString("  key_mgmt=WPA-EAP-SHA256\n  ieee80211w=2\n")
	} else {
		sb.WriteString("  key_mgmt=WPA-EAP\n")
	}
	fmt.Fprintf(sb, "  eap=%s\n", method)
	fmt.Fprintf(sb, "  identity=\"%s\"\n", ent.Identity)
	if files.caCert != "" {
		fmt.Fprintf(sb, "  ca_cert=\"%s\"\n", files.caCert)
	}
	if ent.EAPMethod == EAPMethodTLS {
		fmt.Fprintf(sb, "  client_cert=\"%s\"\n", files.clientCert)
		fmt.Fprintf(sb, "  private_key=\"%s\"\n", files.clientKey)
		return nil
	}
	fmt.Fprintf(sb, "  password=\"%s\"\n", ent.Password)
	sb.WriteString("  phase2=\"auth=MSCHAPV2\"\n")
	return nil
}

// renderWpaSupplicantMeshConf renders a mode=5 (mesh point) network block,
// with the mesh ID in ssid= and SAE for either passphrase mode.
func renderWpaSupplicantMeshConf(cfg MeshConfig) (string, error) {
	if err := validateName("mesh id", cfg.MeshID); err != nil {
		return "", err
	}
	if err := cfg.Security.validate(); err != nil {
		return "", err
	}
	if _, err := channelFor(cfg.FrequencyMHz); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("network={\n")
	fmt.Fprintf(&sb, "  ssid=\"%s\"\n", cfg.MeshID)
	sb.WriteString("  mode=5\n")
	fmt.Fprintf(&sb, "  frequency=%d\n", int(cfg.FrequencyMHz))
	switch cfg.Security.Mode {
	case SecurityOpen:
		sb.WriteString("  key_mgmt=NONE\n")
	case SecurityWPA2PSK, SecurityWPA3SAE:
		fmt.Fprintf(&sb, "  sae_password=\"%s\"\n", cfg.Security.Passphrase)
		sb.WriteString("  key_mgmt=SAE\n")
	default:
		return "", fmt.Errorf("%s is not valid for a mesh network", cfg.Security.Mode)
	}
	sb.WriteString("}\n")
	return sb.String(), nil
}

// renderMACList renders one validated MAC-48 per line, hostapd's ACL file
// format.
func renderMACList(macs []string) (string, error) {
	var sb strings.Builder
	for _, mac := range macs {
		if err := validateConfigValue("mac address", mac); err != nil {
			return "", err
		}
		// net.ParseMAC also accepts EUI-64 and dash or dot notations, which hostapd does not
		hw, err := net.ParseMAC(mac)
		if err != nil || len(hw) != 6 || hw.String() != strings.ToLower(mac) {
			return "", fmt.Errorf("invalid mac address %q: want a MAC-48 in colon-hex notation", mac)
		}
		fmt.Fprintf(&sb, "%s\n", mac)
	}
	return sb.String(), nil
}
