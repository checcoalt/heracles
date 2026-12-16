package medium

import (
	"heracles/backend/adapters/dot11"
	"heracles/backend/schema"
)

// AccessPoint returns the hostapd configuration of an authored access-point
// radio. hostapd cannot tell a simulated radio from a real card, so the wifi
// and hardware media both build it here.
func AccessPoint(r schema.Radio) dot11.HostapdConfig {
	return dot11.HostapdConfig{
		SSID:         r.SSID,
		FrequencyMHz: r.FrequencyMHz,
		Security:     Security(r.Security),
		Bridge:       r.Bridge,
		HiddenSSID:   r.HiddenSSID,
		MACAllowlist: r.MACAllowlist,
		MACDenylist:  r.MACDenylist,
	}
}

// Security converts the authored security to the 802.11 adapter's. The two
// mode vocabularies coincide, so a mode the adapter does not know reaches it
// unchanged and is refused there.
func Security(s schema.RadioSecurity) dot11.Security {
	return dot11.Security{
		Mode:       dot11.SecurityMode(s.Mode),
		Passphrase: s.Passphrase,
		Pmf:        s.Pmf,
		Enterprise: enterprise(s.Enterprise),
	}
}

// enterprise converts the authored 802.1X/RADIUS configuration, nil for nil.
func enterprise(e *schema.EnterpriseSecurity) *dot11.EnterpriseSecurity {
	if e == nil {
		return nil
	}
	return &dot11.EnterpriseSecurity{
		RadiusServerAddr:   e.RadiusServerAddr,
		RadiusSharedSecret: e.RadiusSharedSecret,
		EAPMethod:          dot11.EAPMethod(e.EAPMethod),
		Identity:           e.Identity,
		Password:           e.Password,
		ClientCert:         e.ClientCert,
		ClientKey:          e.ClientKey,
		CACert:             e.CACert,
	}
}
