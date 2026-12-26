package scenario

import (
	"errors"
	"fmt"
	"strings"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// maxSSIDBytes is 802.11's limit on an SSID or mesh ID; maxCredentialBytes is what a
// RADIUS attribute carries, well within the config line the daemons read.
const (
	maxSSIDBytes       = 32
	maxCredentialBytes = 253
)

// validateDaemonText checks the value of field is 1 to limit bytes that stay one value
// on a line of a hostapd or wpa_supplicant config. The error never holds the value,
// which may be a secret.
func validateDaemonText(field, value string, limit int) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len(value) > limit {
		return fmt.Errorf("%s must be at most %d bytes, got %d", field, limit, len(value))
	}
	if strings.ContainsAny(value, "\n\r\x00\"") {
		return fmt.Errorf("%s must not contain a newline, carriage return, NUL, or double quote", field)
	}
	return nil
}

// validate checks a wireless interface's radio (role, channel, SSID,
// security, bridge, MAC lists) and returns it as a schema.Radio, or an error
// naming the first invalid field. A monitor radio may set no ssid or security.
func (rr rawRadio) validate() (schema.Radio, error) {
	role := schema.RadioRole(rr.Role)
	if !role.Valid() {
		return schema.Radio{}, fmt.Errorf("unknown role %q; want ap, station, monitor, or mesh", rr.Role)
	}
	if role == schema.RadioRoleMonitor {
		if rr.SSID != "" {
			return schema.Radio{}, fmt.Errorf("ssid is not valid for role monitor, got %q", rr.SSID)
		}
		if rr.Security != nil {
			return schema.Radio{}, errors.New("security is not valid for role monitor")
		}
	} else if err := validateDaemonText("ssid", rr.SSID, maxSSIDBytes); err != nil {
		return schema.Radio{}, err
	}
	// Channel, bridge and AP-only options.
	if role == schema.RadioRoleStation {
		if rr.FrequencyMHz != 0 {
			return schema.Radio{}, errors.New("frequency_mhz is not valid for role station: it follows its access point's channel")
		}
	} else if err := dot11.ValidateFrequency(rr.FrequencyMHz); err != nil {
		return schema.Radio{}, fmt.Errorf("frequency_mhz: %w", err)
	}
	if rr.Bridge != "" && role != schema.RadioRoleAP {
		return schema.Radio{}, fmt.Errorf("bridge is only valid for role ap, got role %q", rr.Role)
	}
	if rr.Bridge != "" {
		if err := netlink.ValidateIfaceName(rr.Bridge); err != nil {
			return schema.Radio{}, fmt.Errorf("bridge: %w", err)
		}
	}
	if rr.HiddenSSID && role != schema.RadioRoleAP {
		return schema.Radio{}, fmt.Errorf("hidden_ssid is only valid for role ap, got role %q", rr.Role)
	}
	if (len(rr.MACAllowlist) > 0 || len(rr.MACDenylist) > 0) && role != schema.RadioRoleAP {
		return schema.Radio{}, fmt.Errorf("mac_allowlist/mac_denylist are only valid for role ap, got role %q", rr.Role)
	}
	if len(rr.MACAllowlist) > 0 && len(rr.MACDenylist) > 0 {
		return schema.Radio{}, errors.New("mac_allowlist and mac_denylist are mutually exclusive: hostapd's ACL is a single accept-or-deny mode")
	}
	if err := validateMACList("mac_allowlist", rr.MACAllowlist); err != nil {
		return schema.Radio{}, err
	}
	if err := validateMACList("mac_denylist", rr.MACDenylist); err != nil {
		return schema.Radio{}, err
	}
	security, err := validateRadioSecurity(rr.Security, role)
	if err != nil {
		return schema.Radio{}, fmt.Errorf("security: %w", err)
	}
	// A real radio transmits into the space around the host
	if rr.Port != "" {
		if role != schema.RadioRoleAP {
			return schema.Radio{}, fmt.Errorf("port is only valid for role ap, got role %q: a real radio serves real clients as an access point", rr.Role)
		}
		if strings.ContainsAny(rr.Port, " \t\r\n") {
			return schema.Radio{}, fmt.Errorf("port %q must be a logical name without whitespace", rr.Port)
		}
		if security.Mode == schema.SecurityOpen {
			return schema.Radio{}, errors.New("a real radio requires security: an open network would let anyone in range onto the scenario")
		}
	}
	return schema.Radio{
		Port:         rr.Port,
		Role:         role,
		SSID:         rr.SSID,
		FrequencyMHz: rr.FrequencyMHz,
		Security:     security,
		Bridge:       rr.Bridge,
		HiddenSSID:   rr.HiddenSSID,
		MACAllowlist: rr.MACAllowlist,
		MACDenylist:  rr.MACDenylist,
	}, nil
}

// validateMACList checks every address in a radio's MAC allow/deny list is a
// MAC-48 in colon-hex notation.
func validateMACList(field string, macs []string) error {
	for _, mac := range macs {
		if !mac48Pattern.MatchString(mac) {
			return fmt.Errorf("%s: invalid mac address %q: want a MAC-48 in colon-hex notation (aa:bb:cc:dd:ee:ff)", field, mac)
		}
	}
	return nil
}

// validateBridges checks no access point of node is bridged to an interface: hostapd
// adds the radio to a bridge, or makes the one it does not find, and leaves the radio
// out of anything else.
func validateBridges(node *schema.Node) error {
	held := containerIfaces(*node)
	for _, i := range node.Interfaces {
		if !i.Wireless() || i.Radio.Bridge == "" {
			continue
		}
		name := i.Radio.Bridge
		if _, declared := node.Interface(name); declared || !held[name].bridge {
			return fmt.Errorf("interface %q radio: bridge: %q is an interface: name a bridge of the node, such as a switch's br0", i.Name, name)
		}
	}
	return nil
}

// wepKey40Length and wepKey104Length are the WEP ASCII key lengths;
// wpaPassphraseMin/Max bound a WPA2/WPA3 passphrase.
const (
	wepKey40Length   = 5
	wepKey104Length  = 13
	wpaPassphraseMin = 8
	wpaPassphraseMax = 63
)

// validateRadioSecurity checks an optional radio security block and its 802.11 key-length
// rules for a radio in role; none yields an open network.
func validateRadioSecurity(rs *schema.RadioSecurity, role schema.RadioRole) (schema.RadioSecurity, error) {
	if rs == nil {
		return schema.RadioSecurity{Mode: schema.SecurityOpen}, nil
	}

	// Default an omitted mode to open.
	mode := rs.Mode
	if rs.Mode == "" {
		mode = schema.SecurityOpen
	}
	if !mode.Valid() {
		return schema.RadioSecurity{}, fmt.Errorf("unknown mode %q; want open, wep, wpa2-psk, wpa3-sae, wpa2-enterprise or wpa3-enterprise", rs.Mode)
	}

	// 802.11s peers authenticate by SAE or not at all.
	if role == schema.RadioRoleMesh && mode != schema.SecurityOpen && mode != schema.SecurityWPA3SAE {
		return schema.RadioSecurity{}, fmt.Errorf("%s is not valid for role mesh; want open or wpa3-sae", mode)
	}

	// Apply the key length and alphabet each mode's standard mandates.
	switch mode {
	case schema.SecurityOpen:
		if rs.Passphrase != "" {
			return schema.RadioSecurity{}, errors.New("an open network must not set a passphrase")
		}
	case schema.SecurityWEP:
		// The placeholder stands for a key kept in local metadata, checked when filled.
		if n := len(rs.Passphrase); n != wepKey40Length && n != wepKey104Length && rs.Passphrase != schema.RedactedSecret {
			return schema.RadioSecurity{}, fmt.Errorf("wep key must be %d or %d ASCII characters, got %d", wepKey40Length, wepKey104Length, n)
		}
		if err := validateKeyText("wep key", rs.Passphrase); err != nil {
			return schema.RadioSecurity{}, err
		}
	case schema.SecurityWPA2PSK, schema.SecurityWPA3SAE:
		if n := len(rs.Passphrase); n < wpaPassphraseMin || n > wpaPassphraseMax {
			return schema.RadioSecurity{}, fmt.Errorf("%s passphrase must be %d-%d characters, got %d", mode, wpaPassphraseMin, wpaPassphraseMax, n)
		}
		if err := validateKeyText("passphrase", rs.Passphrase); err != nil {
			return schema.RadioSecurity{}, err
		}
	case schema.SecurityWPA2Enterprise, schema.SecurityWPA3Enterprise:
		if rs.Passphrase != "" {
			return schema.RadioSecurity{}, fmt.Errorf("%s authenticates per station via radius, not by a shared passphrase", mode)
		}
	}

	// pmf is configurable only under wpa2-psk; the other modes fix it.
	if rs.Pmf && mode != schema.SecurityWPA2PSK {
		return schema.RadioSecurity{}, fmt.Errorf("pmf is only valid for wpa2-psk, got mode %q", mode)
	}

	enterprise, err := validateEnterprise(rs.Enterprise, mode, role)
	if err != nil {
		return schema.RadioSecurity{}, fmt.Errorf("enterprise: %w", err)
	}

	return schema.RadioSecurity{Mode: mode, Passphrase: rs.Passphrase, Pmf: rs.Pmf, Enterprise: enterprise}, nil
}

// validateKeyText checks a WEP key or WPA passphrase of valid length: printable ASCII,
// the alphabet of 802.11, that stays one value in a daemon's config.
func validateKeyText(field, key string) error {
	if err := validateDaemonText(field, key, wpaPassphraseMax); err != nil {
		return err
	}
	if strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r > '~' }) {
		return fmt.Errorf("%s must be printable ASCII", field)
	}
	return nil
}

// validateEnterprise checks an optional 802.1X/RADIUS block for mode on a radio in
// role: it is required for the enterprise modes and rejected otherwise. An
// access point holds only what it uses to relay EAP to its RADIUS server; a
// station holds only its own credentials.
func validateEnterprise(re *schema.EnterpriseSecurity, mode schema.SecurityMode, role schema.RadioRole) (*schema.EnterpriseSecurity, error) {
	isEnterprise := mode == schema.SecurityWPA2Enterprise || mode == schema.SecurityWPA3Enterprise
	if re == nil {
		if isEnterprise {
			return nil, fmt.Errorf("mode %q requires an enterprise block", mode)
		}
		return nil, nil
	}
	if !isEnterprise {
		return nil, fmt.Errorf("enterprise is only valid for wpa2-enterprise/wpa3-enterprise, got mode %q", mode)
	}
	var err error
	if role == schema.RadioRoleAP {
		err = validateAuthenticator(re)
	} else {
		err = validateSupplicant(re)
	}
	if err != nil {
		return nil, err
	}
	out := *re
	return &out, nil
}

// validateAuthenticator checks an access point's block: the RADIUS server
// and shared secret, and no station credential.
func validateAuthenticator(re *schema.EnterpriseSecurity) error {
	if re.RadiusServerAddr == "" {
		return errors.New("radius_server_addr is required")
	}
	// hostapd takes an address here, not a name.
	host, port, _ := strings.Cut(re.RadiusServerAddr, ":")
	if err := checkIPv4(host); err != nil {
		return fmt.Errorf("radius_server_addr: %w", err)
	}
	if _, err := schema.ParsePort(port); err != nil {
		return fmt.Errorf("radius_server_addr %q: %w", re.RadiusServerAddr, err)
	}
	if err := validateDaemonText("radius_shared_secret", re.RadiusSharedSecret, maxCredentialBytes); err != nil {
		return err
	}
	if re.EAPMethod != "" || re.Identity != "" || re.Password != "" || re.ClientCert != "" || re.ClientKey != "" || re.CACert != "" {
		return errors.New("eap_method, identity, password and certificates are a station's credentials: an access point only relays EAP to its RADIUS server")
	}
	return nil
}

// validateSupplicant checks a station's block: its EAP method and the
// credentials that method needs, and no RADIUS setting, which only the
// access point uses.
func validateSupplicant(re *schema.EnterpriseSecurity) error {
	if re.RadiusServerAddr != "" || re.RadiusSharedSecret != "" {
		return errors.New("radius_server_addr and radius_shared_secret belong to the access point: a station never reaches the RADIUS server itself")
	}
	if err := validateDaemonText("identity", re.Identity, maxCredentialBytes); err != nil {
		return err
	}
	switch re.EAPMethod {
	case schema.EAPMethodTLS:
		if re.Password != "" {
			return errors.New("password is not valid for eap_method \"tls\": authentication is by certificate, not a password")
		}
		if re.ClientCert == "" {
			return errors.New("client_cert is required for eap_method \"tls\"")
		}
		if re.ClientKey == "" {
			return errors.New("client_key is required for eap_method \"tls\"")
		}
		if re.CACert == "" {
			return errors.New("ca_cert is required for eap_method \"tls\"")
		}
	case schema.EAPMethodPEAPMSCHAPv2, schema.EAPMethodTTLSMSCHAPv2:
		if err := validateDaemonText("password", re.Password, maxCredentialBytes); err != nil {
			return err
		}
		if re.ClientCert != "" || re.ClientKey != "" {
			return fmt.Errorf("client_cert/client_key are not valid for eap_method %q: client authentication is by password", re.EAPMethod)
		}
	default:
		return fmt.Errorf("unknown eap_method %q; want tls, peap-mschapv2, or ttls-mschapv2", re.EAPMethod)
	}
	return nil
}
