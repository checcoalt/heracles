package api

import (
	"reflect"
	"testing"

	"heracles/backend/schema"
)

// TestBusRoundTrip checks a bus survives the wire round trip in every field.
func TestBusRoundTrip(t *testing.T) {
	in := schema.Bus{
		Name:    "canbus-01",
		Members: []schema.Endpoint{{Node: "a", Iface: "can0"}, {Node: "b", Iface: "can1"}},
		Bitrate: 125000,
	}
	if out := fromProtoBus(toProtoBus(in)); !reflect.DeepEqual(out, in) {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
}
