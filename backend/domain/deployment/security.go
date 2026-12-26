package deployment

import (
	"slices"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// secureCapDrop is dropped from every node; the runtime's capabilities and
// grantedCaps come back on top of it.
var secureCapDrop = []string{"ALL"}

// noNewPrivileges is set on every node unless it sets allow_new_privileges.
const noNewPrivileges = "no-new-privileges:true"

// applySecurity applies node's security posture to spec: every capability
// dropped, no-new-privileges unless allowed, the authored options and
// grantedCaps on top, and the process limit (DefaultPidsLimit when unset, 0
// for none). User, read-only root and user namespace apply as authored.
func applySecurity(spec *docker.ContainerSpec, node schema.Node, defaultPidsLimit int64) {
	spec.CapDrop = append([]string(nil), secureCapDrop...)
	spec.CapAdd = append(spec.CapAdd, toDockerCaps(grantedCaps(node))...)
	spec.PidsLimit = defaultPidsLimit
	sec := node.Security
	if sec == nil {
		spec.SecurityOpt = []string{noNewPrivileges}
		return
	}
	spec.SecurityOpt = nil
	if sec.AllowNewPrivileges == nil || !*sec.AllowNewPrivileges {
		spec.SecurityOpt = []string{noNewPrivileges}
	}
	spec.SecurityOpt = append(spec.SecurityOpt, sec.SecurityOpt...)
	if sec.PidsLimit != nil {
		spec.PidsLimit = *sec.PidsLimit
	}
	spec.User = sec.User
	spec.ReadonlyRootfs = sec.ReadonlyRootfs
	spec.UsernsMode = sec.UsernsMode
}

// grantedCaps returns the capabilities node gets on top of its runtime's: those
// it authors, and NET_RAW when a binding speaks GOOSE, whose frames, published
// or received, go through a raw socket.
func grantedCaps(node schema.Node) []schema.Capability {
	var caps []schema.Capability
	if node.Security != nil {
		caps = node.Security.CapAdd
	}
	speaksGoose := slices.ContainsFunc(node.Protocols, func(b schema.ProtocolBinding) bool {
		return b.Protocol == scenario.GooseProtocol || b.Protocol == scenario.GooseIcdProtocol
	})
	if speaksGoose && !slices.Contains(caps, schema.CapabilityNetRaw) {
		return append(slices.Clone(caps), schema.CapabilityNetRaw)
	}
	return caps
}

// toDockerCaps renders capabilities as the names Docker expects.
func toDockerCaps(caps []schema.Capability) []string {
	if caps == nil {
		return nil
	}
	out := make([]string, len(caps))
	for i, c := range caps {
		out[i] = string(c)
	}
	return out
}
