package deployment

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// builtNamespace prefixes the repository of an image built from a node's
// source: "heracles/<node>", tagged by a hash of its Dockerfile.
const builtNamespace = "heracles"

// runnerUser is the unprivileged user of the runner image.
const runnerUser = "runner"

// nodeImageRepository returns "heracles/<node>" for a built image of node,
// lowercased, with every character Docker refuses in a repository replaced
// by "-".
func nodeImageRepository(nodeName string) string {
	name := strings.ToLower(strings.TrimSpace(nodeName))
	var sb strings.Builder
	sb.WriteString(builtNamespace)
	sb.WriteByte('/')
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('-')
		}
	}
	res := strings.Trim(sb.String(), "-._")
	if res == builtNamespace+"/" {
		return builtNamespace + "/custom"
	}
	return res
}

// imagePlan resolves node's image source to the reference it runs and, when
// it must be built, the build spec. A ref is pulled; no source runs the
// runner; a build or packages source is built and tagged by its content, a
// packages layer with no base building on frameworkBase's image.
func (m *Manager) imagePlan(node schema.Node) (string, *docker.BuildSpec, error) {
	src := node.Image
	repo := nodeImageRepository(node.Name)
	switch {
	case src == nil:
		runner := m.cfg.Framework[FrameworkRunner]
		spec, err := runner.buildSpec()
		if err != nil {
			return "", nil, err
		}
		return runner.Ref, &spec, nil
	case src.Ref != "":
		return src.Ref, nil, nil
	case src.Build != nil:
		tag := hashedTag(repo, src.Build.Dockerfile)
		return tag, &docker.BuildSpec{Tag: tag, Dockerfile: src.Build.Dockerfile}, nil
	case src.Packages != nil:
		base := src.Packages.Base
		key := frameworkBase(node)
		if key != "" {
			base = m.cfg.Framework[key].Ref
		}
		dockerfile := packagesDockerfile(base, src.Packages, key == FrameworkRunner)
		tag := hashedTag(repo, dockerfile)
		return tag, &docker.BuildSpec{Tag: tag, Dockerfile: dockerfile}, nil
	default:
		return "", nil, fmt.Errorf("node %q has no image source", node.Name)
	}
}

// frameworkBase names the framework image node's own image derives from, or
// "": FRR for a network node's packages layer with no base, the runner for
// any other such layer or for a node with no image source.
func frameworkBase(node schema.Node) FrameworkImageKey {
	src := node.Image
	packagesOnly := src != nil && src.Packages != nil && src.Packages.Base == ""
	switch {
	case node.Runtime == schema.RuntimeNetwork && packagesOnly:
		return FrameworkFRR
	case src == nil || packagesOnly:
		return FrameworkRunner
	default:
		return ""
	}
}

// packagesDockerfile is the Dockerfile of a packages layer on base: apt
// packages, then pip packages. On the runner it installs as root and returns
// to the runner user; on any other base pip passes --break-system-packages,
// since a system Python refuses plain installs (PEP 668).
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
		pipFlags := "--no-cache-dir"
		if !onRunner {
			pipFlags += " --break-system-packages"
		}
		fmt.Fprintf(&sb, "RUN pip install %s %s\n", pipFlags, strings.Join(p.Pip, " "))
	}
	if onRunner {
		fmt.Fprintf(&sb, "USER %s\n", runnerUser)
	}
	return sb.String()
}

// hashedTag tags repo with a short hash of dockerfile, so identical inputs
// share one image.
func hashedTag(repo, dockerfile string) string {
	sum := sha256.Sum256([]byte(dockerfile))
	return repo + ":" + hex.EncodeToString(sum[:])[:12]
}
