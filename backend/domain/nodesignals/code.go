package nodesignals

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"heracles/backend/domain/openplc"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// errFile marks a failure to read the file of a node's code, which is the
// node's to fix.
var errFile = errors.New("cannot be read")

// Code holds the files a scenario's nodes declare their signals in, read at one
// moment (ReadCode), so what follows needs neither the files nor their lock.
type Code struct {
	files    map[string]codeFile // by path under src/
	maxBytes int64
	program  func(ctx context.Context, archive []byte) ([]byte, error)
}

// codeFile is one file's content, or why it could not be read.
type codeFile struct {
	data []byte
	err  error
}

// ReadCode reads the file each of nodes declares its signals in from srcDir, a
// scenario's src/ directory, confined to it (os.Root refuses a path or symlink
// that leaves it) and up to maxBytes. A file that cannot be read is reported by
// Of and Resolve on its node. program turns an OpenPLC archive into the program
// the runtime runs (deployment.OpenPLCCompiler.Program); it is called by Of and
// Resolve, not here.
func ReadCode(ctx context.Context, srcDir string, nodes []schema.Node, maxBytes int64, program func(ctx context.Context, archive []byte) ([]byte, error)) (Code, error) {
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return Code{}, fmt.Errorf("open %s: %w", srcDir, err)
	}
	defer func() { _ = root.Close() }()
	code := Code{files: map[string]codeFile{}, maxBytes: maxBytes, program: program}
	for _, n := range nodes {
		rel := codePath(n)
		if _, read := code.files[rel]; read || rel == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return Code{}, err
		}
		logging.Trace(ctx, nil, "read node code", "dir", srcDir, "path", rel)
		data, err := readCapped(root, rel, maxBytes)
		code.files[rel] = codeFile{data: data, err: err}
	}
	return code, nil
}

// codePath returns the src-relative file node declares its signals in, empty
// for a node with none.
func codePath(node schema.Node) string {
	switch {
	case node.Plant != nil:
		return node.Plant.Script + node.Plant.FMU
	case node.Controller != nil:
		return node.Controller.Script
	case node.OpenPLC != nil:
		return node.OpenPLC.Program
	}
	return ""
}

// readCapped returns the file at rel under root, refusing one over maxBytes; every
// error is an errFile.
func readCapped(root *os.Root, rel string, maxBytes int64) ([]byte, error) {
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errFile, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errFile, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: it is larger than %d bytes", errFile, maxBytes)
	}
	return data, nil
}

// openPLCVariables lists the located variables of the program archive at rel,
// compiling an Editor project first.
func (c Code) openPLCVariables(ctx context.Context, rel string) ([]openplc.Variable, error) {
	file := c.files[rel]
	if file.err != nil {
		return nil, file.err
	}
	program, err := c.program(ctx, file.data)
	if err != nil {
		return nil, err
	}
	return openplc.ProgramVariables(program, c.maxBytes)
}
