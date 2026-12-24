package orchestration

import (
	"context"
	"fmt"

	"heracles/backend/domain/deployment"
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
// Each container, volume and network names the home that owns it.
func (o *Orchestrator) ListDockerResources(ctx context.Context) (DockerInventory, error) {
	inv, err := o.deployer.HostInventory(ctx)
	return inv, session.DockerError(err)
}

// PruneDocker removes the host's unused resources of kind, whoever made them:
// another instance's too, but never a running container nor a network or
// volume a container uses.
func (o *Orchestrator) PruneDocker(ctx context.Context, kind DockerResourceKind) (PruneResult, error) {
	res, err := o.deployer.Prune(ctx, string(kind))
	return res, session.DockerError(err)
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

// The host's Docker resources and what a prune reclaimed, named through this
// package.
type (
	// DockerInventory is deployment.HostInventory.
	DockerInventory = deployment.HostInventory
	// HostContainer is deployment.HostContainer.
	HostContainer = deployment.HostContainer
	// HostImage is deployment.HostImage.
	HostImage = deployment.HostImage
	// HostVolume is deployment.HostVolume.
	HostVolume = deployment.HostVolume
	// HostNetwork is deployment.HostNetwork.
	HostNetwork = deployment.HostNetwork
	// BuildCache is deployment.BuildCache.
	BuildCache = deployment.BuildCache
	// PruneResult is deployment.PruneResult.
	PruneResult = deployment.PruneResult
)

// Check is one named readiness probe in a Health report.
type Check struct {
	ID     string
	OK     bool
	Detail string
}
