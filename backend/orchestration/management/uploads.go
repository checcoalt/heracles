package management

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"heracles/backend/logging"
)

var (
	// ErrUploadNotFound is returned for an upload session that does not exist:
	// never begun, already ended, or expired.
	ErrUploadNotFound = errors.New("upload session not found")
	// ErrUploadOffset is returned when an AppendUpload chunk does not start
	// where the session's payload currently ends.
	ErrUploadOffset = errors.New("upload offset does not match the bytes received")
	// ErrTooManyUploads is returned when management.max_upload_sessions
	// sessions are already open.
	ErrTooManyUploads = errors.New("too many upload sessions are open")
	// ErrNoSpace is returned when the disk an upload is staged on has no room
	// for its payload.
	ErrNoSpace = errors.New("not enough free space on the disk")
)

// stagedPrefix starts the name of a session's staged file. An archive is staged
// in management.upload_dir, a disk image in the vm/ library, whose listing
// leaves out the names that start with a dot.
const stagedPrefix = ".upload-"

const (
	// uploadChunkBytes is the largest slice one AppendUpload call may send.
	uploadChunkBytes = 4 << 20
	// uploadTTL is the idle time after which a session is deleted with its bytes.
	uploadTTL = time.Hour
)

// commitFunc hands an upload's staged payload to its target. It returns the
// names of what it left out of it.
type commitFunc func(ctx context.Context, staged *os.File) ([]string, error)

// uploadSession is one open upload: the file staging its payload, of size
// bytes in the end and received so far, what its commit does, and the timer
// that ends it when it stays idle.
type uploadSession struct {
	file           *os.File
	size, received int64
	commit         commitFunc
	expiry         *time.Timer
}

// uploads is the registry of open upload sessions, at most limit. mu guards
// the sessions and their fields: chunks are written one at a time. A session taken
// out of the registry belongs to who took it.
type uploads struct {
	mu       sync.Mutex
	sessions map[string]*uploadSession
	limit    int
}

// removeLeftoverUploads deletes the files an earlier run staged in dirs: a
// session lives only in memory.
func removeLeftoverUploads(logger *slog.Logger, dirs ...string) {
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("cannot look for unfinished uploads", "dir", dir, "error", err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), stagedPrefix) {
				removeStaged(logger, filepath.Join(dir, e.Name()))
			}
		}
	}
}

// removeStaged deletes the staged file at path, warning when it cannot: the
// next start tries again.
func removeStaged(logger *slog.Logger, path string) {
	if err := os.Remove(path); err != nil {
		logger.Warn("cannot remove a staged upload", "path", path, "error", err)
	}
}

// BeginImport opens the upload of an exported archive of size bytes, which its
// commit unpacks as the new scenario id. It returns the session id and the
// largest chunk AppendUpload accepts.
func (o *Library) BeginImport(ctx context.Context, id string, size int64) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if err := o.repo().CheckFree(ctx, id); err != nil {
		return "", 0, err
	}
	dir := o.cfg.Management.UploadDir
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, fmt.Errorf("create upload directory %q: %w", dir, err)
	}
	return o.beginUpload(ctx, dir, size, o.cfg.VCS.SubtreeMaxBytes, func(ctx context.Context, staged *os.File) ([]string, error) {
		return o.importArchive(ctx, id, staged)
	})
}

// BeginVMImageUpload opens the upload of a disk image of size bytes, which its
// commit adds to the vm/ library as name. It returns what BeginImport does.
func (o *Library) BeginVMImageUpload(ctx context.Context, name string, size int64) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	lib := o.vmImages()
	if err := lib.checkNew(ctx, name); err != nil {
		return "", 0, err
	}
	return o.beginUpload(ctx, lib.dir, size, lib.maxBytes, func(ctx context.Context, staged *os.File) ([]string, error) {
		return nil, lib.publish(ctx, staged.Name(), name)
	})
}

// beginUpload opens a session staging size bytes in dir for commit. A payload
// that is empty or over limit is ErrInvalidContent, one the disk has no room for
// ErrNoSpace: neither is asked for a byte.
func (o *Library) beginUpload(ctx context.Context, dir string, size, limit int64, commit commitFunc) (string, int, error) {
	if size < 1 || size > limit {
		return "", 0, fmt.Errorf("%w: an upload of %d bytes: it must have at least 1 and at most %d", ErrInvalidContent, size, limit)
	}
	_, free, err := o.disk.DiskUsage(ctx, dir)
	if err != nil {
		return "", 0, fmt.Errorf("read the free space of %q: %w", dir, err)
	}
	if uint64(size) > free {
		return "", 0, fmt.Errorf("%w: %q has %d bytes free and the upload has %d", ErrNoSpace, dir, free, size)
	}
	id, err := o.uploads.open(ctx, dir, size, commit)
	return id, uploadChunkBytes, err
}

// open registers a new session with its empty staged file in dir, and returns
// its id.
func (u *uploads) open(ctx context.Context, dir string, size int64, commit commitFunc) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.sessions) >= u.limit {
		return "", fmt.Errorf("%w (%d)", ErrTooManyUploads, u.limit)
	}
	id := rand.Text()
	path := filepath.Join(dir, stagedPrefix+id)
	logging.Trace(ctx, nil, "create staged upload", "upload_id", id, "path", path)
	// #nosec G304 -- a generated name in a configured directory.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create staged upload: %w", err)
	}
	expired := context.WithoutCancel(ctx)
	u.sessions[id] = &uploadSession{file: f, size: size, commit: commit, expiry: time.AfterFunc(uploadTTL, func() {
		logging.FromContext(expired, nil).Debug("upload session expired", "upload_id", id)
		u.mu.Lock()
		s := u.sessions[id]
		delete(u.sessions, id)
		u.mu.Unlock()
		s.discard(expired)
	})}
	return id, nil
}

// find returns open session id with its expiry stopped. One whose expiry has
// begun is gone. The caller holds u.mu.
func (u *uploads) find(id string) (*uploadSession, error) {
	if s, ok := u.sessions[id]; ok && s.expiry.Stop() {
		return s, nil
	}
	return nil, fmt.Errorf("upload %q: %w", id, ErrUploadNotFound)
}

// take removes open session id from the registry and returns it.
func (u *uploads) take(id string) (*uploadSession, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	s, err := u.find(id)
	if err == nil {
		delete(u.sessions, id)
	}
	return s, err
}

// AppendUpload adds chunk to session id's payload. offset must equal the bytes
// the session already holds (ErrUploadOffset otherwise); a chunk over the chunk
// limit, or past the size the upload began with, is ErrInvalidContent. A chunk
// that is refused or cannot be written ends the session.
func (o *Library) AppendUpload(ctx context.Context, id string, offset int64, chunk []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	u := o.uploads
	u.mu.Lock()
	defer u.mu.Unlock()
	s, err := u.find(id)
	if err != nil {
		return err
	}
	logging.Trace(ctx, nil, "stage upload chunk", "upload_id", id, "offset", offset, "bytes", len(chunk))
	if err := s.append(offset, chunk); err != nil {
		delete(u.sessions, id)
		s.discard(ctx)
		return fmt.Errorf("upload %q: %w", id, err)
	}
	s.expiry.Reset(uploadTTL)
	return nil
}

// append writes chunk, at most uploadChunkBytes that start at offset, at the end of
// the staged payload.
func (s *uploadSession) append(offset int64, chunk []byte) error {
	if len(chunk) > uploadChunkBytes {
		return fmt.Errorf("%w: upload chunk of %d bytes exceeds the %d byte limit", ErrInvalidContent, len(chunk), uploadChunkBytes)
	}
	if offset != s.received {
		return fmt.Errorf("chunk at offset %d, want %d: %w", offset, s.received, ErrUploadOffset)
	}
	if s.received+int64(len(chunk)) > s.size {
		return fmt.Errorf("%w: more than the %d bytes the upload began with", ErrInvalidContent, s.size)
	}
	if _, err := s.file.Write(chunk); err != nil {
		return fmt.Errorf("stage chunk: %w", err)
	}
	s.received += int64(len(chunk))
	return nil
}

// CommitUpload ends session id and hands its payload, which must be whole
// (ErrInvalidContent), to the target: an archive is imported as a new scenario, a
// disk image added to the vm/ library. It returns the names of the archive's
// entries the import left out. The session and its staged bytes are gone
// afterwards, whether or not the commit succeeded.
func (o *Library) CommitUpload(ctx context.Context, id string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s, err := o.uploads.take(id)
	if err != nil {
		return nil, err
	}
	defer s.discard(ctx)
	if s.received != s.size {
		return nil, fmt.Errorf("upload %q: %w: it holds %d of the %d bytes it began with", id, ErrInvalidContent, s.received, s.size)
	}
	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("read staged upload %q: %w", id, err)
	}
	return s.commit(ctx, s.file)
}

// AbortUpload ends session id without committing it and deletes its staged
// bytes.
func (o *Library) AbortUpload(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := o.uploads.take(id)
	if err != nil {
		return err
	}
	s.discard(ctx)
	return nil
}

// discard deletes the staged bytes of a session out of the registry.
func (s *uploadSession) discard(ctx context.Context) {
	_ = s.file.Close()
	removeStaged(logging.FromContext(ctx, nil), s.file.Name())
}
