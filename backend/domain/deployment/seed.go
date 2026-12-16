package deployment

import (
	"context"
	"fmt"
	"os"
	"path"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// Recorder receives, for the experiment observer, what the deploy put into
// the nodes: the exact bytes of each seed file once its container is
// created, and each file it compiles under the spec directory once written.
// Both happen at deploy and again when a node is recreated in place. It must
// not fail the deploy: recording problems are the recorder's to report. ctx
// is the deploy's, and carries its logger.
type Recorder interface {
	// SeedFile receives one file seeded into node's container at
	// containerPath.
	SeedFile(ctx context.Context, node, containerPath string, content []byte)
	// SpecFile receives one file written under the spec directory, by its
	// name there.
	SpecFile(ctx context.Context, name string, content []byte)
}

// recordSeeds hands every file seeded into node's new container to the
// recorder, if there is one.
func (m *Manager) recordSeeds(ctx context.Context, node string, files []docker.ContainerFile) {
	if m.cfg.Recorder == nil {
		return
	}
	for _, f := range files {
		m.cfg.Recorder.SeedFile(ctx, node, f.Path, f.Content)
	}
}

// seedFiles reads node's seed files from srcDir, the scenario's source
// directory, into the files the container gets before it starts. Each is
// read afresh on every deploy and redeploy, so a node always starts from
// the author's version; its mode is the source file's permission bits.
func seedFiles(srcDir string, node schema.Node) ([]docker.ContainerFile, error) {
	var files []docker.ContainerFile
	for _, seed := range node.SeedFiles {
		src, container := seed.Src, seed.Dst
		// The same containment check as a relative bind: no walking out of src/
		hostPath, err := resolveSrcPath(srcDir, src, "seed file")
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(hostPath)
		if err != nil {
			return nil, fmt.Errorf("seed file %q: %w", src, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("seed file %q is not a regular file", src)
		}
		// #nosec G304 -- hostPath was confined to the scenario's src/ above.
		content, err := os.ReadFile(hostPath)
		if err != nil {
			return nil, fmt.Errorf("read seed file %q: %w", src, err)
		}
		files = append(files, docker.ContainerFile{Path: path.Clean(container), Content: content, Mode: info.Mode().Perm()})
	}
	return files, nil
}
