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

// TestHostBindingString writes both families with the protocol.
func TestHostBindingString(t *testing.T) {
	if got := bind("127.0.0.1", 8086, schema.PortTCP).String(); got != "127.0.0.1:8086/tcp" {
		t.Errorf("String() = %q", got)
	}
	if got := bind("::1", 53, schema.PortUDP).String(); got != "[::1]:53/udp" {
		t.Errorf("String() = %q", got)
	}
}

// TestHostBindings expands every node's published ports on the publish address,
// in order.
func TestHostBindings(t *testing.T) {
	addr := netip.MustParseAddr("127.0.0.1")
	nodes := []schema.Node{
		{Name: "influx", PublishedPorts: []schema.PublishedPort{{HostPort: 8086, ContainerPort: 8086, Proto: schema.PortTCP}, {HostPort: 8089, ContainerPort: 8089, Proto: schema.PortUDP}}},
		{Name: "plc"},
		{Name: "grafana", PublishedPorts: []schema.PublishedPort{{HostPort: 3000, ContainerPort: 3000, Proto: schema.PortTCP}}},
	}
	got := HostBindings(nodes, addr)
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
}
