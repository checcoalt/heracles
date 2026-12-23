package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"heracles/backend/logging"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

// ResourceKind names one kind of host Docker resource the manager lists and
// prunes.
type ResourceKind string

const (
	// KindContainers are containers; a prune removes the stopped ones.
	KindContainers ResourceKind = "containers"
	// KindImages are images; a prune removes every one no container uses.
	KindImages ResourceKind = "images"
	// KindBuildCache is the builder's cache; a prune removes what no build uses.
	KindBuildCache ResourceKind = "build_cache"
	// KindVolumes are volumes; a prune removes every one no container uses.
	KindVolumes ResourceKind = "volumes"
	// KindNetworks are networks; a prune removes every one no container uses.
	KindNetworks ResourceKind = "networks"
)

// builtinNetworks are the daemon's own networks, which it never removes.
var builtinNetworks = []string{"bridge", "host", "none"}

// HostContainerInfo is one container observed on the daemon, whether or not
// Heracles created it.
type HostContainerInfo struct {
	// ID is the container's full daemon id.
	ID string
	// Name is the container's name without the daemon's leading slash,
	// or its short id when it has no name.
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
	// IsHeracles reports whether the container carries Heracles' ownership label.
	IsHeracles bool
	// Home is the home id of the container's HomeLabel, empty without one.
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
	// Repository is the image's repository, or "<none>" when untagged.
	Repository string
	// Tag is the image's tag, or "<none>" when untagged.
	Tag string
	// SizeBytes is the image's size on disk.
	SizeBytes int64
	// CreatedAt is the build time as a Unix timestamp in seconds.
	CreatedAt int64
	// InUse reports whether a container, running or stopped, uses the image.
	InUse bool
	// IsHeracles reports whether Heracles built the image or it lives in
	// Heracles' image namespace.
	IsHeracles bool
}

// HostVolumeInfo is one volume on the daemon.
type HostVolumeInfo struct {
	Name   string
	Driver string
	// SizeBytes is the volume's size, -1 when the driver does not report it.
	SizeBytes int64
	// InUse reports whether a container mounts the volume.
	InUse bool
	// IsHeracles reports whether the volume carries Heracles' ownership label.
	IsHeracles bool
	// Home is the home id of the volume's HomeLabel, empty without one.
	Home string
	// Scenario is the scenario id of the volume's ScenarioLabel, empty
	// without one.
	Scenario string
}

// HostNetworkInfo is one network on the daemon.
type HostNetworkInfo struct {
	ID     string
	Name   string
	Driver string
	// Builtin marks the daemon's own networks, which no prune removes.
	Builtin bool
	// IsHeracles reports whether the network is a scenario's.
	IsHeracles bool
	// Home is the home id of the network's HomeLabel, empty without one.
	Home string
	// Scenario is the scenario id of the network's ScenarioLabel, empty
	// without one.
	Scenario string
	// InUse reports whether a container, running or stopped, is attached to
	// the network.
	InUse bool
}

// BuildCacheInfo sums up the builder's cache, which has no owner.
type BuildCacheInfo struct {
	// Records is how many cache records it holds.
	Records int
	// SizeBytes is the whole cache's size.
	SizeBytes int64
	// ReclaimableBytes is what a prune would free: the records no build uses.
	ReclaimableBytes int64
}

// HostInventory is every Docker resource on the host, with its size.
type HostInventory struct {
	Containers []HostContainerInfo
	Images     []HostImageInfo
	Volumes    []HostVolumeInfo
	Networks   []HostNetworkInfo
	BuildCache BuildCacheInfo
}

// PruneResult is what a prune reclaimed.
type PruneResult struct {
	// Deleted is how many resources it removed; the build cache counts none.
	Deleted int
	// SpaceReclaimedBytes is the disk space it freed.
	SpaceReclaimedBytes uint64
}

// HostInventory lists every container, image, volume and network on the
// daemon, and sums up its build cache, with the sizes the daemon reports.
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
		BuildCache: BuildCacheInfo{
			Records:          len(usage.BuildCache.Items),
			SizeBytes:        usage.BuildCache.TotalSize,
			ReclaimableBytes: usage.BuildCache.Reclaimable,
		},
	}
	// The network list names no container: mark use from the containers' side
	attached := attachedNetworks(usage.Containers.Items)
	for i := range inv.Networks {
		inv.Networks[i].InUse = attached[inv.Networks[i].ID]
	}
	logging.Trace(ctx, nil, "listed host resources", "containers", len(inv.Containers), "images", len(inv.Images), "volumes", len(inv.Volumes), "networks", len(inv.Networks))
	return inv, nil
}

// attachedNetworks is the set of network ids at least one of containers,
// running or stopped, is attached to.
func attachedNetworks(containers []container.Summary) map[string]bool {
	ids := make(map[string]bool)
	for _, s := range containers {
		if s.NetworkSettings == nil {
			continue
		}
		for _, endpoint := range s.NetworkSettings.Networks {
			if endpoint != nil && endpoint.NetworkID != "" {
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
	return HostContainerInfo{
		ID:         s.ID,
		Name:       containerName(s.ID, s.Names),
		Image:      s.Image,
		State:      ContainerStatus(s.State),
		Status:     s.Status,
		CreatedAt:  s.Created,
		SizeBytes:  s.SizeRw,
		IsHeracles: s.Labels[ScenarioLabel] != "",
		Home:       s.Labels[HomeLabel],
		Scenario:   s.Labels[ScenarioLabel],
		Node:       s.Labels[NodeLabel],
	}
}

// hostImage converts a daemon image summary; Containers is -1 when the
// daemon did not count, read as unused.
func hostImage(s image.Summary) HostImageInfo {
	repo, tag := displayRepoTag(s.RepoTags)
	return HostImageInfo{
		ID:         s.ID,
		Repository: repo,
		Tag:        tag,
		SizeBytes:  s.Size,
		CreatedAt:  s.Created,
		InUse:      s.Containers > 0,
		IsHeracles: s.Labels[ImageLabel] != "" || strings.HasPrefix(repo, ImageNamespace+"/"),
	}
}

// hostVolume converts a daemon volume; without usage data its size is -1.
func hostVolume(v volume.Volume) HostVolumeInfo {
	info := HostVolumeInfo{Name: v.Name, Driver: v.Driver, SizeBytes: -1, IsHeracles: v.Labels[ScenarioLabel] != "", Home: v.Labels[HomeLabel], Scenario: v.Labels[ScenarioLabel]}
	if v.UsageData != nil {
		info.SizeBytes = v.UsageData.Size
		info.InUse = v.UsageData.RefCount > 0
	}
	return info
}

// hostNetwork converts a daemon network summary; HostInventory fills InUse.
func hostNetwork(s network.Summary) HostNetworkInfo {
	return HostNetworkInfo{
		ID:         s.ID,
		Name:       s.Name,
		Driver:     s.Driver,
		Builtin:    slices.Contains(builtinNetworks, s.Name),
		IsHeracles: s.Labels[NetworkLabel] != "",
		Home:       s.Labels[HomeLabel],
		Scenario:   s.Labels[ScenarioLabel],
	}
}

// Prune removes the host's unused resources of kind, one of the ResourceKind
// values: stopped containers, or images, volumes and networks no container
// uses, or the unused build cache, whoever made them.
func (c *Client) Prune(ctx context.Context, kind string) (PruneResult, error) {
	res, err := c.prune(ctx, ResourceKind(kind))
	if err != nil {
		return PruneResult{}, err
	}
	logging.Trace(ctx, nil, "pruned resources", "kind", kind, "deleted", res.Deleted, "space_reclaimed_bytes", res.SpaceReclaimedBytes)
	return res, nil
}

// prune dispatches one prune by kind.
func (c *Client) prune(ctx context.Context, kind ResourceKind) (PruneResult, error) {
	switch kind {
	case KindContainers:
		r, err := c.api.ContainerPrune(ctx, client.ContainerPruneOptions{})
		return PruneResult{Deleted: len(r.Report.ContainersDeleted), SpaceReclaimedBytes: r.Report.SpaceReclaimed}, wrap("prune containers", err)
	case KindImages:
		// dangling=false widens the prune from untagged images to every unused one
		before, err := c.api.ImageList(ctx, client.ImageListOptions{})
		if err != nil {
			return PruneResult{}, wrap("prune images", err)
		}
		r, err := c.api.ImagePrune(ctx, client.ImagePruneOptions{Filters: client.Filters{}.Add("dangling", "false")})
		if err != nil {
			return PruneResult{}, wrap("prune images", err)
		}
		// The report also lists every tag and layer it dropped
		after, err := c.api.ImageList(ctx, client.ImageListOptions{})
		return PruneResult{Deleted: max(0, len(before.Items)-len(after.Items)), SpaceReclaimedBytes: r.Report.SpaceReclaimed}, wrap("prune images", err)
	case KindVolumes:
		// All reaches named volumes too, not only anonymous ones
		r, err := c.api.VolumePrune(ctx, client.VolumePruneOptions{All: true})
		return PruneResult{Deleted: len(r.Report.VolumesDeleted), SpaceReclaimedBytes: r.Report.SpaceReclaimed}, wrap("prune volumes", err)
	case KindNetworks:
		r, err := c.api.NetworkPrune(ctx, client.NetworkPruneOptions{})
		return PruneResult{Deleted: len(r.Report.NetworksDeleted)}, wrap("prune networks", err)
	case KindBuildCache:
		r, err := c.api.BuildCachePrune(ctx, client.BuildCachePruneOptions{All: true})
		return PruneResult{SpaceReclaimedBytes: r.Report.SpaceReclaimed}, wrap("prune build cache", err)
	}
	return PruneResult{}, fmt.Errorf("unknown resource kind %q", kind)
}

// wrap prefixes a non-nil err with what failed; nil stays nil.
func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// RemoveVolume removes one volume by name; the daemon refuses one in use.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	if _, err := c.api.VolumeRemove(ctx, name, client.VolumeRemoveOptions{}); err != nil {
		return fmt.Errorf("remove volume %s: %w", name, err)
	}
	logging.Trace(ctx, nil, "removed volume", "volume", name)
	return nil
}

// containerName is a container's display name: its first name without the
// leading slash, or its short id when unnamed.
func containerName(id string, names []string) string {
	if len(names) > 0 {
		return strings.TrimPrefix(names[0], "/")
	}
	const shortIDLen = 12
	if len(id) > shortIDLen {
		return id[:shortIDLen]
	}
	return id
}

// parseRepoTag splits "repository:tag" on the last colon after the last
// slash, so a registry port is not mistaken for a tag; no tag returns "".
func parseRepoTag(ref string) (repo, tag string) {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, ""
}

// displayRepoTag is the repository and tag of an image's first reference,
// each "<none>" when absent.
func displayRepoTag(repoTags []string) (repo, tag string) {
	repo, tag = "<none>", "<none>"
	if len(repoTags) == 0 {
		return repo, tag
	}
	r, t := parseRepoTag(repoTags[0])
	if r != "" {
		repo = r
	}
	if t != "" {
		tag = t
	}
	return repo, tag
}

// RemoveImage removes one image by id or reference. force also detaches its
// other tags and removes an image a stopped container still uses; without it
// the daemon refuses an image in use.
func (c *Client) RemoveImage(ctx context.Context, id string, force bool) error {
	if _, err := c.api.ImageRemove(ctx, id, client.ImageRemoveOptions{Force: force}); err != nil {
		return fmt.Errorf("remove image %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "removed image", "image_id", id)
	return nil
}
