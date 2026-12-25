package orchestration

import (
	"context"
	"errors"
	"math"

	"heracles/backend/domain/deployment"
	"heracles/backend/orchestration/session"
)

// The host's Docker resources, as the api layer names them.
type (
	// DockerInventory is deployment.HostInventory.
	DockerInventory = deployment.HostInventory
	// PruneResult is deployment.PruneResult.
	PruneResult = deployment.PruneResult
	// DockerResourceKind is deployment.ResourceKind.
	DockerResourceKind = deployment.ResourceKind
)

// The kinds of host Docker resource, as deployment names them.
const (
	DockerContainers = deployment.KindContainers
	DockerImages     = deployment.KindImages
	DockerBuildCache = deployment.KindBuildCache
	DockerVolumes    = deployment.KindVolumes
	DockerNetworks   = deployment.KindNetworks
)

// ListDockerResources lists every container, image, volume and network on
// the host's Docker daemon, with their sizes. Only a resource of this home
// names its scenario and node: ids are unique within a home, so another
// instance's would read as this one's.
func (o *Orchestrator) ListDockerResources(ctx context.Context) (DockerInventory, error) {
	inv, err := o.deployer.HostInventory(ctx)
	if err != nil {
		return DockerInventory{}, session.DockerError(err)
	}
	for i := range inv.Containers {
		if c := &inv.Containers[i]; c.Home != o.home {
			c.Scenario, c.Node = "", ""
		}
	}
	for i := range inv.Networks {
		if n := &inv.Networks[i]; n.Home != o.home {
			n.Scenario = ""
		}
	}
	return inv, nil
}

// allImages is the whole of Orchestrator.images: more than the builds and startups
// that can hold it together.
const allImages = math.MaxInt64

// ErrDeployInProgress refuses an image prune while a scenario is being built or
// deployed: an image it has just built or pulled has no container yet.
var ErrDeployInProgress = errors.New("a scenario is being deployed; prune the images when it has started")

// PruneDocker removes the host's unused resources of kind, whoever made them,
// but no scenario's container or network (docker.Client.Prune). Images are
// refused with ErrDeployInProgress while this instance builds or deploys; a
// deploy that begins during their prune waits for its end.
func (o *Orchestrator) PruneDocker(ctx context.Context, kind DockerResourceKind) (PruneResult, error) {
	if kind == DockerImages {
		if !o.images.TryAcquire(allImages) {
			return PruneResult{}, ErrDeployInProgress
		}
		defer o.images.Release(allImages)
	}
	res, err := o.deployer.Prune(ctx, kind)
	return res, session.DockerError(err)
}

// RemoveDockerResource removes one host resource by id, whoever made it; one
// the daemon refuses, such as an image in use, is session.ErrDockerRefused.
func (o *Orchestrator) RemoveDockerResource(ctx context.Context, kind DockerResourceKind, id string) error {
	return session.DockerError(o.deployer.RemoveResource(ctx, kind, id))
}
