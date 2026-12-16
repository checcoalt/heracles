package storage

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"heracles/backend/logging"
)

// Duplicate makes the new scenario id, named name, from snapshot s of
// another scenario's source, atomically through a staging directory. The
// copy holds what an export without secrets publishes (the descriptor and
// node types sealed, no stored value), except the shared node types the
// snapshot inlined, which it goes on referencing. It gets a fresh instance
// identity and nothing of the source's local metadata: no secrets, no
// repository link, no history. It returns ErrExists when id is taken; the
// caller removes the snapshot.
func (r *Repository) Duplicate(ctx context.Context, s *Snapshot, id, name string) error {
	logging.Trace(ctx, nil, "duplicate scenario", "scenario_id", id, "source", s.id)
	if err := r.CheckImportTarget(ctx, id); err != nil {
		return err
	}
	from, err := r.Dir(s.id)
	if err != nil {
		return err
	}
	published, err := r.publishedFiles(ctx, s.SrcDir(), from, s.id, false)
	if err != nil {
		return fmt.Errorf("duplicate scenario %q: %w", s.id, err)
	}
	st, err := r.newStaging(createStagingPrefix, id)
	if err != nil {
		return fmt.Errorf("prepare scenario %q: %w", id, err)
	}
	defer st.discard()
	tmp := st.path
	if err := s.copyTo(filepath.Join(tmp, srcRel), published); err != nil {
		return fmt.Errorf("duplicate scenario %q: %w", s.id, err)
	}

	// Give the copy its own id and name, and validate it as a load reads it.
	d, err := readDescriptor(tmp, id)
	if err != nil {
		return err
	}
	d.Rename(id, name)
	if _, err := d.Resolve(r.typeLoader(tmp)); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	// #nosec G306 -- a scenario's source is non-secret and kept world-readable.
	if err := os.WriteFile(filepath.Join(tmp, descriptorRel), out, filePerm); err != nil {
		return fmt.Errorf("write scenario %q: %w", id, err)
	}
	if _, err := writeInstance(tmp, false); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	if err := r.sealDir(ctx, tmp, id); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	return st.publish(ctx, r, id)
}

// copyTo reproduces the snapshot's source tree under dst, which must not
// exist, leaving out what the snapshot inlined. A file in published is
// written with those bytes instead of its own. Every file must still have
// the fingerprint the snapshot verified (ErrSourceUnstable), and a symlink
// must resolve inside src/, as an export requires.
func (s *Snapshot) copyTo(dst string, published map[string][]byte) error {
	srcDir := s.SrcDir()
	return filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		target := filepath.Join(dst, rel)
		switch {
		case s.inlined[key] && d.IsDir():
			return fs.SkipDir
		case s.inlined[key]:
			return nil
		case d.IsDir():
			return os.Mkdir(target, dirPerm)
		case d.Type()&fs.ModeSymlink != 0:
			return s.copyLink(p, key, target)
		}
		stamp, ok := s.files[key]
		if !ok {
			return fmt.Errorf("%s: %w", key, ErrSourceUnstable)
		}
		data, sealed := published[key]
		if !sealed {
			_, err := copyVerified(p, target, stamp)
			return wrapPath(key, err)
		}
		// #nosec G306 G703 -- target is a snapshot path rebased under the staging directory, and a scenario's source is non-secret and kept world-readable.
		return os.WriteFile(target, data, filePerm)
	})
}

// copyLink reproduces the snapshot symlink at p, keyed key, as target, with
// the link target the snapshot recorded.
func (s *Snapshot) copyLink(p, key, target string) error {
	linkname, err := os.Readlink(p)
	if err != nil {
		return err
	}
	if want, ok := s.links[key]; !ok || linkname != want {
		return fmt.Errorf("%s: %w", key, ErrSourceUnstable)
	}
	if err := symlinkInsideSrc(srcRel+"/"+key, linkname); err != nil {
		return err
	}
	return os.Symlink(linkname, target)
}

// wrapPath prefixes a non-nil err with the source path it concerns.
func wrapPath(key string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}
