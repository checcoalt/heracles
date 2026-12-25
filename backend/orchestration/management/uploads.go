package management

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"heracles/backend/config"
	"heracles/backend/logging"
)

var (
	// ErrUploadNotFound is returned for an upload session that does not exist:
	// never begun, already committed or aborted, or expired.
	ErrUploadNotFound = errors.New("upload session not found")
	// ErrUploadOffset is returned when an AppendUpload chunk does not start
	// where the session's payload currently ends.
	ErrUploadOffset = errors.New("upload offset does not match the bytes received")
	// ErrTooManyUploads is returned when management.max_upload_sessions
	// sessions are already open.
	ErrTooManyUploads = errors.New("too many upload sessions are open")
)

// UploadKind names what an upload session's payload becomes on commit.
type UploadKind int

const (
	// UploadKindScenarioImport unpacks the payload, an exported archive, as a
	// new scenario.
	UploadKindScenarioImport UploadKind = iota + 1
	// UploadKindVMImage stores the payload as a new disk image in the vm/
	// library.
	UploadKindVMImage
)

// stagedSuffix marks a file in the upload directory as a session's staged
// payload, so the expiry sweep never touches anything else there.
const stagedSuffix = ".part"

// uploadIDBytes is the number of random bytes in an upload session id.
const uploadIDBytes = 16

// uploadSession is one open upload: its target and the file staging the bytes
// received so far. mu serializes appends with each other and with the commit
// or abort that ends the session.
type uploadSession struct {
	mu       sync.Mutex
	kind     UploadKind
	target   string
	path     string
	file     *os.File
	size     int64
	lastUsed time.Time
}

// uploads is the registry of open upload sessions under the [management]
// limits. A session lives only in memory: after a restart its staged file is
// an orphan, which the expiry sweep removes once it has gone untouched for
// the TTL.
type uploads struct {
	mu       sync.Mutex
	sessions map[string]*uploadSession
	limits   config.Management
	now      func() time.Time
}

// newUploads returns an empty session registry bound by limits.
func newUploads(limits config.Management) *uploads {
	return &uploads{sessions: map[string]*uploadSession{}, limits: limits, now: time.Now}
}

// BeginUpload opens an upload session whose payload becomes target on
// commit: a new scenario's id for UploadKindScenarioImport, a new disk image's
// file name for UploadKindVMImage. The target is checked now, so an upload
// that could never commit fails before any byte is sent. It returns the
// session id and the largest chunk AppendUpload accepts.
func (o *Library) BeginUpload(ctx context.Context, kind UploadKind, target string) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if err := o.checkUploadTarget(ctx, kind, target); err != nil {
		return "", 0, err
	}
	id, f, err := createStagedUpload(ctx, o.uploads.limits.UploadDir)
	if err != nil {
		return "", 0, err
	}
	session := &uploadSession{kind: kind, target: target, path: f.Name(), file: f}
	if err := o.uploads.register(ctx, id, session); err != nil {
		return "", 0, errors.Join(err, session.discard())
	}
	return id, o.uploads.limits.UploadChunkBytes, nil
}

// AppendUpload adds chunk to session id's payload. offset must equal the bytes
// the session already holds (ErrUploadOffset otherwise); a chunk over the chunk
// limit, or past its target's size cap, is ErrInvalidContent. It returns the
// payload's new size.
func (o *Library) AppendUpload(ctx context.Context, id string, offset int64, chunk []byte) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if limit := o.uploads.limits.UploadChunkBytes; len(chunk) > limit {
		return 0, fmt.Errorf("%w: upload chunk of %d bytes exceeds the %d byte limit", ErrInvalidContent, len(chunk), limit)
	}
	s, err := o.uploads.get(ctx, id)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	size, err := s.append(ctx, offset, chunk, o.uploads.payloadLimit(s.kind))
	if err != nil {
		return 0, fmt.Errorf("upload %q: %w", id, err)
	}
	s.lastUsed = o.uploads.now()
	return size, nil
}

// CommitUpload ends session id and hands its payload to the target: an
// archive is imported as a new scenario, a disk image stored in the vm/
// library. The session and its staged bytes are gone afterwards, whether or
// not the commit succeeded.
func (o *Library) CommitUpload(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := o.uploads.take(ctx, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer removeStaged(ctx, s.path)
	if err := s.close(); err != nil {
		return fmt.Errorf("close staged upload %q: %w", id, err)
	}
	// A disk image is linked in place; an archive is read and imported
	if s.kind == UploadKindVMImage {
		return o.vmImages().storeStaged(ctx, s.path, s.target)
	}
	// #nosec G304 -- s.path is the backend-generated staging path from BeginUpload.
	payload, err := os.Open(s.path)
	if err != nil {
		return fmt.Errorf("open staged upload %q: %w", id, err)
	}
	defer func() { _ = payload.Close() }()
	return o.importArchive(ctx, s.target, payload)
}

// AbortUpload ends session id without committing it and deletes its staged
// bytes.
func (o *Library) AbortUpload(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := o.uploads.take(ctx, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discard()
}

// checkUploadTarget refuses a target its upload could never commit to.
func (o *Library) checkUploadTarget(ctx context.Context, kind UploadKind, target string) error {
	switch kind {
	case UploadKindScenarioImport:
		return o.repo().CheckImportTarget(ctx, target)
	case UploadKindVMImage:
		return o.vmImages().checkNew(ctx, target)
	default:
		return fmt.Errorf("unknown upload kind %d", kind)
	}
}

// createStagedUpload creates a new session id and its empty staging file
// under dir.
func createStagedUpload(ctx context.Context, dir string) (string, *os.File, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", nil, fmt.Errorf("create upload directory %q: %w", dir, err)
	}
	raw := make([]byte, uploadIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate upload id: %w", err)
	}
	id := hex.EncodeToString(raw)
	path := filepath.Join(dir, id+stagedSuffix)
	logging.Trace(ctx, nil, "create staged upload", "upload_id", id, "path", path)
	// #nosec G304 -- id is backend-generated hex, so path is confined to dir.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", nil, fmt.Errorf("create staged upload %q: %w", path, err)
	}
	return id, f, nil
}

// payloadLimit is the largest payload an upload of kind may carry.
func (u *uploads) payloadLimit(kind UploadKind) int64 {
	if kind == UploadKindVMImage {
		return u.limits.VMImageMaxBytes
	}
	return u.limits.ImportMaxBytes
}

// register adds session id after sweeping expired ones, refusing it when
// management.max_upload_sessions are already open.
func (u *uploads) register(ctx context.Context, id string, s *uploadSession) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sweepLocked(ctx)
	if limit := u.limits.MaxUploadSessions; len(u.sessions) >= limit {
		return fmt.Errorf("%w (%d)", ErrTooManyUploads, limit)
	}
	s.lastUsed = u.now()
	u.sessions[id] = s
	return nil
}

// get returns open session id, sweeping expired sessions first.
func (u *uploads) get(ctx context.Context, id string) (*uploadSession, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.getLocked(ctx, id)
}

// take removes open session id from the registry and returns it, so no
// further AppendUpload can reach it.
func (u *uploads) take(ctx context.Context, id string) (*uploadSession, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	s, err := u.getLocked(ctx, id)
	delete(u.sessions, id)
	return s, err
}

// getLocked is get for a caller that holds u.mu.
func (u *uploads) getLocked(ctx context.Context, id string) (*uploadSession, error) {
	u.sweepLocked(ctx)
	if s, ok := u.sessions[id]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("upload %q: %w", id, ErrUploadNotFound)
}

// sweepLocked drops every session idle for longer than the TTL, then removes
// the orphaned staged files. A session busy with an append is active by
// definition and skipped. The caller holds u.mu.
func (u *uploads) sweepLocked(ctx context.Context) {
	now := u.now()
	owned := make(map[string]bool, len(u.sessions))
	for id, s := range u.sessions {
		if !s.mu.TryLock() {
			owned[s.path] = true
			continue
		}
		if now.Sub(s.lastUsed) > u.limits.UploadTTL {
			delete(u.sessions, id)
			logging.FromContext(ctx, nil).Debug("upload session expired", "upload_id", id, "target", s.target)
			if err := s.discard(); err != nil {
				logging.FromContext(ctx, nil).Warn("discard expired upload failed", "upload_id", id, "error", err)
			}
		} else {
			owned[s.path] = true
		}
		s.mu.Unlock()
	}
	u.removeOrphans(ctx, now, owned)
}

// removeOrphans deletes every staged file in the upload directory that no
// session owns and that has gone untouched for longer than the TTL: one left
// behind by a previous backend run.
func (u *uploads) removeOrphans(ctx context.Context, now time.Time, owned map[string]bool) {
	dir := u.limits.UploadDir
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		logging.FromContext(ctx, nil).Warn("read upload directory failed", "dir", dir, "error", err)
		return
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if e.IsDir() || !strings.HasSuffix(e.Name(), stagedSuffix) || owned[path] {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > u.limits.UploadTTL {
			logging.FromContext(ctx, nil).Debug("orphaned staged upload removed", "path", path)
			removeStaged(ctx, path)
		}
	}
}

// removeStaged deletes the staged file at path, warning when it cannot; the
// expiry sweep retries an orphan it leaves.
func removeStaged(ctx context.Context, path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logging.FromContext(ctx, nil).Warn("remove staged upload failed", "path", path, "error", err)
	}
}

// append writes chunk to the staged payload, which must end at offset and may
// not grow past limit, and returns the payload's new size. A failed write is
// rolled back, so the client retries the same offset. The caller holds s.mu.
func (s *uploadSession) append(ctx context.Context, offset int64, chunk []byte, limit int64) (int64, error) {
	if s.file == nil {
		// Committed, aborted or expired since the registry handed it out.
		return 0, ErrUploadNotFound
	}
	if offset != s.size {
		return 0, fmt.Errorf("chunk at offset %d, want %d: %w", offset, s.size, ErrUploadOffset)
	}
	if s.size+int64(len(chunk)) > limit {
		return 0, fmt.Errorf("%w: payload exceeds the %d byte limit", ErrInvalidContent, limit)
	}
	logging.Trace(ctx, nil, "stage upload chunk", "path", s.path, "offset", offset, "bytes", len(chunk))
	if _, err := s.file.Write(chunk); err != nil {
		return 0, errors.Join(fmt.Errorf("stage chunk: %w", err), s.rollback())
	}
	s.size += int64(len(chunk))
	return s.size, nil
}

// rollback cuts the staged file back to the bytes acknowledged so far. The
// caller holds s.mu.
func (s *uploadSession) rollback() error {
	if err := s.file.Truncate(s.size); err != nil {
		return fmt.Errorf("roll back staged upload: %w", err)
	}
	if _, err := s.file.Seek(s.size, io.SeekStart); err != nil {
		return fmt.Errorf("roll back staged upload: %w", err)
	}
	return nil
}

// close closes the session's staging file, marking the session ended. The
// caller holds s.mu.
func (s *uploadSession) close() error {
	f := s.file
	s.file = nil
	if f == nil {
		return nil
	}
	return f.Close()
}

// discard ends the session and deletes its staged bytes. The caller holds
// s.mu.
func (s *uploadSession) discard() error {
	closeErr := s.close()
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(closeErr, fmt.Errorf("remove staged upload %q: %w", s.path, err))
	}
	return closeErr
}
