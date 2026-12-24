package medium

// Mount is one bind mount a medium declares into a node's container:
// HostPath is the Manager's own socket or directory, ContainerPath the fixed
// path the guest-side runner expects.
type Mount struct {
	HostPath      string
	ContainerPath string
}
