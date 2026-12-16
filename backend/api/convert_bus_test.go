package api

import (
	"testing"

	"heracles/backend/schema"
)

// TestBusKindMapsAreInverses checks the domain and wire bus kinds map one to
// one, so neither direction can drift from the other.
func TestBusKindMapsAreInverses(t *testing.T) {
	if len(busKindToProto) != len(protoToBusKind) {
		t.Fatalf("busKindToProto has %d entries, protoToBusKind has %d", len(busKindToProto), len(protoToBusKind))
	}
	for domain, wire := range busKindToProto {
		if got := protoToBusKind[wire]; got != domain {
			t.Errorf("protoToBusKind[%v] = %v, want %v", wire, got, domain)
		}
	}
}

// TestBusRoundTrip checks a bus survives the wire round trip in every field.
func TestBusRoundTrip(t *testing.T) {
	in := schema.Bus{
		Name:    "canbus-01",
		Kind:    schema.BusKindCAN,
		Members: []string{"a", "b"},
		CAN:     &schema.CANBus{Bitrate: 125000},
	}
	out, err := fromProtoBus(toProtoBus(in))
	if err != nil {
		t.Fatalf("fromProtoBus: %v", err)
	}
	if out.Name != in.Name || out.Kind != in.Kind || len(out.Members) != 2 || out.CAN == nil || out.CAN.Bitrate != 125000 {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
}
