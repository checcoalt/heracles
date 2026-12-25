package deployment

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// BuildImages makes every image nodes need available before any node starts,
// reporting each step, and each line of build output, to report: the
// framework images first, then each distinct image derived from them once,
// then every registry image this host lacks, or every one when PullAlways is
// set, is pulled, so no download stalls a deploy halfway. Each of the three
// groups runs imagesAtOnce together, reporting from several goroutines at once.
func (m *Manager) BuildImages(ctx context.Context, nodes []schema.Node, report func(string)) error {
	derived, pulls, framework, err := m.imageNeeds(nodes)
	if err != nil {
		return err
	}
	bases := make(map[string]docker.BuildSpec)
	for key := range framework {
		img := m.cfg.Framework[key]
		if img.ContextDir == "" {
			pulls[img.Ref] = true
			continue
		}
		spec, err := img.buildSpec()
		if err != nil {
			return err
		}
		bases[spec.Tag] = spec
	}
	for _, builds := range []map[string]docker.BuildSpec{bases, derived} {
		tags := slices.Sorted(maps.Keys(builds))
		if err := atOnce(ctx, imagesAtOnce, len(tags), func(ctx context.Context, i int) error { return m.build(ctx, builds[tags[i]], report) }); err != nil {
			return err
		}
	}
	refs := slices.Sorted(maps.Keys(pulls))
	return atOnce(ctx, imagesAtOnce, len(refs), func(ctx context.Context, i int) error {
		if !m.cfg.PullAlways {
			if id, err := m.dep.ImageID(ctx, refs[i]); err != nil || id != "" {
				return err
			}
		}
		report("pulling " + refs[i])
		return m.dep.EnsureImage(ctx, refs[i], m.cfg.PullAlways)
	})
}

// build builds spec, reporting its start, each output line under its tag,
// since two builds may run together, and its end.
func (m *Manager) build(ctx context.Context, spec docker.BuildSpec, report func(string)) error {
	report("building " + spec.Tag)
	spec.Output = func(line string) { report(spec.Tag + ": " + line) }
	if err := m.dep.Build(ctx, spec); err != nil {
		return err
	}
	report("built " + spec.Tag)
	return nil
}

// imageNeeds sorts what nodes run into the derived images to build, by tag,
// the registry images to pull, and the framework images they need.
func (m *Manager) imageNeeds(nodes []schema.Node) (map[string]docker.BuildSpec, map[string]bool, map[FrameworkImageKey]bool, error) {
	builds := make(map[string]docker.BuildSpec)
	pulls := make(map[string]bool)
	framework := make(map[FrameworkImageKey]bool)
	for _, node := range nodes {
		p, ok := runtimeProfiles[node.Runtime]
		if !ok {
			return nil, nil, nil, fmt.Errorf("node %q: unknown runtime %q", node.Name, node.Runtime)
		}
		if key := nodeFramework(node, p); key != "" {
			framework[key] = true
		}
		// Both run a framework image as it is
		if p.framework != "" || node.Image == nil {
			continue
		}
		ref, build, err := m.imagePlan(node)
		if err != nil {
			return nil, nil, nil, err
		}
		if build != nil {
			builds[build.Tag] = *build
		} else {
			pulls[ref] = true
		}
	}
	return builds, pulls, framework, nil
}

// nodeFramework names the framework image node needs, or "": its runtime's
// own image (profile p), else the one its image derives from.
func nodeFramework(node schema.Node, p runtimeProfile) FrameworkImageKey {
	if p.framework != "" {
		return p.framework
	}
	return frameworkBase(node)
}
