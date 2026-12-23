package storage

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
)

// srcRel is the exportable scenario subtree; var/ and dist/ are never packaged.
const srcRel = "src"

// ErrExists is returned when the target scenario id already exists.
var ErrExists = errors.New("scenario already exists")

// Import unpacks an exported archive as a new scenario id with a fresh
// instance identity, atomically through a validated staging directory. It
// returns ErrExists when id is taken and refuses archives over maxBytes of
// content or maxEntries entries.
func (r *Repository) Import(ctx context.Context, id string, src io.Reader, maxBytes int64, maxEntries int) error {
	logging.Trace(ctx, nil, "import scenario archive", "scenario_id", id, "max_bytes", maxBytes, "max_entries", maxEntries)
	if err := r.CheckImportTarget(ctx, id); err != nil {
		return err
	}
	st, err := r.newStaging(importStagingPrefix, id)
	if err != nil {
		return fmt.Errorf("prepare import: %w", err)
	}
	defer st.discard()
	tmp := st.path
	// Extract and validate in staging, give it an identity, then publish.
	if err := extractArchive(src, tmp, maxBytes, maxEntries); err != nil {
		return err
	}
	if _, err := r.loadDir(tmp, id); err != nil {
		return fmt.Errorf("imported scenario %q is invalid: %w", id, err)
	}
	if _, err := writeInstance(tmp, false); err != nil {
		return fmt.Errorf("import %q: %w", id, err)
	}
	if err := r.sealDir(ctx, tmp, id); err != nil {
		return fmt.Errorf("import %q: %w", id, err)
	}
	return st.publish(ctx, r, id)
}

// CheckImportTarget returns an error unless id is valid and free
// (ErrExists), so a caller can refuse an import before receiving the archive.
func (r *Repository) CheckImportTarget(ctx context.Context, id string) error {
	logging.Trace(ctx, nil, "check import target", "scenario_id", id)
	if !scenario.ValidID(id) {
		return fmt.Errorf("invalid scenario id %q", id)
	}
	switch _, err := os.Stat(filepath.Join(r.root, id)); {
	case err == nil:
		return fmt.Errorf("scenario %q: %w", id, ErrExists)
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("stat scenario %q: %w", id, err)
	}
	return nil
}

// errArchiveTooLarge reports an archive whose content exceeds its budget.
var errArchiveTooLarge = errors.New("archive too large")

// filePerm is the permission of a source file written by the repository:
// a scenario's source is non-secret and readable by the container tooling.
const filePerm = 0o644

// execPerm is filePerm for an executable source file.
const execPerm = 0o755

// dirPerm is the permission of a directory created while importing: readable by
// the backend's group so the container tooling can reach the source.
const dirPerm = 0o750

// writeArchive streams a gzip'd tar of srcDir into w, entries named from
// "src/", verifying each file and symlink against files and links; a file in
// published is archived with those bytes instead of its own.
func writeArchive(w io.Writer, srcDir string, files map[string]Stamp, links map[string]string, published map[string][]byte) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := tarTree(tw, srcDir, files, links, published); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// tarTree writes every file, directory and symlink under srcDir into tw,
// named relative to srcDir's parent ("src/scenario.yaml"). A regular file
// must keep its fingerprint in files, and a symlink its target in links,
// before and after it is archived (ErrSourceUnstable); a file in published
// is archived with those bytes instead of its own.
func tarTree(tw *tar.Writer, srcDir string, files map[string]Stamp, links map[string]string, published map[string][]byte) error {
	scenarioDir := filepath.Dir(srcDir)
	return filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(scenarioDir, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// Build the header named from the scenario directory.
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		key := strings.TrimPrefix(hdr.Name, srcRel+"/")
		switch {
		case d.IsDir():
			hdr.Name += "/"
			return tw.WriteHeader(hdr)
		case info.Mode()&fs.ModeSymlink != 0:
			// Archive a symlink only with the target the snapshot recorded.
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if want, ok := links[key]; !ok || target != want {
				return fmt.Errorf("export: %q: %w", hdr.Name, ErrSourceUnstable)
			}
			if err := symlinkInsideSrc(hdr.Name, target); err != nil {
				return fmt.Errorf("export: %w", err)
			}
			hdr.Linkname = target
			return tw.WriteHeader(hdr)
		case !info.Mode().IsRegular():
			return fmt.Errorf("export: %q is not a regular file, directory or symlink", hdr.Name)
		}
		// A regular file must keep its fingerprint while it is copied.
		want, ok := files[key]
		if !ok || stampOf(info) != want {
			return fmt.Errorf("export: %q: %w", hdr.Name, ErrSourceUnstable)
		}
		if data, ok := published[key]; ok {
			hdr.Size = int64(len(data))
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			_, err := tw.Write(data)
			return err
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		// #nosec G304 G122 -- p is a regular file from walking a snapshot of the
		// scenario's own src/ tree.
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		if _, err := io.Copy(tw, f); err != nil {
			return err
		}
		if err := unchanged(f, want); err != nil {
			return fmt.Errorf("export: %q: %w", hdr.Name, err)
		}
		return nil
	})
}

// extractArchive expands a gzip'd tar stream into destDir's src/, accepting
// only files, directories and symlinks that resolve inside src/, requiring
// the descriptor, and stopping past maxBytes of content or maxEntries
// entries. Every entry is written through an os.Root at src/, so no entry
// reaches outside it, even through a symlink extracted earlier.
func extractArchive(src io.Reader, destDir string, maxBytes int64, maxEntries int) error {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return fmt.Errorf("import: open gzip: %w", err)
	}
	defer func() { _ = gz.Close() }()
	srcDir := filepath.Join(destDir, srcRel)
	if err := os.MkdirAll(srcDir, dirPerm); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}
	defer func() { _ = root.Close() }()

	// Extract each entry, then check the descriptor arrived and every
	// symlink resolves inside src/.
	x := &extraction{root: root, maxBytes: maxBytes, remaining: maxBytes, maxEntries: maxEntries}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("import: read archive: %w", err)
		}
		if err := x.add(hdr, tr); err != nil {
			return err
		}
	}
	if !x.sawDescriptor {
		return fmt.Errorf("import: archive has no %s", descriptorRel)
	}
	return x.checkSymlinks()
}

// extraction is one archive being extracted: the src/ root entries are
// written through, the byte and entry budgets, and what was seen so far.
type extraction struct {
	root          *os.Root
	maxBytes      int64
	remaining     int64
	maxEntries    int
	entries       int
	sawDescriptor bool
	// symlinks are the src/-relative paths of the extracted symlinks.
	symlinks []string
}

// add extracts one archive entry by type, counting it against the entry
// budget; a skippable entry is ignored.
func (x *extraction) add(hdr *tar.Header, content io.Reader) error {
	if ignorableArchiveEntry(hdr) {
		return nil
	}
	if x.entries++; x.entries > x.maxEntries {
		return fmt.Errorf("import: archive has more than %d entries", x.maxEntries)
	}
	name, err := safeArchivePath(hdr.Name)
	if err != nil {
		return err
	}
	rel := srcRelative(name)
	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := x.root.MkdirAll(rel, dirPerm); err != nil {
			return fmt.Errorf("import: %w", err)
		}
		return nil
	case tar.TypeReg:
		return x.addFile(name, rel, content)
	case tar.TypeSymlink:
		return x.addSymlink(name, rel, hdr.Linkname)
	default:
		return fmt.Errorf("import: unsupported archive entry %q", hdr.Name)
	}
}

// addFile writes one regular file entry at rel, charging its bytes to the
// remaining budget and noting the descriptor.
func (x *extraction) addFile(name, rel string, content io.Reader) error {
	if err := x.root.MkdirAll(filepath.Dir(rel), dirPerm); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	written, err := extractFile(x.root, rel, content, x.remaining)
	if errors.Is(err, errArchiveTooLarge) {
		return fmt.Errorf("import: archive exceeds the %d-byte limit", x.maxBytes)
	}
	if err != nil {
		return err
	}
	x.remaining -= written
	if name == filepath.FromSlash(descriptorRel) {
		x.sawDescriptor = true
	}
	return nil
}

// addSymlink creates rel as a symlink to linkname, which must name a path
// inside src/.
func (x *extraction) addSymlink(name, rel, linkname string) error {
	if err := symlinkInsideSrc(name, linkname); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	if err := x.root.MkdirAll(filepath.Dir(rel), dirPerm); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	if err := x.root.Symlink(linkname, rel); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	x.symlinks = append(x.symlinks, rel)
	return nil
}

// checkSymlinks refuses a symlink that, resolved through the other
// symlinks, leads outside src/; a dangling symlink is accepted.
func (x *extraction) checkSymlinks() error {
	if err := symlinksResolveInside(x.root, x.symlinks); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	return nil
}

// symlinksResolveInside refuses the first of links, paths relative to root,
// that resolves outside root; a dangling symlink is accepted.
func symlinksResolveInside(root *os.Root, links []string) error {
	for _, rel := range links {
		if _, err := root.Stat(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("symlink %q does not resolve inside %s/: %w", filepath.ToSlash(filepath.Join(srcRel, rel)), srcRel, err)
		}
	}
	return nil
}

// srcRelative returns a safeArchivePath name relative to src/, "." for src/
// itself.
func srcRelative(name string) string {
	if name == srcRel {
		return "."
	}
	return strings.TrimPrefix(name, srcRel+string(os.PathSeparator))
}

// ignorableArchiveEntry reports whether an entry is skipped: a macOS
// AppleDouble file ("._" prefix) or the archive's own "./" root directory.
func ignorableArchiveEntry(hdr *tar.Header) bool {
	if strings.HasPrefix(path.Base(hdr.Name), "._") {
		return true
	}
	return hdr.Typeflag == tar.TypeDir && path.Clean(hdr.Name) == "."
}

// safeArchivePath returns an archive entry name as a relative OS path,
// rejecting absolute paths, traversal and anything outside src/.
func safeArchivePath(name string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(name))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("import: unsafe path %q in archive", name)
	}
	first := clean
	if i := strings.IndexRune(clean, os.PathSeparator); i >= 0 {
		first = clean[:i]
	}
	if first != srcRel {
		return "", fmt.Errorf("import: archive entry %q is outside %s/", name, srcRel)
	}
	return clean, nil
}

// symlinkInsideSrc refuses a symlink entry name whose linkname is absolute
// or resolves outside src/.
func symlinkInsideSrc(name, linkname string) error {
	if filepath.IsAbs(linkname) {
		return fmt.Errorf("symlink %q points to an absolute path", name)
	}
	if _, err := safeArchivePath(filepath.Join(filepath.Dir(filepath.FromSlash(name)), filepath.FromSlash(linkname))); err != nil {
		return fmt.Errorf("symlink %q points outside %s/", name, srcRel)
	}
	return nil
}

// extractFile writes one archive entry to rel under root, refusing it with
// errArchiveTooLarge past budget; it returns the bytes written.
func extractFile(root *os.Root, rel string, content io.Reader, budget int64) (int64, error) {
	// #nosec G302 -- a scenario's source is non-secret and kept world-readable.
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, filePerm)
	if err != nil {
		return 0, fmt.Errorf("import: %w", err)
	}
	defer func() { _ = f.Close() }()
	written, err := io.CopyN(f, content, budget+1)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if err != nil {
		return 0, fmt.Errorf("import: %w", err)
	}
	if written > budget {
		return 0, errArchiveTooLarge
	}
	return written, nil
}

// pendingType is a node type a scenario references that is not yet in its own
// src/nodes/, together with the shared-library bytes that would make it local.
type pendingType struct {
	// name is the type's file name within src/nodes/ ("<id>.yaml").
	name string
	// content is the type file's bytes, read from the shared library.
	content []byte
}
