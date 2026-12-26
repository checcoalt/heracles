package netlink

import (
	"strings"
	"testing"
)

// endpoint returns the unaddressed endpoint eth1 in netns.
func endpoint(netns string) Endpoint {
	return Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: netns, Iface: "eth1"}}}
}

// validSpec is a well-formed baseline the tests mutate.
func validSpec() LinkSpec {
	return LinkSpec{A: endpoint("/proc/100/ns/net"), B: endpoint("/proc/200/ns/net")}
}

// TestLinkSpecValidateAccepts checks the well-formed shapes of a link pass.
func TestLinkSpecValidateAccepts(t *testing.T) {
	cases := map[string]func(*LinkSpec){
		"bare":              func(*LinkSpec) {},
		"addressed":         func(s *LinkSpec) { s.A.Address, s.B.Address = "10.0.0.1/24", "10.0.0.2/24" },
		"mac":               func(s *LinkSpec) { s.A.MAC = "02:00:00:00:00:01" },
		"gateway in subnet": func(s *LinkSpec) { s.A.Address, s.A.Gateway = "10.0.0.1/24", "10.0.0.254" },
		"scoped routes": func(s *LinkSpec) {
			s.A.Address, s.A.Gateway, s.A.Routes = "10.0.0.1/24", "10.0.0.254", []string{"10.1.0.0/24", "192.168.0.0/16"}
		},
		"15-character name": func(s *LinkSpec) { s.A.Iface = strings.Repeat("e", maxIfaceLen) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := validSpec()
			mutate(&s)
			if err := s.Validate(); err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

// TestLinkSpecValidateRejects checks each malformed field is rejected with a
// message naming the endpoint, and that a link must join two namespaces.
func TestLinkSpecValidateRejects(t *testing.T) {
	cases := map[string]struct {
		mutate func(*LinkSpec)
		want   string
	}{
		"relative netns":          {func(s *LinkSpec) { s.A.Netns = "proc/100/ns/net" }, "endpoint A"},
		"empty iface":             {func(s *LinkSpec) { s.B.Iface = "" }, "endpoint B"},
		"iface too long":          {func(s *LinkSpec) { s.A.Iface = strings.Repeat("e", maxIfaceLen+1) }, "endpoint A"},
		"bridge bad char":         {func(s *LinkSpec) { s.A.Bridge = "br 0" }, "endpoint A bridge"},
		"iface bad char":          {func(s *LinkSpec) { s.B.Iface = "eth 1" }, "endpoint B"},
		"iface leading -":         {func(s *LinkSpec) { s.B.Iface = "-eth1" }, "endpoint B"},
		"iface leading .":         {func(s *LinkSpec) { s.A.Iface = ".eth1" }, "endpoint A"},
		"bad mac":                 {func(s *LinkSpec) { s.B.MAC = "zz" }, "endpoint B"},
		"address not a cidr":      {func(s *LinkSpec) { s.A.Address = "10.0.0.1" }, "endpoint A"},
		"address garbage":         {func(s *LinkSpec) { s.B.Address = "not-an-address" }, "endpoint B"},
		"gateway without address": {func(s *LinkSpec) { s.A.Gateway = "10.0.0.254" }, "endpoint A"},
		"gateway in cidr form":    {func(s *LinkSpec) { s.A.Address, s.A.Gateway = "10.0.0.1/24", "10.0.0.254/24" }, "endpoint A"},
		"gateway garbage":         {func(s *LinkSpec) { s.A.Address, s.A.Gateway = "10.0.0.1/24", "router" }, "endpoint A"},
		"gateway outside subnet":  {func(s *LinkSpec) { s.A.Address, s.A.Gateway = "10.0.0.1/24", "10.9.9.254" }, "endpoint A"},
		"routes without gateway": {
			func(s *LinkSpec) { s.A.Address, s.A.Routes = "10.0.0.1/24", []string{"10.1.0.0/24"} }, "endpoint A",
		},
		"route not a cidr": {
			func(s *LinkSpec) {
				s.A.Address, s.A.Gateway, s.A.Routes = "10.0.0.1/24", "10.0.0.254", []string{"garbage"}
			}, "endpoint A",
		},
		"same namespace": {func(s *LinkSpec) { s.B.Netns = s.A.Netns }, "two different namespaces"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := validSpec()
			tc.mutate(&s)
			err := s.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

// validator is any spec this adapter validates.
type validator interface{ Validate() error }

// TestSpecValidate checks every other spec accepts its well-formed shape and
// rejects each malformed field.
func TestSpecValidate(t *testing.T) {
	const ns = "/proc/1/ns/net"
	ref := IfaceRef{Netns: ns, Iface: "wlan0"}
	cases := []struct {
		name  string
		spec  validator
		valid bool
	}{
		{"iface ref", ref, true},
		{"iface ref relative netns", IfaceRef{Netns: "proc/1/ns/net", Iface: "eth0"}, false},
		{"iface ref no iface", IfaceRef{Netns: ns}, false},
		{"iface ref bad iface", IfaceRef{Netns: ns, Iface: "eth 0"}, false},

		{"address nothing", AddressSpec{IfaceRef: ref}, true},
		{"address with router and routes", AddressSpec{IfaceRef: ref, MAC: "02:00:00:00:00:01", Address: "10.0.0.2/24", Gateway: "10.0.0.1", Routes: []string{"10.1.0.0/24"}}, true},
		{"address bad ref", AddressSpec{IfaceRef: IfaceRef{Netns: "x", Iface: "wlan0"}}, false},
		{"address bad mac", AddressSpec{IfaceRef: ref, MAC: "zz"}, false},
		{"address bare address", AddressSpec{IfaceRef: ref, Address: "10.0.0.2"}, false},
		{"address gateway outside subnet", AddressSpec{IfaceRef: ref, Address: "10.0.0.2/24", Gateway: "10.9.0.1"}, false},

		{"macvlan", MacvlanSpec{Parent: "enp3s0", Netns: ns, Iface: "hw0"}, true},
		{"macvlan no parent", MacvlanSpec{Netns: ns, Iface: "hw0"}, false},
		{"macvlan bad parent", MacvlanSpec{Parent: "bad iface", Netns: ns, Iface: "hw0"}, false},
		{"macvlan relative netns", MacvlanSpec{Parent: "enp3s0", Netns: "proc/1/ns/net", Iface: "hw0"}, false},
		{"macvlan no iface", MacvlanSpec{Parent: "enp3s0", Netns: ns}, false},
		{"macvlan over-long iface", MacvlanSpec{Parent: "enp3s0", Netns: ns, Iface: "0123456789abcdef"}, false},

		{"move", MoveSpec{HostName: "enp3s0", Netns: ns, Iface: "hw0"}, true},
		{"move no host name", MoveSpec{Netns: ns, Iface: "hw0"}, false},
		{"move over-long host name", MoveSpec{HostName: "0123456789abcdef", Netns: ns, Iface: "hw0"}, false},
		{"move relative netns", MoveSpec{HostName: "enp3s0", Netns: "x", Iface: "hw0"}, false},
		{"move bad iface", MoveSpec{HostName: "enp3s0", Netns: ns, Iface: "hw 0"}, false},

		{"bridge", BridgeSpec{Netns: ns, Name: "hwbr0", Members: []string{"hw0", "eth0"}}, true},
		{"bridge relative netns", BridgeSpec{Netns: "x", Name: "hwbr0", Members: []string{"hw0"}}, false},
		{"bridge no name", BridgeSpec{Netns: ns, Members: []string{"hw0"}}, false},
		{"bridge no members", BridgeSpec{Netns: ns, Name: "hwbr0"}, false},
		{"bridge bad second member", BridgeSpec{Netns: ns, Name: "hwbr0", Members: []string{"hw0", "bad iface"}}, false},
		{"bridge enslaves itself", BridgeSpec{Netns: ns, Name: "hwbr0", Members: []string{"hwbr0"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.spec.Validate()
			if tc.valid && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tc.valid && err == nil {
				t.Fatal("Validate() = nil, want an error")
			}
		})
	}
}

// TestValidateIfaceName accepts kernel interface names and refuses the rest.
func TestValidateIfaceName(t *testing.T) {
	for _, ok := range []string{"wlan0", "br-ap", "a.b_c", "abcdefghijklmno"} {
		if err := ValidateIfaceName(ok); err != nil {
			t.Errorf("ValidateIfaceName(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "x/..", "eth0\nssid=x", "a b", "-x", "abcdefghijklmnop"} {
		if err := ValidateIfaceName(bad); err == nil {
			t.Errorf("ValidateIfaceName(%q) = nil, want error", bad)
		}
	}
}
