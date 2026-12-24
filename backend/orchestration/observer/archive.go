package observer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"heracles/backend/logging"
)

// ArchiveRun streams run id's directory as a gzip-compressed tar: every
// regular file ListFiles lists, in path order, under its path relative to
// the run directory. Links and special files are left out and every file is
// opened through an os.Root, so nothing archived comes from outside the run.
// A run still being written is archived as a snapshot: each file holds the
// bytes it had when the archive reached it. A failure while archiving is the
// reader's error; closing the reader early stops the archive.
// ctx carries the logger.
func ArchiveRun(ctx context.Context, scenarioDir, id string) (io.ReadCloser, error) {
	dir, err := runDir(scenarioDir, id)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("run %q: %w", id, ErrRunNotFound)
	}
	pr, pw := io.Pipe()
	// The archive is written as the caller reads it, never held in memory
	go func() {
		defer func() { _ = root.Close() }()
		files, err := writeArchive(root, pw)
		if err != nil {
			_ = pw.CloseWithError(fmt.Errorf("observer: archive run %q: %w", id, err))
			return
		}
		logging.Trace(ctx, nil, "observer run archived", "run", id, "files", files)
		_ = pw.Close()
	}()
	return pr, nil
}

// writeArchive writes root's regular files to w as a gzip-compressed tar
// and returns how many it wrote. It compresses for speed: captures are large,
// and the default level gains a few percent for more than twice the time.
func writeArchive(root *os.Root, w io.Writer) (int, error) {
	gz, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return 0, err
	}
	tw := tar.NewWriter(gz)
	files := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && name != "." {
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() || isRunTemp(d.Name()) {
			return nil
		}
		added, err := archiveFile(root, tw, name)
		if added {
			files++
		}
		return err
	})
	if err != nil {
		return files, err
	}
	if err := tw.Close(); err != nil {
		return files, err
	}
	return files, gz.Close()
}

// archiveFile appends the regular file name of root to tw, cut at the size
// it has now so a file still growing stays a valid entry. A file gone since
// the walk listed it (a live run replaces run.json through a temporary
// file) is left out.
func archiveFile(root *os.Root, tw *tar.Writer, name string) (bool, error) {
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Size:     info.Size(),
		Mode:     int64(info.Mode().Perm()),
		ModTime:  info.ModTime(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return false, err
	}
	if _, err := io.CopyN(tw, f, info.Size()); err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}
