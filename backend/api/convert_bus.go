package api

import (
	"fmt"

	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// busKindToProto and protoToBusKind are the one authored mapping between the
// domain's BusKind string enum and the wire's BusKind int enum; a test
// asserts they are exact inverses.
var busKindToProto = map[schema.BusKind]heraclesv1.BusKind{
	schema.BusKindCAN: heraclesv1.BusKind_BUS_KIND_CAN,
}

var protoToBusKind = invert(busKindToProto)

// toProtoBus converts a domain bus to its wire shape.
func toProtoBus(b schema.Bus) *heraclesv1.Bus {
	out := &heraclesv1.Bus{
		Name:    b.Name,
		Kind:    busKindToProto[b.Kind],
		Members: b.Members,
	}
	if b.CAN != nil {
		out.Can = &heraclesv1.CanBus{Bitrate: int32(b.CAN.Bitrate)} // #nosec G115 -- at most MaxCANBitrate
	}
	return out
}

// fromProtoBus converts a wire bus to its domain shape. It fails only on an
// unknown enum value; every range and cross-field rule is scenario
// validation's, applied when the topology is saved.
func fromProtoBus(b *heraclesv1.Bus) (schema.Bus, error) {
	kind, ok := protoToBusKind[b.GetKind()]
	if !ok {
		return schema.Bus{}, fmt.Errorf("bus %q: unknown kind %v", b.GetName(), b.GetKind())
	}
	out := schema.Bus{Name: b.GetName(), Kind: kind, Members: b.GetMembers()}
	if c := b.GetCan(); c != nil {
		out.CAN = &schema.CANBus{Bitrate: int(c.GetBitrate())}
	}
	return out, nil
}
