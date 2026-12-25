package deployment

import (
	"context"

	"heracles/backend/adapters/docker"
)

// Recorder receives, for the experiment observer, what the deploy put into
// the nodes: the exact bytes of each file copied into a container once it is
// created, and each file it compiles under the spec directory once written.
// Both happen at deploy and again when a node is recreated in place. It must
// not fail the deploy: recording problems are the recorder's to report. ctx
// is the deploy's, and carries its logger.
type Recorder interface {
	// CopiedFile receives one file copied into node's container at
	// containerPath.
	CopiedFile(ctx context.Context, node, containerPath string, content []byte)
	// SpecFile receives one file written under the spec directory, by its
	// name there.
	SpecFile(ctx context.Context, name string, content []byte)
}

// recordCopies hands every file copied into node's new container to the
// recorder, if there is one.
func (m *Manager) recordCopies(ctx context.Context, node string, files []docker.ContainerFile) {
	if m.cfg.Recorder == nil {
		return
	}
	for _, f := range files {
		m.cfg.Recorder.CopiedFile(ctx, node, f.Path, f.Content)
	}
}
