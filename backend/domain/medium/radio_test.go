package medium

import (
	"reflect"
	"testing"

	"heracles/backend/adapters/dot11"
	"heracles/backend/schema"
)

// TestAccessPointCarriesEveryAuthoredField checks AccessPoint maps each
// authored radio field onto the hostapd configuration.
func TestAccessPointCarriesEveryAuthoredField(t *testing.T) {
	radio := schema.Radio{
		Role:         schema.RadioRoleAP,
		SSID:         "plant",
		FrequencyMHz: 2437,
		Security:     schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "example-passphrase", Pmf: true},
		Bridge:       "br0",
		HiddenSSID:   true,
		MACAllowlist: []string{"02:00:00:00:00:01"},
		MACDenylist:  []string{"02:00:00:00:00:02"},
	}
	want := dot11.HostapdConfig{
		SSID:         "plant",
		FrequencyMHz: 2437,
		Security:     dot11.Security{Mode: dot11.SecurityMode("wpa2-psk"), Passphrase: "example-passphrase", Pmf: true},
		Bridge:       "br0",
		HiddenSSID:   true,
		MACAllowlist: []string{"02:00:00:00:00:01"},
		MACDenylist:  []string{"02:00:00:00:00:02"},
	}
	if got := AccessPoint(radio); !reflect.DeepEqual(got, want) {
		t.Errorf("AccessPoint() = %+v, want %+v", got, want)
	}
}

// TestSecurity checks Security converts the mode and keys, and the enterprise
// block field by field, keeping nil as nil.
func TestSecurity(t *testing.T) {
	tests := []struct {
		name string
		in   schema.RadioSecurity
		want dot11.Security
	}{
		{
			name: "open network has no enterprise block",
			in:   schema.RadioSecurity{Mode: schema.SecurityOpen},
			want: dot11.Security{Mode: dot11.SecurityMode("open")},
		},
		{
			name: "unknown mode passes through unchanged",
			in:   schema.RadioSecurity{Mode: "wpa9"},
			want: dot11.Security{Mode: dot11.SecurityMode("wpa9")},
		},
		{
			name: "enterprise block is copied field by field",
			in: schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: &schema.EnterpriseSecurity{
				RadiusServerAddr: "10.0.0.2:1812", RadiusSharedSecret: "example-secret", EAPMethod: schema.EAPMethodTLS,
				Identity: "station", Password: "example-password", ClientCert: "cert", ClientKey: "key", CACert: "ca",
			}},
			want: dot11.Security{Mode: dot11.SecurityMode("wpa2-enterprise"), Enterprise: &dot11.EnterpriseSecurity{
				RadiusServerAddr: "10.0.0.2:1812", RadiusSharedSecret: "example-secret", EAPMethod: dot11.EAPMethod("tls"),
				Identity: "station", Password: "example-password", ClientCert: "cert", ClientKey: "key", CACert: "ca",
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Security(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Security() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
