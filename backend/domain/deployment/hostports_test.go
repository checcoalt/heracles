package deployment

import (
	"net/netip"
	"testing"

	"heracles/backend/schema"
)

// bind builds a host binding from text, for the tests.
func bind(addr string, port uint16, proto schema.PortProto) HostBinding {
	return HostBinding{Addr: netip.MustParseAddr(addr), Port: port, Proto: proto}
}

// TestHostBindingOverlaps covers equal addresses, the IPv4 and IPv6
// wildcards, families, protocols and ports.
func TestHostBindingOverlaps(t *testing.T) {
	tcp, udp := schema.PortTCP, schema.PortUDP
	cases := []struct {
		name string
		a, b HostBinding
		want bool
	}{
		{"same address", bind("127.0.0.1", 8086, tcp), bind("127.0.0.1", 8086, tcp), true},
		{"IPv4 wildcard covers a specific address", bind("0.0.0.0", 8086, tcp), bind("127.0.0.1", 8086, tcp), true},
		{"specific address under the IPv4 wildcard", bind("10.0.0.1", 8086, tcp), bind("0.0.0.0", 8086, tcp), true},
		{"IPv6 wildcard covers IPv4", bind("::", 8086, tcp), bind("127.0.0.1", 8086, tcp), true},
		{"IPv4 under the IPv6 wildcard", bind("127.0.0.1", 8086, tcp), bind("::", 8086, tcp), true},
		{"IPv4-mapped equals IPv4", bind("::ffff:127.0.0.1", 8086, tcp), bind("127.0.0.1", 8086, tcp), true},
		{"two specific addresses", bind("127.0.0.1", 8086, tcp), bind("10.0.0.1", 8086, tcp), false},
		{"IPv4 wildcard leaves IPv6 alone", bind("0.0.0.0", 8086, tcp), bind("::1", 8086, tcp), false},
		{"tcp and udp", bind("127.0.0.1", 53, tcp), bind("127.0.0.1", 53, udp), false},
		{"other port", bind("0.0.0.0", 8086, tcp), bind("0.0.0.0", 8087, tcp), false},
	}
	for _, c := range cases {
		if got := c.a.Overlaps(c.b); got != c.want {
			t.Errorf("%s: %s overlaps %s = %v, want %v", c.name, c.a, c.b, got, c.want)
		}
	}
}

// TestHostBindingString writes both families with the protocol.
func TestHostBindingString(t *testing.T) {
	if got := bind("127.0.0.1", 8086, schema.PortTCP).String(); got != "127.0.0.1:8086/tcp" {
		t.Errorf("String() = %q", got)
	}
	if got := bind("::1", 53, schema.PortUDP).String(); got != "[::1]:53/udp" {
		t.Errorf("String() = %q", got)
	}
}

// TestHostBindings expands every node's rules on the publish address, with
// tcp as the default protocol, and refuses a malformed rule.
func TestHostBindings(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	nodes := []schema.Node{
		{Name: "influx", PublishedPorts: []string{"8086:8086/tcp", "8089:8089/udp"}},
		{Name: "plc"},
		{Name: "grafana", PublishedPorts: []string{"3000:3000"}},
	}
	got, err := HostBindings(nodes, addr)
	if err != nil {
		t.Fatal(err)
	}
	want := []NodeBinding{
		{Node: "influx", HostBinding: bind("127.0.0.1", 8086, schema.PortTCP)},
		{Node: "influx", HostBinding: bind("127.0.0.1", 8089, schema.PortUDP)},
		{Node: "grafana", HostBinding: bind("127.0.0.1", 3000, schema.PortTCP)},
	}
	if len(got) != len(want) {
		t.Fatalf("HostBindings = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("binding %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if _, err := HostBindings([]schema.Node{{Name: "bad", PublishedPorts: []string{"8086"}}}, addr); err == nil {
		t.Error("malformed rule accepted")
	}
}

// TestPortClaims claims atomically, lets a scenario overlap only itself,
// and frees a released scenario's bindings.
func TestPortClaims(t *testing.T) {
	c := NewPortClaims()
	a := []NodeBinding{{Node: "influx", HostBinding: bind("127.0.0.1", 8086, schema.PortTCP)}}
	if conflicts := c.Claim("a", a); conflicts != nil {
		t.Fatalf("first claim conflicts: %+v", conflicts)
	}
	if h, ok := c.Holder(bind("0.0.0.0", 8086, schema.PortTCP)); !ok || h != (PortHolder{Scenario: "a", Node: "influx"}) {
		t.Errorf("Holder = %+v, %v", h, ok)
	}
	if _, ok := c.Holder(bind("127.0.0.1", 8086, schema.PortUDP)); ok {
		t.Error("udp reported held")
	}
	// A scenario's own claim never conflicts with it
	if conflicts := c.Claim("a", a); conflicts != nil {
		t.Errorf("own claim conflicts: %+v", conflicts)
	}
	b := []NodeBinding{
		{Node: "grafana", HostBinding: bind("127.0.0.1", 3000, schema.PortTCP)},
		{Node: "influx", HostBinding: bind("0.0.0.0", 8086, schema.PortTCP)},
	}
	conflicts := c.Claim("b", b)
	if len(conflicts) != 1 || conflicts[0].Binding != b[1] || conflicts[0].Holder != (PortHolder{Scenario: "a", Node: "influx"}) {
		t.Fatalf("Claim(b) conflicts = %+v", conflicts)
	}
	// A refused claim records nothing
	if _, ok := c.Holder(b[0].HostBinding); ok {
		t.Error("refused claim recorded a binding")
	}
	c.Release("a")
	if conflicts := c.Claim("b", b); conflicts != nil {
		t.Errorf("claim after release conflicts: %+v", conflicts)
	}
}
