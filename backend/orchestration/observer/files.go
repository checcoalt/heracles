package observer

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"heracles/backend/logging"
)

// filesDir holds what was copied out of the containers:
// files/<node>/<the path inside the container>.
const filesDir = "files"

// seedsDir holds the files copied into each container before it started:
// seeds/<node>/<the path inside the container>.
const seedsDir = "seeds"

// specsDir holds what the deploy compiled for the nodes under var/specs/:
// specs/<file>.
const specsDir = "specs"

// RecordSeed records content, the exact bytes copied into node's container at
// containerPath, under seeds/<node>/ at the same path. The first copy to a
// path wins; a later one of different bytes is noted in run.json. ctx carries the
// logger.
func (r *Run) RecordSeed(ctx context.Context, node, containerPath string, content []byte) error {
	target, ok := entryTarget(filepath.Join(r.Dir, seedsDir, node), containerPath)
	if !ok {
		return fmt.Errorf("observer: copied path %q of %s names no file", containerPath, node)
	}
	return r.recordFirst(ctx, target, content, fmt.Sprintf("copied file %s:%s changed when the node was recreated; seeds/ keeps the first", node, containerPath))
}

// RecordSpec records content, a file the deploy compiled for a node, under
// specs/ with the name it has in var/specs/. As for seeds, the first version
// wins and a different later one is noted in run.json. ctx carries the logger.
func (r *Run) RecordSpec(ctx context.Context, name string, content []byte) error {
	target, ok := entryTarget(filepath.Join(r.Dir, specsDir), name)
	if !ok {
		return fmt.Errorf("observer: spec name %q names no file", name)
	}
	return r.recordFirst(ctx, target, content, fmt.Sprintf("spec %s changed when its node was rewritten; specs/ keeps the first", name))
}

// recordFirst writes content to target unless a file is already there: the
// same bytes change nothing, different ones add changed to run.json's notes.
func (r *Run) recordFirst(ctx context.Context, target string, content []byte, changed string) error {
	// #nosec G304 -- every caller confined target to its run directory.
	if prev, err := os.ReadFile(target); err == nil {
		if bytes.Equal(prev, content) {
			logging.Trace(ctx, nil, "observer record unchanged", "path", target)
			return nil
		}
		return r.Note(ctx, changed)
	}
	if err := writeEntry(target, bytes.NewReader(content)); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "observer record written", "path", target, "bytes", len(content))
	return nil
}

// CollectFiles extracts archive, a container's tar copy of containerPath
// (entries named under the path's base name, as Docker's archive API makes
// them), into files/<node>/ at the same path. Only regular files and
// directories are written, links and devices are skipped, and every entry
// name is confined under the copied path's parent. A name that is not UTF-8, which
// the API cannot carry, is escaped and noted in run.json; one taken already is not
// written. An entry that cannot be
// written does not keep the others out: the error counts them and gives the first
// one's. ctx carries the logger.
func (r *Run) CollectFiles(ctx context.Context, node, containerPath string, archive io.Reader) error {
	// Entries are relative to the copied path's parent directory
	parent := path.Dir(path.Clean("/" + containerPath))
	base := filepath.Join(r.Dir, filesDir, node, filepath.FromSlash(parent))
	tr := tar.NewReader(archive)
	entries, escaped, failed := 0, 0, 0
	// The files written, by name: one that is escaped may take another's
	written := map[string]bool{}
	var firstErr error
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			firstErr = errors.Join(firstErr, fmt.Errorf("observer: read copy of %s:%s: %w", node, containerPath, err))
			break
		}
		name := escapeName(hdr.Name)
		target, ok := entryTarget(base, name)
		if !ok {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(target, dirPerm)
		case tar.TypeReg:
			if written[name] {
				err = fmt.Errorf("observer: the name %q is taken by another file, once escaped", name)
				break
			}
			written[name] = true
			err = writeEntry(target, tr)
		default:
			continue
		}
		entries++
		if name != hdr.Name {
			escaped++
		}
		if err != nil {
			failed++
			firstErr = cmp.Or(firstErr, err)
		}
	}
	if escaped > 0 {
		firstErr = errors.Join(firstErr, r.Note(ctx, fmt.Sprintf("%d names under %s:%s are not UTF-8: each byte that is not is written as %%XX", escaped, node, containerPath)))
	}
	logging.Trace(ctx, nil, "observer files collected", "node", node, "path", containerPath, "entries", entries, "failed", failed)
	if failed > 0 {
		return fmt.Errorf("observer: %d of %d entries not written: %w", failed, entries, firstErr)
	}
	return firstErr
}

// escapeName returns name with every byte that is not part of a UTF-8 character
// written as %XX.
func escapeName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	var b strings.Builder
	for i, c := range name {
		if _, size := utf8.DecodeRuneInString(name[i:]); c == utf8.RuneError && size == 1 {
			fmt.Fprintf(&b, "%%%02X", name[i])
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// entryTarget resolves an entry name under base. The name is cleaned as a
// rooted path, so ".." cannot leave base; a name that cleans to base itself
// names no file and is refused.
func entryTarget(base, name string) (string, bool) {
	clean := path.Clean("/" + name)
	if clean == "/" {
		return "", false
	}
	return filepath.Join(base, filepath.FromSlash(clean)), true
}

// writeEntry writes content to the regular file target, creating its parents
// and replacing a file already there. A file it cannot write whole is removed.
func writeEntry(target string, content io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
		return fmt.Errorf("observer: create %s: %w", filepath.Dir(target), err)
	}
	// #nosec G304 -- every caller confined target to its run directory.
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("observer: create %s: %w", target, err)
	}
	_, err = io.Copy(f, content)
	if err := errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(target)
		return fmt.Errorf("observer: write %s: %w", target, err)
	}
	return nil
}
