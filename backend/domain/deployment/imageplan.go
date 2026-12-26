package deployment

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// builtRepository is the repository of every image built from a node's source,
// tagged by its Dockerfile's hash, so nodes with the same source share it.
const builtRepository = "heracles/node"

// runnerUser is the unprivileged user of the runner image.
const runnerUser = "runner"

// imagePlan resolves node to the reference it runs and, when that is built from
// the node's own source, the build spec. A runtime with a framework image runs
// it, or the node's packages on top of it; an image node runs a ref, which is
// pulled, a build, or packages on a base of its own. What is built is tagged by
// its content.
func (m *Manager) imagePlan(node schema.Node) (string, *docker.BuildSpec, error) {
	framework := runtimeProfiles[node.Runtime].framework
	base := m.cfg.Framework[framework].Ref
	src := node.Image
	if src == nil && base != "" {
		return base, nil, nil
	}
	var dockerfile string
	switch {
	case src == nil:
		return "", nil, fmt.Errorf("node %q: no image for runtime %q", node.Name, node.Runtime)
	case src.Ref != "":
		return src.Ref, nil, nil
	case src.Build != nil:
		dockerfile = src.Build.Dockerfile
	case src.Packages != nil:
		if framework == "" {
			base = src.Packages.Base
		}
		dockerfile = packagesDockerfile(base, src.Packages, framework == FrameworkRunner)
	default:
		return "", nil, fmt.Errorf("node %q has no image source", node.Name)
	}
	tag := builtTag(dockerfile)
	return tag, &docker.BuildSpec{Tag: tag, Dockerfile: dockerfile}, nil
}

// packagesDockerfile is the Dockerfile of a packages layer on base: apt
// packages, then pip packages, which a distribution's Python refuses (PEP 668)
// without --break-system-packages. On the runner it installs as root and
// returns to the runner user.
func packagesDockerfile(base string, p *schema.ImagePackages, onRunner bool) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "FROM %s\n", base)
	if onRunner {
		sb.WriteString("USER root\n")
	}
	if len(p.Apt) > 0 {
		fmt.Fprintf(&sb, "RUN apt-get update && apt-get install -y --no-install-recommends %s && rm -rf /var/lib/apt/lists/*\n",
			strings.Join(p.Apt, " "))
	}
	if len(p.Pip) > 0 {
		fmt.Fprintf(&sb, "RUN pip install --no-cache-dir --break-system-packages %s\n", strings.Join(p.Pip, " "))
	}
	if onRunner {
		fmt.Fprintf(&sb, "USER %s\n", runnerUser)
	}
	return sb.String()
}

// builtTag is the image a node's dockerfile builds.
func builtTag(dockerfile string) string {
	sum := sha256.Sum256([]byte(dockerfile))
	return builtRepository + ":" + hex.EncodeToString(sum[:])[:12]
}
