package observer

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"
)

// chunkSeqFormat numbers a stream's chunk files, so they sort in write order.
const chunkSeqFormat = "%s-%06d%s"

// chunkWriter writes one append-only stream of a run as numbered chunk files
// (<dir>/<name>-000001<ext>, ...), each started with header and closed
// before it would grow past the run's chunk size. Records are written whole,
// so every chunk can be read on its own; a single record larger than the
// chunk size gets a chunk to itself. A record that cannot be written, on a full disk,
// is missing and told; the stream goes on with the next.
type chunkWriter struct {
	run *Run
	// stream is the stream's path in the run, without the chunk number.
	stream string
	ext    string
	header []byte
	tell   func(string)

	mu   sync.Mutex
	file *os.File
	seq  int
	size int64
	// lost counts the missing records, the first at lostFrom and the last at lostTo.
	lost             int
	lostFrom, lostTo time.Time
}

// newChunkWriter returns a writer for the stream name under the run's
// subdirectory dir (relative to the run), whose chunks end in ext and begin
// with header; tell reports the records it could not write, when the first is lost
// and at the close. Nothing touches the disk until the first record.
func (r *Run) newChunkWriter(dir, name, ext string, header []byte, tell func(string)) *chunkWriter {
	return &chunkWriter{run: r, stream: path.Join(dir, name), ext: ext, header: header, tell: tell}
}

// write appends rec, or counts it as missing.
func (w *chunkWriter) write(rec []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.appendLocked(rec); err != nil {
		w.missLocked(err)
	}
}

// miss counts as missing, because of err, a record there was nothing to write of.
func (w *chunkWriter) miss(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.missLocked(err)
}

// missLocked counts a record as missing because of err; the caller holds mu.
func (w *chunkWriter) missLocked(err error) {
	w.lost++
	w.lostTo = time.Now().UTC()
	if w.lost == 1 {
		w.lostFrom = w.lostTo
		w.tell(fmt.Sprintf("%s: records are missing from %s on: %v", w.stream, w.lostFrom.Format(time.RFC3339), err))
	}
}

// appendLocked writes rec whole at the end of the stream, in a new chunk when it would
// not fit in the current one. After a failure the chunk ends with the record before.
// The caller holds mu.
func (w *chunkWriter) appendLocked(rec []byte) error {
	// Close a chunk the record would push past the chunk size
	if w.file != nil && w.size+int64(len(rec)) > w.run.chunkBytes {
		if err := w.closeLocked(); err != nil {
			return err
		}
	}
	if w.file == nil {
		if err := w.openNextLocked(); err != nil {
			return err
		}
	}
	if _, err := w.file.Write(rec); err != nil {
		// A chunk that cannot be cut back is left as it is, and the next one started
		if w.file.Truncate(w.size) != nil {
			_ = w.closeLocked()
		}
		return fmt.Errorf("write: %w", err)
	}
	w.size += int64(len(rec))
	return nil
}

// openNextLocked creates the next free chunk file and writes its header. A
// stream reopened after an earlier writer (a node that was reset) continues the
// numbering instead of overwriting.
func (w *chunkWriter) openNextLocked() error {
	base := filepath.Join(w.run.Dir, filepath.FromSlash(w.stream))
	if err := os.MkdirAll(filepath.Dir(base), dirPerm); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	for {
		name := fmt.Sprintf(chunkSeqFormat, base, w.seq+1, w.ext)
		// #nosec G304 -- name is built from the run directory and fixed stream names.
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
		if errors.Is(err, os.ErrExist) {
			w.seq++
			continue
		}
		if err != nil {
			return fmt.Errorf("create chunk: %w", err)
		}
		if _, err := f.Write(w.header); err != nil {
			return errors.Join(fmt.Errorf("write chunk header: %w", err), f.Close(), os.Remove(name))
		}
		w.file, w.size = f, int64(len(w.header))
		w.seq++
		return nil
	}
}

// close closes the current chunk, if any, and tells how many records are missing.
func (w *chunkWriter) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.closeLocked(); err != nil {
		w.tell(fmt.Sprintf("%s: the end may be missing: %v", w.stream, err))
	}
	if w.lost > 0 {
		w.tell(fmt.Sprintf("%s: %d records are missing, from %s to %s", w.stream, w.lost, w.lostFrom.Format(time.RFC3339), w.lostTo.Format(time.RFC3339)))
		w.lost = 0
	}
}

// closeLocked closes the current chunk; the caller holds mu.
func (w *chunkWriter) closeLocked() error {
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
