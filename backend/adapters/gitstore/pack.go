package gitstore

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// TransferLimits bound one remote operation while its bytes arrive, never
// only after everything was downloaded.
type TransferLimits struct {
	// MaxBytes caps every response byte the operation reads, the reference
	// advertisement included.
	MaxBytes int64
	// MaxPushBytes caps the packfile a push sends.
	MaxPushBytes int64
	// MaxObjects caps the objects a received packfile may declare.
	MaxObjects int64
	// MaxObjectBytes caps one object of a received packfile -- its
	// inflated size, or for a delta the size of the object it rebuilds --
	// which bounds the memory indexing it takes.
	MaxObjectBytes int64
	// MaxMessageBytes caps a remote's refusal text kept in an error.
	MaxMessageBytes int64
}

// deltaHeaderBytes is enough of a delta's inflated data to hold its two
// size varints (source and target, at most ten bytes each).
const deltaHeaderBytes = 20

// receivePack streams a packfile from r into the new file at dest, scanning
// it as it arrives: the declared object count, every object's size, and
// every delta's target size are checked against limits before the next
// bytes are read, so an oversized pack is refused part-way. It returns the
// object count. Bytes after the pack's checksum are read and dropped, never
// written to dest. A failure removes dest.
func receivePack(r io.Reader, dest string, limits TransferLimits) (int64, error) {
	// #nosec G304 -- dest is a path the caller chose under its own staging.
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, fmt.Errorf("create packfile: %w", err)
	}
	n, size, err := scanPack(io.TeeReader(r, f), limits)
	// The scanner reads ahead: cut what it teed past the checksum, drain the rest
	if err == nil {
		err = f.Truncate(size)
	}
	if err == nil {
		if _, derr := io.Copy(io.Discard, r); derr != nil {
			err = fmt.Errorf("read packfile: %w", derr)
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dest)
		return 0, err
	}
	return n, nil
}

// scanPack reads a whole packfile from r, enforcing limits object by
// object, and returns its object count and its length in bytes.
func scanPack(r io.Reader, limits TransferLimits) (int64, int64, error) {
	sc := packfile.NewScanner(r)
	_, count, err := sc.Header()
	if err != nil {
		return 0, 0, fmt.Errorf("read packfile header: %w", err)
	}
	if int64(count) > limits.MaxObjects {
		return 0, 0, fmt.Errorf("the packfile declares %d objects, over the limit of %d: %w", count, limits.MaxObjects, ErrLimitExceeded)
	}
	probe := &headProbe{}
	// Check each object's size, and a delta's target, before reading on
	for i := uint32(0); i < count; i++ {
		h, err := sc.NextObjectHeader()
		if err != nil {
			return 0, 0, fmt.Errorf("read packfile object: %w", err)
		}
		// A delta's own data counts too: indexing inflates it whole, whatever
		// small object it claims to rebuild.
		if h.Length > limits.MaxObjectBytes {
			return 0, 0, fmt.Errorf("an object of %d bytes exceeds the limit of %d: %w", h.Length, limits.MaxObjectBytes, ErrLimitExceeded)
		}
		delta := h.Type == plumbing.OFSDeltaObject || h.Type == plumbing.REFDeltaObject
		probe.reset()
		if _, _, err := sc.NextObject(probe); err != nil {
			return 0, 0, fmt.Errorf("read packfile object: %w", err)
		}
		if delta {
			target, err := deltaTargetSize(probe.head)
			if err != nil {
				return 0, 0, err
			}
			if target > limits.MaxObjectBytes {
				return 0, 0, fmt.Errorf("a delta rebuilds an object of %d bytes, over the limit of %d: %w", target, limits.MaxObjectBytes, ErrLimitExceeded)
			}
		}
	}
	if _, err := sc.Checksum(); err != nil {
		return 0, 0, fmt.Errorf("read packfile checksum: %w", err)
	}
	// On a stream the scanner cannot seek, but it still reports how far it read
	size, _ := sc.SeekFromStart(0)
	if size <= 0 {
		return 0, 0, errors.New("read packfile: unknown packfile length")
	}
	return int64(count), size, nil
}

// headProbe keeps the first deltaHeaderBytes written to it and discards the
// rest, so inflating an object costs constant memory.
type headProbe struct {
	head []byte
}

// reset forgets the previous object's bytes.
func (p *headProbe) reset() { p.head = p.head[:0] }

// Write implements io.Writer.
func (p *headProbe) Write(b []byte) (int, error) {
	if room := deltaHeaderBytes - len(p.head); room > 0 {
		p.head = append(p.head, b[:min(room, len(b))]...)
	}
	return len(b), nil
}

// deltaTargetSize decodes the target size of a git delta from its first
// bytes: two little-endian base-128 varints, source size then target size.
func deltaTargetSize(head []byte) (int64, error) {
	rest, _, err := readVarint(head)
	if err != nil {
		return 0, err
	}
	_, target, err := readVarint(rest)
	return target, err
}

// readVarint decodes one delta-header varint from b.
func readVarint(b []byte) ([]byte, int64, error) {
	var v int64
	for i, c := range b {
		if i == 9 {
			break
		}
		v |= int64(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return b[i+1:], v, nil
		}
	}
	return nil, 0, errors.New("malformed delta header in the packfile")
}

// InstallPack adds the objects of the packfile at path to the store, which
// indexes it.
func (s *Store) InstallPack(path string) error {
	// #nosec G304 -- path is a packfile this process downloaded under its own staging.
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open packfile: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := packfile.UpdateObjectStorage(s.repo.Storer, f); err != nil {
		return fmt.Errorf("install packfile: %w", err)
	}
	s.trace("installed packfile", "path", path)
	return nil
}

// VerifyComplete checks that every object reachable from tips is in the
// store: each commit back to one of known (commits whose history was
// verified when they arrived) or to a root, and each tree and blob of those
// commits. A missing object is ErrIncompleteHistory.
func (s *Store) VerifyComplete(tips, known []string) error {
	stop := map[plumbing.Hash]bool{}
	for _, k := range known {
		h, err := parseHash(k)
		if err != nil {
			return err
		}
		stop[h] = true
	}
	queue := make([]plumbing.Hash, 0, len(tips))
	for _, t := range tips {
		h, err := parseHash(t)
		if err != nil {
			return err
		}
		queue = append(queue, h)
	}
	visited := map[plumbing.Hash]bool{}
	for len(queue) > 0 {
		h := queue[0]
		queue = queue[1:]
		if stop[h] || visited[h] {
			continue
		}
		visited[h] = true
		c, err := s.repo.CommitObject(h)
		if err != nil {
			return incomplete(h, err)
		}
		if err := s.verifyTree(c.TreeHash, visited); err != nil {
			return err
		}
		queue = append(queue, c.ParentHashes...)
	}
	s.trace("verified history", "tips", len(tips), "known", len(known), "visited", len(visited))
	return nil
}

// verifyTree checks tree h and everything below it exist, skipping what
// visited already holds.
func (s *Store) verifyTree(h plumbing.Hash, visited map[plumbing.Hash]bool) error {
	if visited[h] {
		return nil
	}
	visited[h] = true
	tree, err := object.GetTree(s.repo.Storer, h)
	if err != nil {
		return incomplete(h, err)
	}
	for _, e := range tree.Entries {
		switch e.Mode {
		case filemode.Dir:
			if err := s.verifyTree(e.Hash, visited); err != nil {
				return err
			}
		case filemode.Submodule:
			// A gitlink names a commit of another repository.
		default:
			if visited[e.Hash] {
				continue
			}
			visited[e.Hash] = true
			if err := s.repo.Storer.HasEncodedObject(e.Hash); err != nil {
				return incomplete(e.Hash, err)
			}
		}
	}
	return nil
}

// incomplete maps a failed read during verification.
func incomplete(h plumbing.Hash, err error) error {
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return fmt.Errorf("object %s is missing: %w", h, ErrIncompleteHistory)
	}
	return fmt.Errorf("read object %s: %w", h, err)
}
