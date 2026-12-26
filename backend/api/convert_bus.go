package api

import (
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoBus converts a domain bus to its wire shape.
func toProtoBus(b schema.Bus) *heraclesv1.Bus {
	return &heraclesv1.Bus{
		Name:    b.Name,
		Members: mapSlice(b.Members, toProtoEndpoint),
		Bitrate: int32(b.Bitrate), // #nosec G115 -- at most MaxCANBitrate
	}
}

// fromProtoBus is the inverse of toProtoBus.
func fromProtoBus(b *heraclesv1.Bus) schema.Bus {
	return schema.Bus{Name: b.GetName(), Members: mapSlice(b.GetMembers(), fromProtoEndpoint), Bitrate: int(b.GetBitrate())}
}
