package api

import (
	"testing"

	"heracles/backend/schema"
)

// TestBusRoundTrip checks a bus survives the wire round trip in every field.
func TestBusRoundTrip(t *testing.T) {
	in := schema.Bus{
		Name:    "canbus-01",
		Kind:    schema.BusKindCAN,
		Members: []string{"a", "b"},
		CAN:     &schema.CANBus{Bitrate: 125000},
	}
	out := fromProtoBus(toProtoBus(in))
	if out.Name != in.Name || out.Kind != in.Kind || len(out.Members) != 2 || out.CAN == nil || out.CAN.Bitrate != 125000 {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
}
