package api

import (
	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoDockerInventory converts the host's Docker inventory to its wire
// shape.
func toProtoDockerInventory(inv orchestration.DockerInventory) *heraclesv1.ListDockerResourcesResponse {
	out := &heraclesv1.ListDockerResourcesResponse{
		Containers: make([]*heraclesv1.DockerContainerInfo, len(inv.Containers)),
		Images:     make([]*heraclesv1.DockerImageInfo, len(inv.Images)),
		Volumes:    make([]*heraclesv1.DockerVolumeInfo, len(inv.Volumes)),
		Networks:   make([]*heraclesv1.DockerNetworkInfo, len(inv.Networks)),
		BuildCache: &heraclesv1.DockerBuildCacheInfo{
			Records:          clampInt32(inv.BuildCache.Records),
			SizeBytes:        inv.BuildCache.SizeBytes,
			ReclaimableBytes: inv.BuildCache.ReclaimableBytes,
		},
	}
	for i, c := range inv.Containers {
		out.Containers[i] = &heraclesv1.DockerContainerInfo{
			Id: c.ID, Name: c.Name, Image: c.Image, State: c.State, Status: c.Status,
			CreatedAt: c.CreatedAt, SizeBytes: c.SizeBytes, IsHeracles: c.IsHeracles,
			ScenarioId: c.Scenario, Node: c.Node, HomeId: c.Home, ThisHome: c.ThisHome,
		}
	}
	for i, img := range inv.Images {
		out.Images[i] = &heraclesv1.DockerImageInfo{
			Id: img.ID, Repository: img.Repository, Tag: img.Tag, SizeBytes: img.SizeBytes,
			CreatedAt: img.CreatedAt, InUse: img.InUse, IsHeracles: img.IsHeracles,
		}
	}
	for i, v := range inv.Volumes {
		out.Volumes[i] = &heraclesv1.DockerVolumeInfo{
			Name: v.Name, Driver: v.Driver, SizeBytes: v.SizeBytes, InUse: v.InUse, IsHeracles: v.IsHeracles,
			ScenarioId: v.Scenario, HomeId: v.Home, ThisHome: v.ThisHome,
		}
	}
	for i, n := range inv.Networks {
		out.Networks[i] = &heraclesv1.DockerNetworkInfo{
			Id: n.ID, Name: n.Name, Driver: n.Driver, Builtin: n.Builtin, IsHeracles: n.IsHeracles,
			ScenarioId: n.Scenario, InUse: n.InUse, HomeId: n.Home, ThisHome: n.ThisHome,
		}
	}
	return out
}
