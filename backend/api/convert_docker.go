package api

import (
	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoDockerInventory converts the host's Docker inventory to its wire
// shape.
func toProtoDockerInventory(inv orchestration.DockerInventory) *heraclesv1.ListDockerResourcesResponse {
	out := &heraclesv1.ListDockerResourcesResponse{
		BuildCacheRecords: clampInt32(inv.BuildCacheRecords),
		ContainerSpace:    &heraclesv1.DockerSpace{SizeBytes: inv.ContainerSpace.SizeBytes, ReclaimableBytes: inv.ContainerSpace.ReclaimableBytes},
		ImageSpace:        &heraclesv1.DockerSpace{SizeBytes: inv.ImageSpace.SizeBytes, ReclaimableBytes: inv.ImageSpace.ReclaimableBytes},
		VolumeSpace:       &heraclesv1.DockerSpace{SizeBytes: inv.VolumeSpace.SizeBytes, ReclaimableBytes: inv.VolumeSpace.ReclaimableBytes},
		BuildCacheSpace:   &heraclesv1.DockerSpace{SizeBytes: inv.BuildCacheSpace.SizeBytes, ReclaimableBytes: inv.BuildCacheSpace.ReclaimableBytes},
	}
	for _, c := range inv.Containers {
		out.Containers = append(out.Containers, &heraclesv1.DockerContainerInfo{
			Id: c.ID, Name: c.Name, Image: c.Image, State: string(c.State), Status: c.Status,
			CreatedAt: c.CreatedAt, SizeBytes: c.SizeBytes, IsHeracles: c.Home != "",
			ScenarioId: c.Scenario, Node: c.Node,
		})
	}
	for _, img := range inv.Images {
		out.Images = append(out.Images, &heraclesv1.DockerImageInfo{
			Id: img.ID, Tags: img.Tags, SizeBytes: img.SizeBytes,
			CreatedAt: img.CreatedAt, InUse: img.InUse, IsHeracles: img.IsHeracles,
		})
	}
	for _, v := range inv.Volumes {
		out.Volumes = append(out.Volumes, &heraclesv1.DockerVolumeInfo{Name: v.Name, Driver: v.Driver, SizeBytes: v.SizeBytes, InUse: v.InUse})
	}
	for _, n := range inv.Networks {
		out.Networks = append(out.Networks, &heraclesv1.DockerNetworkInfo{
			Id: n.ID, Name: n.Name, Driver: n.Driver, Builtin: n.Builtin, IsHeracles: n.Home != "",
			ScenarioId: n.Scenario, InUse: n.InUse,
		})
	}
	return out
}
