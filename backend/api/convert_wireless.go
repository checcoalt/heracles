package api

import (
	"fmt"

	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoInterfaces converts a node's interfaces to their wire form.
func toProtoInterfaces(ifaces []schema.Interface) []*heraclesv1.Interface {
	if ifaces == nil {
		return nil
	}
	out := make([]*heraclesv1.Interface, len(ifaces))
	for i, iface := range ifaces {
		out[i] = &heraclesv1.Interface{Name: iface.Name, Address: iface.Address, Mac: iface.MAC}
		if iface.Radio != nil {
			out[i].Radio = toProtoRadio(*iface.Radio)
		}
	}
	return out
}

// fromProtoInterfaces is the inverse of toProtoInterfaces.
func fromProtoInterfaces(ifaces []*heraclesv1.Interface) ([]schema.Interface, error) {
	if len(ifaces) == 0 {
		return nil, nil
	}
	out := make([]schema.Interface, len(ifaces))
	for i, iface := range ifaces {
		out[i] = schema.Interface{Name: iface.GetName(), Address: iface.GetAddress(), MAC: iface.GetMac()}
		if iface.GetRadio() != nil {
			radio, err := fromProtoRadio(iface.GetRadio())
			if err != nil {
				return nil, fmt.Errorf("interface %q: %w", iface.GetName(), err)
			}
			out[i].Radio = &radio
		}
	}
	return out, nil
}

// toProtoRadio converts one radio to its wire form.
func toProtoRadio(r schema.Radio) *heraclesv1.Radio {
	return &heraclesv1.Radio{
		Port:         r.Port,
		Role:         protoRadioRole[r.Role],
		Ssid:         r.SSID,
		FrequencyMhz: r.FrequencyMHz,
		Security:     toProtoRadioSecurity(r.Security),
		Bridge:       r.Bridge,
		HiddenSsid:   r.HiddenSSID,
		MacAllowlist: r.MACAllowlist,
		MacDenylist:  r.MACDenylist,
	}
}

// fromProtoRadio is the inverse of toProtoRadio, failing on an unknown role or
// security.
func fromProtoRadio(r *heraclesv1.Radio) (schema.Radio, error) {
	role, ok := domainRadioRole[r.GetRole()]
	if !ok {
		return schema.Radio{}, fmt.Errorf("unknown radio role %v", r.GetRole())
	}
	security, err := fromProtoRadioSecurity(r.GetSecurity())
	if err != nil {
		return schema.Radio{}, err
	}
	return schema.Radio{
		Port:         r.GetPort(),
		Role:         role,
		SSID:         r.GetSsid(),
		FrequencyMHz: r.GetFrequencyMhz(),
		Security:     security,
		Bridge:       r.GetBridge(),
		HiddenSSID:   r.GetHiddenSsid(),
		MACAllowlist: r.GetMacAllowlist(),
		MACDenylist:  r.GetMacDenylist(),
	}, nil
}

// protoRadioRole and domainRadioRole are the two directions of the radio-role
// mapping.
var protoRadioRole = map[schema.RadioRole]heraclesv1.RadioRole{
	schema.RadioRoleAP:      heraclesv1.RadioRole_RADIO_ROLE_AP,
	schema.RadioRoleStation: heraclesv1.RadioRole_RADIO_ROLE_STATION,
	schema.RadioRoleMonitor: heraclesv1.RadioRole_RADIO_ROLE_MONITOR,
	schema.RadioRoleMesh:    heraclesv1.RadioRole_RADIO_ROLE_MESH,
}

var domainRadioRole = invert(protoRadioRole)

// toProtoRadioSecurity converts a radio's security block to its wire form;
// a radio that declares none (open) has none on the wire either, so a read
// sent back as it came is accepted.
func toProtoRadioSecurity(s schema.RadioSecurity) *heraclesv1.RadioSecurity {
	if s.Mode == "" && s.Passphrase == "" && !s.Pmf && s.Enterprise == nil {
		return nil
	}
	return &heraclesv1.RadioSecurity{
		Mode:       protoSecurityMode[s.Mode],
		Passphrase: s.Passphrase,
		Pmf:        s.Pmf,
		Enterprise: toProtoEnterpriseSecurity(s.Enterprise),
	}
}

// fromProtoRadioSecurity is the inverse of toProtoRadioSecurity: no block
// is no security declared (open); a block with an unspecified or unknown
// mode fails.
func fromProtoRadioSecurity(s *heraclesv1.RadioSecurity) (schema.RadioSecurity, error) {
	if s == nil {
		return schema.RadioSecurity{}, nil
	}
	mode, ok := domainSecurityMode[s.GetMode()]
	if !ok {
		return schema.RadioSecurity{}, fmt.Errorf("unknown security mode %v", s.GetMode())
	}
	enterprise, err := fromProtoEnterpriseSecurity(s.GetEnterprise())
	if err != nil {
		return schema.RadioSecurity{}, err
	}
	return schema.RadioSecurity{Mode: mode, Passphrase: s.GetPassphrase(), Pmf: s.GetPmf(), Enterprise: enterprise}, nil
}

// toProtoEnterpriseSecurity and fromProtoEnterpriseSecurity translate a wifi
// network's 802.1X/RADIUS configuration both ways, nil-preserving like every
// other optional sub-message in this file.
func toProtoEnterpriseSecurity(e *schema.EnterpriseSecurity) *heraclesv1.EnterpriseSecurity {
	if e == nil {
		return nil
	}
	return &heraclesv1.EnterpriseSecurity{
		RadiusServerAddr:   e.RadiusServerAddr,
		RadiusSharedSecret: e.RadiusSharedSecret,
		EapMethod:          protoEAPMethod[e.EAPMethod],
		Identity:           e.Identity,
		Password:           e.Password,
		ClientCert:         e.ClientCert,
		ClientKey:          e.ClientKey,
		CaCert:             e.CACert,
	}
}

// fromProtoEnterpriseSecurity is the inverse of toProtoEnterpriseSecurity,
// failing on an unknown EAP method.
func fromProtoEnterpriseSecurity(e *heraclesv1.EnterpriseSecurity) (*schema.EnterpriseSecurity, error) {
	if e == nil {
		return nil, nil
	}
	method, err := optionalEnum(domainEAPMethod, e.GetEapMethod(), "EAP method")
	if err != nil {
		return nil, err
	}
	return &schema.EnterpriseSecurity{
		RadiusServerAddr:   e.GetRadiusServerAddr(),
		RadiusSharedSecret: e.GetRadiusSharedSecret(),
		EAPMethod:          method,
		Identity:           e.GetIdentity(),
		Password:           e.GetPassword(),
		ClientCert:         e.GetClientCert(),
		ClientKey:          e.GetClientKey(),
		CACert:             e.GetCaCert(),
	}, nil
}

// protoSecurityMode and domainSecurityMode are the two directions of the
// security-mode mapping. An unknown value maps to UNSPECIFIED on the way out
// and is refused on the way back, so a radio meant to be protected is never
// stored as an open network.
var protoSecurityMode = map[schema.SecurityMode]heraclesv1.SecurityMode{
	schema.SecurityOpen:           heraclesv1.SecurityMode_SECURITY_MODE_OPEN,
	schema.SecurityWEP:            heraclesv1.SecurityMode_SECURITY_MODE_WEP,
	schema.SecurityWPA2PSK:        heraclesv1.SecurityMode_SECURITY_MODE_WPA2_PSK,
	schema.SecurityWPA3SAE:        heraclesv1.SecurityMode_SECURITY_MODE_WPA3_SAE,
	schema.SecurityWPA2Enterprise: heraclesv1.SecurityMode_SECURITY_MODE_WPA2_ENTERPRISE,
	schema.SecurityWPA3Enterprise: heraclesv1.SecurityMode_SECURITY_MODE_WPA3_ENTERPRISE,
}

var domainSecurityMode = invert(protoSecurityMode)

// protoEAPMethod and domainEAPMethod are the two directions of the EAP-method
// mapping. An access point has no method: UNSPECIFIED reads back as none.
var protoEAPMethod = map[schema.EAPMethod]heraclesv1.EAPMethod{
	schema.EAPMethodTLS:          heraclesv1.EAPMethod_EAP_METHOD_TLS,
	schema.EAPMethodPEAPMSCHAPv2: heraclesv1.EAPMethod_EAP_METHOD_PEAP_MSCHAPV2,
	schema.EAPMethodTTLSMSCHAPv2: heraclesv1.EAPMethod_EAP_METHOD_TTLS_MSCHAPV2,
}

var domainEAPMethod = invert(protoEAPMethod)
