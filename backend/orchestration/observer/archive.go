package observer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"

	"heracles/backend/logging"
)

// ArchiveRun streams run id's directory as a gzip-compressed tar: every
// file ListFiles lists, under its path relative to the run directory.
// A run still being written is archived as a snapshot: each file holds the
// bytes it had when the archive reached it. A failure while archiving, a file gone or
// cut short included, is the reader's error; closing the reader early stops the
// archive.
// ctx carries the logger.
func ArchiveRun(ctx context.Context, scenarioDir, id string) (io.ReadCloser, error) {
	root, err := openRun(scenarioDir, id)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	// The archive is written as the caller reads it, never held in memory
	go func() {
		defer func() { _ = root.Close() }()
		if err := writeArchive(root, pw); err != nil {
			_ = pw.CloseWithError(fmt.Errorf("observer: archive run %q: %w", id, err))
			return
		}
		logging.Trace(ctx, nil, "observer run archived", "run", id)
		_ = pw.Close()
	}()
	return pr, nil
}

// writeArchive writes root's files to w as a gzip-compressed tar. It compresses for
// speed: captures are large, and the default level gains a few percent for more than
// twice the time.
func writeArchive(root *os.Root, w io.Writer) error {
	gz, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	if err := walkRun(root, func(name string, _ int64) error { return archiveFile(root, tw, name) }); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// archiveFile appends the regular file name of root to tw, cut at the size
// it has now so a file still growing stays a valid entry.
func archiveFile(root *os.Root, tw *tar.Writer, name string) error {
	f, err := openRegular(root, name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Size:     info.Size(),
		Mode:     int64(info.Mode().Perm()),
		ModTime:  info.ModTime(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if _, err := io.CopyN(tw, f, info.Size()); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
