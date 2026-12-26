package scenario

import (
	"errors"
	"fmt"
	"strings"

	"heracles/backend/schema"
)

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
		build, err := validateImageBuild(ri.Build)
		if err != nil {
			return nil, err
		}
		src.Build = build
	}
	if ri.Packages != nil {
		packages, err := validateImagePackages(ri.Packages)
		if err != nil {
			return nil, err
		}
		src.Packages = packages
	}
	return src, nil
}

// validateImageBuild checks a build source names a Dockerfile.
func validateImageBuild(rb *schema.ImageBuild) (*schema.ImageBuild, error) {
	if rb.Dockerfile == "" {
		return nil, errors.New("build: dockerfile is required")
	}
	out := *rb
	return &out, nil
}

// validateImagePackages checks a packages source lists at least one package and that no
// name or base can inject a Dockerfile line.
func validateImagePackages(rp *schema.ImagePackages) (*schema.ImagePackages, error) {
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
	out := *rp
	return &out, nil
}

// validateImageForRuntime enforces who brings a node's image: an image node its
// own (packages need a base), a plant or a controller at most packages added to
// the framework's, and any other runtime nothing.
func validateImageForRuntime(runtime schema.Runtime, src *schema.ImageSource) error {
	switch {
	case runtime == schema.RuntimeImage && src == nil:
		return fmt.Errorf("runtime %q requires an image", runtime)
	case runtime == schema.RuntimeImage:
		if src.Packages != nil && src.Packages.Base == "" {
			return fmt.Errorf("runtime %q packages need a base image", runtime)
		}
	case src == nil:
	case runtime == schema.RuntimePlant || runtime == schema.RuntimeController:
		if src.Packages == nil || src.Packages.Base != "" {
			return fmt.Errorf("runtime %q takes an image of packages alone: remove its ref, build or base", runtime)
		}
	default:
		return fmt.Errorf("runtime %q takes no image: remove image", runtime)
	}
	return nil
}
