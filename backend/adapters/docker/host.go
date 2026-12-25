package docker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"heracles/backend/logging"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

// ResourceKind names one kind of host Docker resource, as Prune and
// RemoveResource take it.
type ResourceKind string

const (
	// KindContainers are containers; a prune removes the stopped ones no
	// scenario owns.
	KindContainers ResourceKind = "containers"
	// KindImages are images; a prune removes every one no container uses.
	KindImages ResourceKind = "images"
	// KindBuildCache is the builder's cache; a prune removes what no build uses.
	KindBuildCache ResourceKind = "build_cache"
	// KindVolumes are volumes; a prune removes every one no container uses.
	KindVolumes ResourceKind = "volumes"
	// KindNetworks are networks; a prune removes every one no live container is
	// attached to and no scenario owns.
	KindNetworks ResourceKind = "networks"
)

// builtinNetworks are the daemon's own networks, which it never removes.
var builtinNetworks = []string{"bridge", "host", "none"}

// HostContainerInfo is one container observed on the daemon, whether or not
// Heracles created it.
type HostContainerInfo struct {
	// ID is the container's full daemon id.
	ID string
	// Name is the container's name without the daemon's leading slash.
	Name string
	// Image is the image reference the container was created from.
	Image string
	// State is the daemon's lifecycle state.
	State ContainerStatus
	// Status is the daemon's human-readable status line ("Up 2 hours").
	Status string
	// CreatedAt is the creation time as a Unix timestamp in seconds.
	CreatedAt int64
	// SizeBytes is what the container wrote over its image.
	SizeBytes int64
	// Home is the home id of the Heracles instance that made the container
	// (its HomeLabel), empty for anyone else's.
	Home string
	// Scenario is the scenario id of the container's ScenarioLabel, empty
	// without one.
	Scenario string
	// Node is the node name of the container's NodeLabel, empty without one.
	Node string
}

// HostImageInfo is one image present on the daemon, whether or not Heracles
// built it.
type HostImageInfo struct {
	// ID is the image's full daemon id.
	ID string
	// Tags are the image's "repository:tag" references, empty when untagged.
	Tags []string
	// SizeBytes is the image's size, the layers it shares with others included.
	SizeBytes int64
	// CreatedAt is the build time as a Unix timestamp in seconds.
	CreatedAt int64
	// InUse reports whether a container, running or stopped, uses the image.
	InUse bool
	// IsHeracles reports whether Heracles built the image (its ImageLabel).
	IsHeracles bool
}

// HostVolumeInfo is one volume on the daemon.
type HostVolumeInfo struct {
	Name   string
	Driver string
	// SizeBytes is the volume's size, -1 when the driver does not report it.
	SizeBytes int64
	// InUse reports whether a container, running or stopped, mounts the volume.
	InUse bool
}

// HostNetworkInfo is one network on the daemon.
type HostNetworkInfo struct {
	ID     string
	Name   string
	Driver string
	// Builtin marks the daemon's own networks, which it never removes.
	Builtin bool
	// Home is the home id of the Heracles instance that made the network (its
	// HomeLabel), empty for anyone else's.
	Home string
	// Scenario is the scenario id of the network's ScenarioLabel, empty
	// without one.
	Scenario string
	// InUse reports whether a live container is attached to the network. A
	// stopped one holds no endpoint, so the daemon removes its network.
	InUse bool
}

// DiskSpace is the disk space one kind of resource takes.
type DiskSpace struct {
	// SizeBytes is the kind's total, a shared layer counted once.
	SizeBytes int64
	// ReclaimableBytes is what a prune of the kind would free.
	ReclaimableBytes int64
}

// HostInventory is every Docker resource on the host, with the space each
// kind takes; networks take none.
type HostInventory struct {
	Containers []HostContainerInfo
	Images     []HostImageInfo
	Volumes    []HostVolumeInfo
	Networks   []HostNetworkInfo
	// BuildCacheRecords is how many records the builder's cache holds.
	BuildCacheRecords int

	ContainerSpace, ImageSpace, VolumeSpace, BuildCacheSpace DiskSpace
}

// PruneResult is what a prune reclaimed.
type PruneResult struct {
	// Deleted is how many resources it removed.
	Deleted int
	// SpaceReclaimedBytes is the disk space it freed.
	SpaceReclaimedBytes uint64
}

// HostInventory lists every container, image, volume and network on the
// daemon, with the sizes and totals the daemon reports.
func (c *Client) HostInventory(ctx context.Context) (HostInventory, error) {
	usage, err := c.api.DiskUsage(ctx, client.DiskUsageOptions{Containers: true, Images: true, BuildCache: true, Volumes: true, Verbose: true})
	if err != nil {
		return HostInventory{}, fmt.Errorf("disk usage: %w", err)
	}
	nets, err := c.api.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return HostInventory{}, fmt.Errorf("list networks: %w", err)
	}
	inv := HostInventory{
		Containers: mapItems(usage.Containers.Items, hostContainer),
		Images:     mapItems(usage.Images.Items, hostImage),
		Volumes:    mapItems(usage.Volumes.Items, hostVolume),
		Networks:   mapItems(nets.Items, hostNetwork),

		BuildCacheRecords: len(usage.BuildCache.Items),
		ContainerSpace:    DiskSpace{usage.Containers.TotalSize, prunableContainerBytes(usage.Containers.Items)},
		ImageSpace:        DiskSpace{usage.Images.TotalSize, usage.Images.Reclaimable},
		VolumeSpace:       DiskSpace{usage.Volumes.TotalSize, usage.Volumes.Reclaimable},
		BuildCacheSpace:   DiskSpace{usage.BuildCache.TotalSize, usage.BuildCache.Reclaimable},
	}
	// The network list names no container: mark use from the containers' side
	attached := attachedNetworks(usage.Containers.Items)
	for i := range inv.Networks {
		inv.Networks[i].InUse = attached[inv.Networks[i].ID]
	}
	logging.Trace(ctx, nil, "listed host resources", "containers", len(inv.Containers), "images", len(inv.Images), "volumes", len(inv.Volumes), "networks", len(inv.Networks))
	return inv, nil
}

// live reports whether a container has a process, so that it holds its
// network endpoints and no prune removes it.
func live(s container.Summary) bool {
	return s.State == container.StateRunning || s.State == container.StatePaused || s.State == container.StateRestarting
}

// prunableContainerBytes is what a container prune would free: the daemon's
// own figure counts the stopped nodes of scenarios, which Prune keeps.
func prunableContainerBytes(containers []container.Summary) int64 {
	var size int64
	for _, s := range containers {
		if !live(s) && s.Labels[HomeLabel] == "" {
			size += s.SizeRw
		}
	}
	return size
}

// attachedNetworks is the set of network ids at least one live container is
// attached to.
func attachedNetworks(containers []container.Summary) map[string]bool {
	ids := make(map[string]bool)
	for _, s := range containers {
		if s.NetworkSettings == nil || !live(s) {
			continue
		}
		for _, endpoint := range s.NetworkSettings.Networks {
			if endpoint != nil {
				ids[endpoint.NetworkID] = true
			}
		}
	}
	return ids
}

// mapItems converts every item with convert.
func mapItems[T, U any](items []T, convert func(T) U) []U {
	out := make([]U, len(items))
	for i, item := range items {
		out[i] = convert(item)
	}
	return out
}

// hostContainer converts a daemon container summary.
func hostContainer(s container.Summary) HostContainerInfo {
	info := HostContainerInfo{
		ID:        s.ID,
		Image:     s.Image,
		State:     ContainerStatus(s.State),
		Status:    s.Status,
		CreatedAt: s.Created,
		SizeBytes: s.SizeRw,
		Home:      s.Labels[HomeLabel],
		Scenario:  s.Labels[ScenarioLabel],
		Node:      s.Labels[NodeLabel],
	}
	// A container caught during its removal may have lost its name
	if len(s.Names) > 0 {
		info.Name = strings.TrimPrefix(s.Names[0], "/")
	}
	return info
}

// hostImage converts a daemon image summary; Containers is -1 when the
// daemon did not count, read as unused.
func hostImage(s image.Summary) HostImageInfo {
	return HostImageInfo{
		ID:         s.ID,
		Tags:       s.RepoTags,
		SizeBytes:  s.Size,
		CreatedAt:  s.Created,
		InUse:      s.Containers > 0,
		IsHeracles: s.Labels[ImageLabel] != "",
	}
}

// hostVolume converts a daemon volume; without usage data its size is -1.
func hostVolume(v volume.Volume) HostVolumeInfo {
	info := HostVolumeInfo{Name: v.Name, Driver: v.Driver, SizeBytes: -1}
	if v.UsageData != nil {
		info.SizeBytes = v.UsageData.Size
		info.InUse = v.UsageData.RefCount > 0
	}
	return info
}

// hostNetwork converts a daemon network summary; HostInventory fills InUse.
func hostNetwork(s network.Summary) HostNetworkInfo {
	return HostNetworkInfo{
		ID:       s.ID,
		Name:     s.Name,
		Driver:   s.Driver,
		Builtin:  slices.Contains(builtinNetworks, s.Name),
		Home:     s.Labels[HomeLabel],
		Scenario: s.Labels[ScenarioLabel],
	}
}

// Prune removes the host's unused resources of kind, whoever made them:
// stopped containers, networks no live container is attached to, images and
// volumes no container uses, or the unused build cache. A scenario's
// containers and network are kept, whichever home it belongs to: a stopped
// node is started again from its container, and a network waits for its first
// node.
func (c *Client) Prune(ctx context.Context, kind ResourceKind) (PruneResult, error) {
	res, err := c.prune(ctx, kind)
	if err != nil {
		return PruneResult{}, fmt.Errorf("prune %s: %w", kind, err)
	}
	logging.Trace(ctx, nil, "pruned resources", "kind", kind, "deleted", res.Deleted, "space_reclaimed_bytes", res.SpaceReclaimedBytes)
	return res, nil
}

// prune dispatches one prune by kind.
func (c *Client) prune(ctx context.Context, kind ResourceKind) (PruneResult, error) {
	notOwned := client.Filters{}.Add("label!", HomeLabel)
	switch kind {
	case KindContainers:
		r, err := c.api.ContainerPrune(ctx, client.ContainerPruneOptions{Filters: notOwned})
		return PruneResult{Deleted: len(r.Report.ContainersDeleted), SpaceReclaimedBytes: r.Report.SpaceReclaimed}, err
	case KindImages:
		return c.pruneImages(ctx)
	case KindVolumes:
		// All reaches named volumes too, not only anonymous ones
		r, err := c.api.VolumePrune(ctx, client.VolumePruneOptions{All: true})
		return PruneResult{Deleted: len(r.Report.VolumesDeleted), SpaceReclaimedBytes: r.Report.SpaceReclaimed}, err
	case KindNetworks:
		r, err := c.api.NetworkPrune(ctx, client.NetworkPruneOptions{Filters: notOwned})
		return PruneResult{Deleted: len(r.Report.NetworksDeleted)}, err
	case KindBuildCache:
		r, err := c.api.BuildCachePrune(ctx, client.BuildCachePruneOptions{All: true})
		return PruneResult{Deleted: len(r.Report.CachesDeleted), SpaceReclaimedBytes: r.Report.SpaceReclaimed}, err
	}
	return PruneResult{}, errors.New("unknown resource kind")
}

// pruneImages removes every image no container uses. The daemon reports each
// tag and layer it dropped, so the images are counted by the ids listed
// before.
func (c *Client) pruneImages(ctx context.Context) (PruneResult, error) {
	listed, err := c.api.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return PruneResult{}, err
	}
	// dangling=false widens the prune from untagged images to every unused one
	r, err := c.api.ImagePrune(ctx, client.ImagePruneOptions{Filters: client.Filters{}.Add("dangling", "false")})
	res := PruneResult{SpaceReclaimedBytes: r.Report.SpaceReclaimed}
	for _, d := range r.Report.ImagesDeleted {
		if slices.ContainsFunc(listed.Items, func(s image.Summary) bool { return s.ID == d.Deleted }) {
			res.Deleted++
		}
	}
	return res, err
}

// RemoveResource removes one resource by id (a volume's is its name),
// whoever made it; one already gone counts as removed. A container goes in
// any state; an image a container uses, a volume one mounts and a network a
// live one is attached to are refused (Refused). The build cache has no
// single resource to remove.
func (c *Client) RemoveResource(ctx context.Context, kind ResourceKind, id string) error {
	switch kind {
	case KindContainers:
		return c.Remove(ctx, id)
	case KindNetworks:
		return c.RemoveNetwork(ctx, id)
	case KindImages:
		return c.removeImage(ctx, id)
	case KindVolumes:
		return c.removeVolume(ctx, id)
	}
	return fmt.Errorf("remove %s %s: not a kind removed by id", kind, id)
}

// removeVolume removes one volume by name; one already gone counts as removed.
func (c *Client) removeVolume(ctx context.Context, name string) error {
	if _, err := c.api.VolumeRemove(ctx, name, client.VolumeRemoveOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove volume %s: %w", name, err)
	}
	logging.Trace(ctx, nil, "removed volume", "volume", name)
	return nil
}

// removeImage removes one image by id, with all its tags and the untagged
// parents only it needs; one already gone counts as removed. The daemon wants
// force for an image with several tags, but force would also take an image a
// stopped container uses, so it is given only when no container uses it.
func (c *Client) removeImage(ctx context.Context, id string) error {
	img, err := c.api.ImageInspect(ctx, id)
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect image %s: %w", id, err)
	}
	force := false
	if len(img.RepoTags) > 1 {
		containers, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true})
		if err != nil {
			return fmt.Errorf("list the containers of image %s: %w", id, err)
		}
		force = !slices.ContainsFunc(containers.Items, func(s container.Summary) bool { return s.ImageID == img.ID })
	}
	if _, err := c.api.ImageRemove(ctx, id, client.ImageRemoveOptions{Force: force, PruneChildren: true}); err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove image %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "removed image", "image_id", id, "force", force)
	return nil
}
