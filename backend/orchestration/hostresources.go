package orchestration

import (
	"context"
	"fmt"

	"heracles/backend/orchestration/session"
)

// Health reports the backend's readiness.
func (o *Orchestrator) Health(ctx context.Context) ([]Check, error) {
	return []Check{o.dockerCheck(ctx), o.scenariosCheck(ctx)}, nil
}

// dockerCheck reports whether the Docker daemon answers.
func (o *Orchestrator) dockerCheck(ctx context.Context) Check {
	if err := o.deployer.Ping(ctx); err != nil {
		return Check{ID: "docker", OK: false, Detail: err.Error()}
	}
	return Check{ID: "docker", OK: true, Detail: "daemon reachable"}
}

// scenariosCheck reports whether the scenarios root lists.
func (o *Orchestrator) scenariosCheck(ctx context.Context) Check {
	ids, err := o.sources.Repo().IDs(ctx)
	if err != nil {
		return Check{ID: "scenarios", OK: false, Detail: err.Error()}
	}
	return Check{ID: "scenarios", OK: true, Detail: fmt.Sprintf("%d available", len(ids))}
}

// DockerResourceKind names one kind of host Docker resource.
type DockerResourceKind string

const (
	// DockerContainers are containers; a prune removes the stopped ones.
	DockerContainers DockerResourceKind = "containers"
	// DockerImages are images; a prune removes every one no container uses.
	DockerImages DockerResourceKind = "images"
	// DockerBuildCache is the builder's cache; a prune removes what no build uses.
	DockerBuildCache DockerResourceKind = "build_cache"
	// DockerVolumes are volumes; a prune removes every one no container uses.
	DockerVolumes DockerResourceKind = "volumes"
	// DockerNetworks are networks; a prune removes every one no container uses.
	DockerNetworks DockerResourceKind = "networks"
)

// ListDockerResources lists every container, image, volume and network on
// the host's Docker daemon, with their sizes, and sums up its build cache.
// Each container, volume and network names the home that owns it and
// whether that is this instance's, so another instance's resources, and
// the legacy ones of an older binary, can be told apart.
func (o *Orchestrator) ListDockerResources(ctx context.Context) (DockerInventory, error) {
	inv, err := o.deployer.HostInventory(ctx)
	if err != nil {
		return DockerInventory{}, session.DockerError(err)
	}
	out := DockerInventory{
		Containers: make([]HostContainer, len(inv.Containers)),
		Images:     make([]HostImage, len(inv.Images)),
		Volumes:    make([]HostVolume, len(inv.Volumes)),
		Networks:   make([]HostNetwork, len(inv.Networks)),
		BuildCache: BuildCache(inv.BuildCache),
	}
	for i, c := range inv.Containers {
		out.Containers[i] = HostContainer{ID: c.ID, Name: c.Name, Image: c.Image, State: string(c.State), Status: c.Status, CreatedAt: c.CreatedAt, SizeBytes: c.SizeBytes,
			IsHeracles: c.IsHeracles, Home: c.Home, ThisHome: o.ownHome(c.Home), Scenario: c.Scenario, Node: c.Node}
	}
	for i, img := range inv.Images {
		out.Images[i] = HostImage(img)
	}
	for i, v := range inv.Volumes {
		out.Volumes[i] = HostVolume{Name: v.Name, Driver: v.Driver, SizeBytes: v.SizeBytes, InUse: v.InUse, IsHeracles: v.IsHeracles, Home: v.Home, ThisHome: o.ownHome(v.Home), Scenario: v.Scenario}
	}
	for i, n := range inv.Networks {
		out.Networks[i] = HostNetwork{ID: n.ID, Name: n.Name, Driver: n.Driver, Builtin: n.Builtin, IsHeracles: n.IsHeracles, Home: n.Home, ThisHome: o.ownHome(n.Home), Scenario: n.Scenario, InUse: n.InUse}
	}
	return out, nil
}

// ownHome reports whether home, a resource's home label, is this
// instance's; an absent label is no one's.
func (o *Orchestrator) ownHome(home string) bool {
	return home != "" && home == o.home
}

// PruneDocker removes the host's unused resources of kind, whoever made them:
// another instance's too, but never a running container nor a network or
// volume a container uses.
func (o *Orchestrator) PruneDocker(ctx context.Context, kind DockerResourceKind) (PruneResult, error) {
	res, err := o.deployer.Prune(ctx, string(kind))
	return PruneResult(res), session.DockerError(err)
}

// RemoveDockerContainer force-removes one host container by id, regardless of
// whether Heracles owns it or which (if any) scenario it belongs to.
func (o *Orchestrator) RemoveDockerContainer(ctx context.Context, id string) error {
	return session.DockerError(o.deployer.Remove(ctx, id))
}

// RemoveDockerImage force-removes one host image by id, detaching every tag
// still pointing at it, regardless of whether Heracles built it: the Docker
// Manager's explicit removal.
func (o *Orchestrator) RemoveDockerImage(ctx context.Context, id string) error {
	return session.DockerError(o.deployer.RemoveImage(ctx, id, true))
}

// RemoveDockerVolume removes one host volume by name; one in use is refused.
func (o *Orchestrator) RemoveDockerVolume(ctx context.Context, name string) error {
	return session.DockerError(o.deployer.RemoveVolume(ctx, name))
}

// RemoveDockerNetwork removes one host network by id; one in use is refused.
func (o *Orchestrator) RemoveDockerNetwork(ctx context.Context, id string) error {
	return session.DockerError(o.deployer.RemoveNetwork(ctx, id))
}

// DockerInventory is every Docker resource on the host.
type DockerInventory struct {
	Containers []HostContainer
	Images     []HostImage
	Volumes    []HostVolume
	Networks   []HostNetwork
	BuildCache BuildCache
}

// HostContainer is one container observed on the host's Docker daemon.
type HostContainer struct {
	ID        string
	Name      string
	Image     string
	State     string
	Status    string
	CreatedAt int64
	// SizeBytes is what the container wrote over its image.
	SizeBytes  int64
	IsHeracles bool
	// Home is the home id the container's Heracles label carries, empty
	// without it; ThisHome reports whether it is this instance's.
	Home     string
	ThisHome bool
	// Scenario and Node are the scenario id and node name the container's
	// Heracles labels carry, empty without them.
	Scenario string
	Node     string
}

// HostImage is one image present on the host's Docker daemon.
type HostImage struct {
	ID         string
	Repository string
	Tag        string
	SizeBytes  int64
	CreatedAt  int64
	// InUse reports whether a container uses the image.
	InUse      bool
	IsHeracles bool
}

// HostVolume is one volume on the host's Docker daemon.
type HostVolume struct {
	Name   string
	Driver string
	// SizeBytes is -1 when the driver does not report it.
	SizeBytes  int64
	InUse      bool
	IsHeracles bool
	// Home is the home id the volume's Heracles label carries, empty
	// without it; ThisHome reports whether it is this instance's.
	Home     string
	ThisHome bool
	// Scenario is the scenario id the volume's Heracles label carries,
	// empty without it.
	Scenario string
}

// HostNetwork is one network on the host's Docker daemon.
type HostNetwork struct {
	ID     string
	Name   string
	Driver string
	// Builtin marks the daemon's own networks, which no prune removes.
	Builtin    bool
	IsHeracles bool
	// Home is the home id the network's Heracles label carries, empty
	// without it; ThisHome reports whether it is this instance's.
	Home     string
	ThisHome bool
	// Scenario is the scenario id the network's Heracles label carries,
	// empty without it.
	Scenario string
	// InUse reports whether a container is attached to the network.
	InUse bool
}

// BuildCache sums up the host's build cache.
type BuildCache struct {
	Records          int
	SizeBytes        int64
	ReclaimableBytes int64
}

// PruneResult is what a host prune reclaimed.
type PruneResult struct {
	// Deleted is how many resources it removed; the build cache counts none.
	Deleted             int
	SpaceReclaimedBytes uint64
}

// Check is one named readiness probe in a Health report.
type Check struct {
	ID     string
	OK     bool
	Detail string
}
