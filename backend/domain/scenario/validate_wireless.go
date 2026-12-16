package scenario

import (
	"errors"
	"fmt"
	"net"
	"strings"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// sameScheme reports whether a and b use the same security scheme: the mode
// and management-frame protection. Credentials are each end's own, so a
// station with a wrong passphrase or password is an experiment, not an
// authoring error: its association fails at run time.
func sameScheme(a, b schema.RadioSecurity) bool {
	return a.Mode == b.Mode && a.Pmf == b.Pmf
}

// validateSSID checks an SSID fits 802.11's 32 bytes and cannot break out
// of a daemon config line.
func validateSSID(ssid string) error {
	if len(ssid) > 32 {
		return fmt.Errorf("ssid must be at most 32 bytes, got %d", len(ssid))
	}
	if strings.ContainsAny(ssid, "\n\r\x00\"") {
		return errors.New("ssid must not contain a newline, carriage return, NUL, or double quote")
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
	} else {
		if rr.SSID == "" {
			return schema.Radio{}, errors.New("ssid is required")
		}
		if err := validateSSID(rr.SSID); err != nil {
			return schema.Radio{}, err
		}
	}
	// Channel, bridge and AP-only options.
	if err := dot11.ValidateFrequency(rr.FrequencyMHz); err != nil {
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
	// 802.11s mesh peering has no WEP.
	if role == schema.RadioRoleMesh && rr.Security != nil && schema.SecurityMode(rr.Security.Mode) == schema.SecurityWEP {
		return schema.Radio{}, errors.New("wep is not valid for role mesh")
	}
	// 802.11s mesh peering authenticates by SAE, never 802.1X.
	if role == schema.RadioRoleMesh && rr.Security != nil {
		if m := schema.SecurityMode(rr.Security.Mode); m == schema.SecurityWPA2Enterprise || m == schema.SecurityWPA3Enterprise {
			return schema.Radio{}, fmt.Errorf("%s is not valid for role mesh", m)
		}
	}
	security, err := rr.Security.validate(role)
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

// wepKey40Length and wepKey104Length are the WEP ASCII key lengths;
// wpaPassphraseMin/Max bound a WPA2/WPA3 passphrase.
const (
	wepKey40Length   = 5
	wepKey104Length  = 13
	wpaPassphraseMin = 8
	wpaPassphraseMax = 63
)

// validate checks an optional radio security block and its 802.11 key-length
// rules for a radio in role; a nil receiver yields an open network.
func (rs *rawRadioSecurity) validate(role schema.RadioRole) (schema.RadioSecurity, error) {
	if rs == nil {
		return schema.RadioSecurity{Mode: schema.SecurityOpen}, nil
	}

	// Default an omitted mode to open.
	mode := schema.SecurityMode(rs.Mode)
	if rs.Mode == "" {
		mode = schema.SecurityOpen
	}
	if !mode.Valid() {
		return schema.RadioSecurity{}, fmt.Errorf("unknown mode %q; want open, wep, wpa2-psk, wpa3-sae, wpa2-enterprise or wpa3-enterprise", rs.Mode)
	}

	// Apply the key length each mode's standard mandates.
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
	case schema.SecurityWPA2PSK, schema.SecurityWPA3SAE:
		if n := len(rs.Passphrase); n < wpaPassphraseMin || n > wpaPassphraseMax {
			return schema.RadioSecurity{}, fmt.Errorf("%s passphrase must be %d-%d characters, got %d", mode, wpaPassphraseMin, wpaPassphraseMax, n)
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

	enterprise, err := rs.Enterprise.validate(mode, role)
	if err != nil {
		return schema.RadioSecurity{}, fmt.Errorf("enterprise: %w", err)
	}

	return schema.RadioSecurity{Mode: mode, Passphrase: rs.Passphrase, Pmf: rs.Pmf, Enterprise: enterprise}, nil
}

// validate checks an optional 802.1X/RADIUS block for mode on a radio in
// role: it is required for the enterprise modes and rejected otherwise. An
// access point holds only what it uses to relay EAP to its RADIUS server; a
// station holds only its own credentials.
func (re *rawEnterpriseSecurity) validate(mode schema.SecurityMode, role schema.RadioRole) (*schema.EnterpriseSecurity, error) {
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
		err = re.validateAuthenticator()
	} else {
		err = re.validateSupplicant()
	}
	if err != nil {
		return nil, err
	}
	return &schema.EnterpriseSecurity{
		RadiusServerAddr:   re.RadiusServerAddr,
		RadiusSharedSecret: re.RadiusSharedSecret,
		EAPMethod:          schema.EAPMethod(re.EAPMethod),
		Identity:           re.Identity,
		Password:           re.Password,
		ClientCert:         re.ClientCert,
		ClientKey:          re.ClientKey,
		CACert:             re.CACert,
	}, nil
}

// validateAuthenticator checks an access point's block: the RADIUS server
// and shared secret, and no station credential.
func (re *rawEnterpriseSecurity) validateAuthenticator() error {
	if re.RadiusServerAddr == "" {
		return errors.New("radius_server_addr is required")
	}
	if _, _, err := net.SplitHostPort(re.RadiusServerAddr); err != nil {
		return fmt.Errorf("radius_server_addr %q: want host:port: %w", re.RadiusServerAddr, err)
	}
	if re.RadiusSharedSecret == "" {
		return errors.New("radius_shared_secret is required")
	}
	if re.EAPMethod != "" || re.Identity != "" || re.Password != "" || re.ClientCert != "" || re.ClientKey != "" || re.CACert != "" {
		return errors.New("eap_method, identity, password and certificates are a station's credentials: an access point only relays EAP to its RADIUS server")
	}
	return nil
}

// validateSupplicant checks a station's block: its EAP method and the
// credentials that method needs, and no RADIUS setting, which only the
// access point uses.
func (re *rawEnterpriseSecurity) validateSupplicant() error {
	if re.RadiusServerAddr != "" || re.RadiusSharedSecret != "" {
		return errors.New("radius_server_addr and radius_shared_secret belong to the access point: a station never reaches the RADIUS server itself")
	}
	if re.Identity == "" {
		return errors.New("identity is required")
	}
	switch eapMethod := schema.EAPMethod(re.EAPMethod); eapMethod {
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
		if re.Password == "" {
			return fmt.Errorf("password is required for eap_method %q", eapMethod)
		}
		if re.ClientCert != "" || re.ClientKey != "" {
			return fmt.Errorf("client_cert/client_key are not valid for eap_method %q: client authentication is by password", eapMethod)
		}
	case "":
		return errors.New("eap_method is required; want tls, peap-mschapv2, or ttls-mschapv2")
	case "md5", "eap-md5":
		return errors.New("eap_method \"md5\" cannot authenticate a wireless radio: EAP-MD5 derives no key for the WPA handshake")
	case "leap":
		return errors.New("eap_method \"leap\" is not supported: hostapd never implemented a LEAP authenticator")
	case "sim", "eap-sim", "aka", "eap-aka", "fast", "eap-fast":
		return fmt.Errorf("eap_method %q has no OT relevance for this project and is not supported", eapMethod)
	default:
		return fmt.Errorf("unknown eap_method %q; want tls, peap-mschapv2, or ttls-mschapv2", re.EAPMethod)
	}
	return nil
}
