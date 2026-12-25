package vmimage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"
	"time"

	"heracles/backend/logging"
)

// ErrNotFound is returned when no file has the name.
var ErrNotFound = errors.New("vm image not found")

// The problems of a file whose content could not be read.
const (
	ProblemLink       = "It is a link that leads nowhere or out of its folder: replace it with the image itself."
	ProblemNotRegular = "It is not a regular file: replace it with the image itself."
	ProblemUnreadable = "Heracles cannot read this file: give the user that runs the server read permission on it."
)

// File is an image file as it is on disk: what its first bytes say, its size
// and when it was last modified.
type File struct {
	Info
	SizeBytes  int64
	ModifiedAt time.Time
	// Unreadable is set when the file could not be read at all (permissions, a
	// link that leaves its folder, not a regular file); Problem says why.
	Unreadable bool
}

// Read returns what the file name under the folder dir is, reading only its
// header and never leaving dir, links included. It fails with ErrNotFound when
// nothing has the name; a file that cannot be read comes back Unreadable.
func Read(ctx context.Context, dir, name string) (File, error) {
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	logging.Trace(ctx, nil, "read vm image", "dir", dir, "name", name)
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, fmt.Errorf("vm image %q: %w", name, ErrNotFound)
	}
	if err != nil {
		return File{}, fmt.Errorf("open vm image folder %q: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, fmt.Errorf("vm image %q: %w", name, ErrNotFound)
	}
	var file File
	if err == nil {
		file.SizeBytes, file.ModifiedAt = info.Size(), info.ModTime()
		// A link is judged by the file it leads to, which must stay in dir
		if info.Mode()&fs.ModeSymlink != 0 {
			info, err = root.Stat(name)
		}
	}
	var header []byte
	problem := ProblemUnreadable
	switch {
	case err != nil && !errors.Is(err, fs.ErrPermission):
		// The root refuses a name that leaves it, and a link may lead nowhere
		problem = ProblemLink
	case err != nil:
	case !info.Mode().IsRegular():
		problem, err = ProblemNotRegular, errNotRegular
	default:
		header, err = readHeader(root, name)
	}
	if err != nil {
		logging.FromContext(ctx, nil).Debug("vm image not readable", "name", name, "error", err)
		file.Info, file.Unreadable = Info{Format: FormatUnknown, FormatText: "Unreadable", Problem: problem}, true
		return file, nil
	}
	file.Info = Detect(header)
	return file, nil
}

// errNotRegular is a directory, a pipe or a device where an image should be.
var errNotRegular = errors.New("not a regular file")

// readHeader returns the first HeaderBytes of the file name under root, fewer
// when it is shorter. It never blocks on a file swapped for a pipe since it was
// looked at.
func readHeader(root *os.Root, name string) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	header := make([]byte, HeaderBytes)
	n, err := io.ReadFull(f, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return header[:n], nil
}
