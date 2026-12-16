package deployment

import (
	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// secureCapDrop is dropped from every node; the runtime's and the node's
// own CapAdd grant back on top of it.
var secureCapDrop = []string{"ALL"}

// noNewPrivileges is set on every node unless it sets allow_new_privileges.
const noNewPrivileges = "no-new-privileges:true"

// applySecurity applies node's security posture to spec: every capability
// dropped, no-new-privileges unless allowed, the authored options and
// capabilities on top, and the process limit (DefaultPidsLimit when unset, 0
// for none). User, read-only root and user namespace apply as authored.
func applySecurity(spec *docker.ContainerSpec, sec *schema.ContainerSecurity, defaultPidsLimit int64) {
	spec.CapDrop = append([]string(nil), secureCapDrop...)
	spec.PidsLimit = defaultPidsLimit
	if sec == nil {
		spec.SecurityOpt = []string{noNewPrivileges}
		return
	}
	spec.SecurityOpt = nil
	if sec.AllowNewPrivileges == nil || !*sec.AllowNewPrivileges {
		spec.SecurityOpt = []string{noNewPrivileges}
	}
	spec.SecurityOpt = append(spec.SecurityOpt, sec.SecurityOpt...)
	spec.CapAdd = append(spec.CapAdd, toDockerCaps(sec.CapAdd)...)
	if sec.PidsLimit != nil {
		spec.PidsLimit = *sec.PidsLimit
	}
	spec.User = sec.User
	spec.ReadonlyRootfs = sec.ReadonlyRootfs
	spec.UsernsMode = sec.UsernsMode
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
