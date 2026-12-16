package scenario

import (
	"errors"
	"fmt"
	"strings"

	"heracles/backend/schema"
)

// toCatalog validates a raw catalog (unique non-empty ids and labels, at
// least one package per category) and flattens it into PackageCatalog.Entries
// tagged by category and ecosystem; a nil receiver maps to nil.
func (rc *rawPackageCatalog) toCatalog() (*schema.PackageCatalog, error) {
	if rc == nil {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(rc.Categories))
	cats := make([]schema.PackageCategory, len(rc.Categories))
	var entries []schema.PackageEntry
	for i, c := range rc.Categories {
		if c.ID == "" {
			return nil, fmt.Errorf("package_catalog category %d: id is required", i)
		}
		if _, dup := seen[c.ID]; dup {
			return nil, fmt.Errorf("package_catalog: duplicate category id %q", c.ID)
		}
		seen[c.ID] = struct{}{}
		if c.Label == "" {
			return nil, fmt.Errorf("package_catalog category %q: label is required", c.ID)
		}
		if len(c.Apt) == 0 && len(c.Pip) == 0 {
			return nil, fmt.Errorf("package_catalog category %q: at least one apt or pip package is required", c.ID)
		}
		cats[i] = schema.PackageCategory{ID: c.ID, Label: c.Label}
		added, err := toPackageEntries(c.ID, schema.PackageEcosystemApt, c.Apt)
		if err != nil {
			return nil, err
		}
		entries = append(entries, added...)
		added, err = toPackageEntries(c.ID, schema.PackageEcosystemPip, c.Pip)
		if err != nil {
			return nil, err
		}
		entries = append(entries, added...)
	}
	return &schema.PackageCatalog{Version: rc.Version, Categories: cats, Entries: entries}, nil
}

// toPackageEntries validates and maps one category's raw apt or pip list
// (ecosystem picks which) into domain entries tagged by categoryID/ecosystem.
func toPackageEntries(categoryID string, ecosystem schema.PackageEcosystem, raw []rawPackageEntry) ([]schema.PackageEntry, error) {
	entries := make([]schema.PackageEntry, len(raw))
	for i, e := range raw {
		if e.Name == "" {
			return nil, fmt.Errorf("package_catalog category %q: %s entry %d: name is required", categoryID, ecosystem, i)
		}
		for _, c := range e.RequiresCap {
			if !c.Valid() {
				return nil, fmt.Errorf("package_catalog category %q: %s entry %q: requires_cap: %q is not a known Linux capability", categoryID, ecosystem, e.Name, c)
			}
		}
		entries[i] = schema.PackageEntry{
			Name:        e.Name,
			Category:    categoryID,
			Ecosystem:   ecosystem,
			Default:     e.Default,
			RequiresCap: e.RequiresCap,
		}
	}
	return entries, nil
}

// validate checks that exactly one image source is set and validates it; a
// nil receiver (no image) yields nil.
func (ri *rawImage) validate() (*schema.ImageSource, error) {
	if ri == nil {
		return nil, nil
	}
	if countSet(ri.Ref != "", ri.Build != nil, ri.Packages != nil) != 1 {
		return nil, errors.New("set exactly one source: ref, build, or packages")
	}
	src := &schema.ImageSource{Ref: ri.Ref}
	if ri.Build != nil {
		build, err := ri.Build.validate()
		if err != nil {
			return nil, err
		}
		src.Build = build
	}
	if ri.Packages != nil {
		packages, err := ri.Packages.validate()
		if err != nil {
			return nil, err
		}
		src.Packages = packages
	}
	return src, nil
}

// validate checks a build source names a Dockerfile.
func (rb *rawImageBuild) validate() (*schema.ImageBuild, error) {
	if rb.Dockerfile == "" {
		return nil, errors.New("build: dockerfile is required")
	}
	return &schema.ImageBuild{Dockerfile: rb.Dockerfile}, nil
}

// validate checks a packages source lists at least one package and that no
// name or base can inject a Dockerfile line.
func (rp *rawImagePackages) validate() (*schema.ImagePackages, error) {
	if len(rp.Apt) == 0 && len(rp.Pip) == 0 {
		return nil, errors.New("packages: set at least one apt or pip package")
	}
	if strings.ContainsAny(rp.Base, "\n\r\x00") {
		return nil, errors.New("packages: base must not contain a newline or null byte")
	}
	for _, set := range [][]string{rp.Apt, rp.Pip} {
		for _, pkg := range set {
			if pkg == "" {
				return nil, errors.New("packages: a package name must not be empty")
			}
			// A newline would inject extra Dockerfile instructions.
			if strings.ContainsAny(pkg, "\n\r\x00") {
				return nil, fmt.Errorf("packages: package name %q must not contain a newline or null byte", pkg)
			}
		}
	}
	return &schema.ImagePackages{Base: rp.Base, Apt: rp.Apt, Pip: rp.Pip}, nil
}

// validateImageForRuntime enforces which image sources each runtime allows:
// opaque runtimes bring a ref or build (packages need a base), a network node
// may also build on the FRR image, and a framework runtime only layers packages
// on the runner image.
func validateImageForRuntime(runtime schema.Runtime, src *schema.ImageSource) error {
	switch runtime {
	case schema.RuntimeNetwork:
		if src == nil {
			return fmt.Errorf("runtime %q requires an image", runtime)
		}
	case schema.RuntimeImage, schema.RuntimeProxy, schema.RuntimeDNS:
		if src == nil {
			return fmt.Errorf("runtime %q requires an image", runtime)
		}
		if src.Packages != nil && src.Packages.Base == "" {
			return fmt.Errorf("runtime %q packages need a base image", runtime)
		}
	case schema.RuntimeVM:
		if src != nil {
			return fmt.Errorf("runtime %q must not set an image; the framework supplies the qemu-runner", runtime)
		}
	case schema.RuntimeOpenPLC:
		if src != nil {
			return fmt.Errorf("runtime %q must not set an image; the framework supplies the pinned OpenPLC image", runtime)
		}
	case schema.RuntimeHardware:
		if src != nil {
			return fmt.Errorf("runtime %q must not set an image; the framework supplies the envelope image", runtime)
		}
	case schema.RuntimeBus:
		if src != nil {
			return fmt.Errorf("runtime %q must not set an image; it is a shared medium, not a container", runtime)
		}
	default:
		if src == nil {
			return nil
		}
		if src.Ref != "" || src.Build != nil {
			return fmt.Errorf("runtime %q must not set a ref or build image; it runs the framework runner (use packages to add to it)", runtime)
		}
		if src.Packages != nil && src.Packages.Base != "" {
			return fmt.Errorf("runtime %q packages must not set a base; they layer on the runner image", runtime)
		}
	}
	return nil
}

// validateFRRImage requires a network node that runs FRR to build on the
// framework FRR image, the only one whose FRR runs with its capabilities.
func validateFRRImage(src *schema.ImageSource, nd *schema.NetworkDeviceConfig) error {
	if nd == nil || !nd.RunsFRR() {
		return nil
	}
	if src == nil || src.Packages == nil || src.Packages.Base != "" {
		return errors.New("network_device routes and routing run on FRR: set image.packages without a base, so the node builds on the framework FRR image")
	}
	return nil
}

// validateDockerfileOwnership rejects cmd, env and security.user on a node
// with a build source, whose Dockerfile must carry them; ref and packages
// sources keep them in the descriptor.
func validateDockerfileOwnership(src *schema.ImageSource, cmd, env []string, security *schema.ContainerSecurity) error {
	if src == nil || src.Build == nil {
		return nil
	}
	if len(cmd) > 0 {
		return errors.New("image.build owns the Dockerfile: set the command with CMD there, not cmd here")
	}
	if len(env) > 0 {
		return errors.New("image.build owns the Dockerfile: set variables with ENV there, not env here")
	}
	if security != nil && security.User != "" {
		return errors.New("image.build owns the Dockerfile: set the user with USER there, not security.user here")
	}
	return nil
}
