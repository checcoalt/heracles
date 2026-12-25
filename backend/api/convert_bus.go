package api

import (
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoBus converts a domain bus to its wire shape.
func toProtoBus(b schema.Bus) *heraclesv1.Bus {
	out := &heraclesv1.Bus{
		Name:    b.Name,
		Kind:    string(b.Kind),
		Members: b.Members,
	}
	if b.CAN != nil {
		out.Can = &heraclesv1.CanBus{Bitrate: int32(b.CAN.Bitrate)} // #nosec G115 -- at most MaxCANBitrate
	}
	return out
}

// fromProtoBus is the inverse of toProtoBus.
func fromProtoBus(b *heraclesv1.Bus) schema.Bus {
	out := schema.Bus{Name: b.GetName(), Kind: schema.BusKind(b.GetKind()), Members: b.GetMembers()}
	if c := b.GetCan(); c != nil {
		out.CAN = &schema.CANBus{Bitrate: int(c.GetBitrate())}
	}
	return out
}
