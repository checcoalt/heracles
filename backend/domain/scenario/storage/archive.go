package storage

import (
	"archive/tar"
	"bytes"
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
	"time"

	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// srcRel is the exportable scenario subtree; var/ and dist/ are never packaged.
const srcRel = "src"

// ErrExists is returned when the target scenario id already exists.
var ErrExists = errors.New("scenario already exists")

// Import unpacks an exported archive as the new scenario id (assemble) and
// returns the names of the entries it left out: the "._" files macOS adds to an
// archive. It refuses, as scenario.ErrInvalidContent, an archive that is
// corrupted, is over limits (extractArchive), or whose source is not valid.
func (r *Repository) Import(ctx context.Context, id string, src io.Reader, limits vcs.SubtreeLimits) ([]string, error) {
	logging.Trace(ctx, nil, "import scenario archive", "scenario_id", id, "limits", limits)
	var ignored []string
	err := r.assemble(ctx, id, func(dir string) error {
		var err error
		if ignored, err = extractArchive(src, filepath.Join(dir, srcRel), limits); err != nil {
			return refused(err)
		}
		return nil
	})
	if errors.Is(err, ErrInvalidSource) {
		err = refused(err)
	}
	return ignored, err
}

// filePerm is the permission of a source file written by the repository:
// a scenario's source is non-secret and readable by the container tooling.
const filePerm = 0o644

// execPerm is filePerm for an executable source file.
const execPerm = 0o755

// dirPerm is the permission of a directory created while importing: readable by
// the backend's group so the container tooling can reach the source.
const dirPerm = 0o750

// writeArchive streams a gzip'd tar of snapshot s's src/ into w; a file in
// published is archived with those bytes instead of its own.
func writeArchive(w io.Writer, s *Snapshot, published map[string][]byte) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: srcRel + "/", Mode: dirPerm}); err != nil {
		return err
	}
	for _, e := range s.entries {
		if err := archiveEntry(tw, s.SrcDir(), e, published); err != nil {
			return fmt.Errorf("export: %s: %w", e.Path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// archiveEntry writes entry e of the source tree srcDir into tw, named from
// "src/" and without its owner. A file must keep its fingerprint until it is
// copied (ErrSourceUnstable).
func archiveEntry(tw *tar.Writer, srcDir string, e SourceEntry, published map[string][]byte) error {
	hdr := &tar.Header{Typeflag: tar.TypeReg, Name: srcRel + "/" + e.Path, Mode: int64(e.Stamp.Mode.Perm())}
	if e.Stamp.Mode.IsDir() {
		hdr.Typeflag, hdr.Name = tar.TypeDir, hdr.Name+"/"
		return tw.WriteHeader(hdr)
	}
	// #nosec G304 -- an entry of a snapshot of the scenario's own src/ tree.
	f, err := os.Open(filepath.Join(srcDir, filepath.FromSlash(e.Path)))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := unchanged(f, e.Stamp); err != nil {
		return err
	}
	var content io.Reader = f
	hdr.Size, hdr.ModTime = e.Stamp.Size, time.Unix(0, e.Stamp.ModTime)
	if data, ok := published[e.Path]; ok {
		content, hdr.Size = bytes.NewReader(data), int64(len(data))
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	// No more than the header says: a file that grew is reported as changed.
	if _, err := io.CopyN(tw, content, hdr.Size); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return unchanged(f, e.Stamp)
}

// extractArchive expands a gzip'd tar stream into the new directory srcDir,
// accepting only files and directories under src/ (vcs.NotSource) and requiring
// the descriptor. It returns the names of the entries it left out
// (ignorableArchiveEntry). It stops past limits, whose MaxFiles counts every
// entry and every folder an entry needs. Every entry is written through an
// os.Root at srcDir, so none reaches outside it.
func extractArchive(src io.Reader, srcDir string, limits vcs.SubtreeLimits) ([]string, error) {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, fmt.Errorf("open gzip: %w", err)
	}
	defer func() { _ = gz.Close() }()
	if err := os.Mkdir(srcDir, dirPerm); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	var ignored []string
	budget := limits.MaxTotalBytes
	entries, folders := 0, map[string]bool{".": true}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}
		if budget -= hdr.Size; budget < 0 {
			return nil, fmt.Errorf("archive exceeds the %d-byte limit", limits.MaxTotalBytes)
		}
		rel, skip := ".", ignorableArchiveEntry(hdr)
		if !skip {
			if rel, err = archiveRel(hdr.Name); err != nil {
				return nil, err
			}
		}
		if len(rel) > limits.MaxPathBytes {
			return nil, fmt.Errorf("an archive entry's path is longer than %d bytes: it starts with %.80q", limits.MaxPathBytes, rel)
		}
		if hdr.Size > limits.MaxFileBytes {
			return nil, fmt.Errorf("%q is %d bytes, over the %d-byte limit", hdr.Name, hdr.Size, limits.MaxFileBytes)
		}
		// Count the entry, then the folders above it not seen yet
		entries++
		if hdr.Typeflag == tar.TypeDir {
			folders[rel] = true
		}
		for dir := path.Dir(rel); !folders[dir]; dir = path.Dir(dir) {
			folders[dir] = true
			entries++
		}
		if entries > limits.MaxFiles {
			return nil, fmt.Errorf("archive has more than %d entries, folders included", limits.MaxFiles)
		}
		if skip {
			ignored = append(ignored, hdr.Name)
			continue
		}
		if err := extractEntry(root, filepath.FromSlash(rel), hdr, tr); err != nil {
			return nil, err
		}
	}
	// Gzip checks its sum at its very end, which the tar does not reach.
	if _, err := io.Copy(io.Discard, io.LimitReader(gz, limits.MaxTotalBytes)); err != nil {
		return nil, fmt.Errorf("read archive: %w", err)
	}
	if _, err := root.Lstat(DescriptorFile); err != nil {
		return nil, fmt.Errorf("archive has no %s", descriptorRel)
	}
	return ignored, nil
}

// extractEntry writes one archive entry at rel under root, the archive's src/. A
// file keeps its executable bit.
func extractEntry(root *os.Root, rel string, hdr *tar.Header, content io.Reader) error {
	switch hdr.Typeflag {
	case tar.TypeDir:
		return root.MkdirAll(rel, dirPerm)
	case tar.TypeReg:
	default:
		return errors.New(vcs.NotSource(hdr.Name))
	}
	if err := root.MkdirAll(filepath.Dir(rel), dirPerm); err != nil {
		return err
	}
	perm := fs.FileMode(filePerm)
	if hdr.Mode&0o111 != 0 {
		perm = execPerm
	}
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = io.CopyN(f, content, hdr.Size)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// ignorableArchiveEntry reports whether an entry is left out: a macOS
// AppleDouble file ("._" prefix).
func ignorableArchiveEntry(hdr *tar.Header) bool {
	return strings.HasPrefix(path.Base(hdr.Name), "._")
}

// archiveRel returns the path within src/ of an archive entry, "." for src/
// itself and for the archive's own root directory, refusing any other place.
func archiveRel(name string) (string, error) {
	clean := path.Clean(name)
	if clean == "." || clean == srcRel {
		return ".", nil
	}
	rel, ok := strings.CutPrefix(clean, srcRel+"/")
	if !ok {
		return "", fmt.Errorf("archive entry %q is outside %s/", name, srcRel)
	}
	return rel, nil
}
