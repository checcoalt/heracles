package schema

import "slices"

// Radio is the 802.11 configuration of a wireless Interface, which carries
// its name, address and MAC.
type Radio struct {
	// Port is the logical name of a real host radio, resolved through the
	// host's [hardware.ports]; empty for a simulated mac80211_hwsim radio. A
	// real radio is an access point serving real clients over the air.
	Port         string
	Role         RadioRole
	SSID         string
	FrequencyMHz float64
	Security     RadioSecurity
	Bridge       string
	HiddenSSID   bool
	MACAllowlist []string
	MACDenylist  []string
}

// RadioRole is what a radio does on its channel.
type RadioRole string

const (
	// RadioRoleAP is the access point a station associates to.
	RadioRoleAP RadioRole = "ap"
	// RadioRoleStation is a node that associates to an access point.
	RadioRoleStation RadioRole = "station"
	// RadioRoleMonitor puts the interface in 802.11 monitor mode.
	RadioRoleMonitor RadioRole = "monitor"
	// RadioRoleMesh joins an 802.11s mesh.
	RadioRoleMesh RadioRole = "mesh"
)

// allRadioRoles lists every RadioRole value.
var allRadioRoles = []RadioRole{RadioRoleAP, RadioRoleStation, RadioRoleMonitor, RadioRoleMesh}

// Valid reports whether r is one of the known radio roles.
func (r RadioRole) Valid() bool {
	return slices.Contains(allRadioRoles, r)
}

// RadioSecurity is a wifi network's authored authentication and encryption.
type RadioSecurity struct {
	Mode       SecurityMode        `yaml:"mode,omitempty"`
	Passphrase string              `yaml:"passphrase,omitempty" secret:"value"`
	Pmf        bool                `yaml:"pmf,omitempty"`
	Enterprise *EnterpriseSecurity `yaml:"enterprise,omitempty"`
}

// EnterpriseSecurity is a wifi network's 802.1X/RADIUS configuration.
type EnterpriseSecurity struct {
	RadiusServerAddr   string    `yaml:"radius_server_addr,omitempty"`
	RadiusSharedSecret string    `yaml:"radius_shared_secret,omitempty" secret:"value"`
	EAPMethod          EAPMethod `yaml:"eap_method,omitempty"`
	Identity           string    `yaml:"identity,omitempty"`
	Password           string    `yaml:"password,omitempty" secret:"value"`
	ClientCert         string    `yaml:"client_cert,omitempty"`
	ClientKey          string    `yaml:"client_key,omitempty" secret:"value"`
	CACert             string    `yaml:"ca_cert,omitempty"`
}

// EAPMethod is the EAP method a station uses to authenticate through 802.1X/RADIUS.
type EAPMethod string

const (
	// EAPMethodTLS is EAP-TLS certificate authentication.
	EAPMethodTLS EAPMethod = "tls"
	// EAPMethodPEAPMSCHAPv2 is PEAP with MSCHAPv2 inner authentication.
	EAPMethodPEAPMSCHAPv2 EAPMethod = "peap-mschapv2"
	// EAPMethodTTLSMSCHAPv2 is EAP-TTLS with MSCHAPv2 inner authentication.
	EAPMethodTTLSMSCHAPv2 EAPMethod = "ttls-mschapv2"
)

// allEAPMethods lists every EAPMethod value.
var allEAPMethods = []EAPMethod{EAPMethodTLS, EAPMethodPEAPMSCHAPv2, EAPMethodTTLSMSCHAPv2}

// Valid reports whether m is one of the known EAP methods.
func (m EAPMethod) Valid() bool {
	return slices.Contains(allEAPMethods, m)
}

// SecurityMode is the authentication and encryption scheme of a wifi network.
type SecurityMode string

const (
	// SecurityOpen is no authentication and no encryption.
	SecurityOpen SecurityMode = "open"
	// SecurityWEP is WEP encryption.
	SecurityWEP SecurityMode = "wep"
	// SecurityWPA2PSK is WPA2-Personal pre-shared key.
	SecurityWPA2PSK SecurityMode = "wpa2-psk"
	// SecurityWPA3SAE is WPA3-Personal with SAE.
	SecurityWPA3SAE SecurityMode = "wpa3-sae"
	// SecurityWPA2Enterprise is WPA2-Enterprise (802.1X).
	SecurityWPA2Enterprise SecurityMode = "wpa2-enterprise"
	// SecurityWPA3Enterprise is WPA3-Enterprise (802.1X with PMF).
	SecurityWPA3Enterprise SecurityMode = "wpa3-enterprise"
)

// allSecurityModes lists every SecurityMode value.
var allSecurityModes = []SecurityMode{SecurityOpen, SecurityWEP, SecurityWPA2PSK, SecurityWPA3SAE, SecurityWPA2Enterprise, SecurityWPA3Enterprise}

// Valid reports whether m is a known security mode.
func (m SecurityMode) Valid() bool {
	return slices.Contains(allSecurityModes, m)
}
