package api

import (
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoInterface converts a node's interface to its wire form.
func toProtoInterface(iface schema.Interface) *heraclesv1.Interface {
	out := &heraclesv1.Interface{Name: iface.Name, Address: iface.Address, Mac: iface.MAC, Can: iface.CAN}
	if iface.Radio != nil {
		out.Radio = toProtoRadio(*iface.Radio)
	}
	return out
}

// fromProtoInterface is the inverse of toProtoInterface.
func fromProtoInterface(iface *heraclesv1.Interface) schema.Interface {
	out := schema.Interface{Name: iface.GetName(), Address: iface.GetAddress(), MAC: iface.GetMac(), CAN: iface.GetCan()}
	if iface.GetRadio() != nil {
		radio := fromProtoRadio(iface.GetRadio())
		out.Radio = &radio
	}
	return out
}

// toProtoRadio converts one radio to its wire form.
func toProtoRadio(r schema.Radio) *heraclesv1.Radio {
	return &heraclesv1.Radio{
		Port:         r.Port,
		Role:         string(r.Role),
		Ssid:         r.SSID,
		FrequencyMhz: r.FrequencyMHz,
		Security:     toProtoRadioSecurity(r.Security),
		Bridge:       r.Bridge,
		HiddenSsid:   r.HiddenSSID,
		MacAllowlist: r.MACAllowlist,
		MacDenylist:  r.MACDenylist,
	}
}

// fromProtoRadio is the inverse of toProtoRadio.
func fromProtoRadio(r *heraclesv1.Radio) schema.Radio {
	return schema.Radio{
		Port:         r.GetPort(),
		Role:         schema.RadioRole(r.GetRole()),
		SSID:         r.GetSsid(),
		FrequencyMHz: r.GetFrequencyMhz(),
		Security:     fromProtoRadioSecurity(r.GetSecurity()),
		Bridge:       r.GetBridge(),
		HiddenSSID:   r.GetHiddenSsid(),
		MACAllowlist: r.GetMacAllowlist(),
		MACDenylist:  r.GetMacDenylist(),
	}
}

// toProtoRadioSecurity converts a radio's security block to its wire form;
// a radio that declares none (open) has none on the wire either, so a read
// sent back as it came is accepted.
func toProtoRadioSecurity(s schema.RadioSecurity) *heraclesv1.RadioSecurity {
	if s.Mode == "" && s.Passphrase == "" && !s.Pmf && s.Enterprise == nil {
		return nil
	}
	return &heraclesv1.RadioSecurity{
		Mode:       string(s.Mode),
		Passphrase: s.Passphrase,
		Pmf:        s.Pmf,
		Enterprise: toProtoEnterpriseSecurity(s.Enterprise),
	}
}

// fromProtoRadioSecurity is the inverse of toProtoRadioSecurity.
func fromProtoRadioSecurity(s *heraclesv1.RadioSecurity) schema.RadioSecurity {
	return schema.RadioSecurity{
		Mode:       schema.SecurityMode(s.GetMode()),
		Passphrase: s.GetPassphrase(),
		Pmf:        s.GetPmf(),
		Enterprise: fromProtoEnterpriseSecurity(s.GetEnterprise()),
	}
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
		EapMethod:          string(e.EAPMethod),
		Identity:           e.Identity,
		Password:           e.Password,
		ClientCert:         e.ClientCert,
		ClientKey:          e.ClientKey,
		CaCert:             e.CACert,
	}
}

// fromProtoEnterpriseSecurity is the inverse of toProtoEnterpriseSecurity.
func fromProtoEnterpriseSecurity(e *heraclesv1.EnterpriseSecurity) *schema.EnterpriseSecurity {
	if e == nil {
		return nil
	}
	return &schema.EnterpriseSecurity{
		RadiusServerAddr:   e.GetRadiusServerAddr(),
		RadiusSharedSecret: e.GetRadiusSharedSecret(),
		EAPMethod:          schema.EAPMethod(e.GetEapMethod()),
		Identity:           e.GetIdentity(),
		Password:           e.GetPassword(),
		ClientCert:         e.GetClientCert(),
		ClientKey:          e.GetClientKey(),
		CACert:             e.GetCaCert(),
	}
}
