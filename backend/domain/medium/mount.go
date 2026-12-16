package medium

import (
	"heracles/backend/schema"
)

// Mount is one bind mount a Manager declares into a node's container:
// HostPath is the Manager's own socket or directory, ContainerPath the fixed
// path the guest-side runner expects.
type Mount struct {
	HostPath      string
	ContainerPath string
}

// GuestMounter is a Manager that mounts its guest-side surface into some node
// containers. GuestMounts is called once per node, before its container is
// built, and returns nil for a node the Manager does not serve.
type GuestMounter interface {
	GuestMounts(node schema.Node) []Mount
}
