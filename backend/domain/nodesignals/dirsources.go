package nodesignals

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"heracles/backend/domain/openplc"
	"heracles/backend/logging"
)

// DirSources reads a node's code under a scenario's src/ directory Dir,
// confined to it (os.Root refuses a path or symlink that leaves it), each
// file up to MaxBytes. Compile turns an OpenPLC Editor project into the
// program archive the runtime runs.
type DirSources struct {
	Dir      string
	MaxBytes int64
	Compile  func(ctx context.Context, project []byte) ([]byte, error)
}

// ReadFile returns the file at rel under Dir, refusing one over MaxBytes.
func (d DirSources) ReadFile(ctx context.Context, rel string) ([]byte, error) {
	logging.Trace(ctx, nil, "read node code", "dir", d.Dir, "path", rel)
	root, err := os.OpenRoot(d.Dir)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", d.Dir, err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, d.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}
	if int64(len(data)) > d.MaxBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", rel, d.MaxBytes)
	}
	return data, nil
}

// OpenPLCVariables lists the located variables of the program archive at
// rel, compiling an Editor project first.
func (d DirSources) OpenPLCVariables(ctx context.Context, rel string) ([]openplc.Variable, error) {
	data, err := d.ReadFile(ctx, rel)
	if err != nil {
		return nil, err
	}
	kind, err := openplc.ClassifyArchive(data)
	if err != nil {
		return nil, err
	}
	if kind == openplc.Project {
		if data, err = d.Compile(ctx, data); err != nil {
			return nil, err
		}
	}
	return openplc.ProgramVariables(data, d.MaxBytes)
}
