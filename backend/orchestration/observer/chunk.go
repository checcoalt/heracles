package observer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ErrTruncated reports that the run's byte budget is spent: the stream stops
// being written, while the simulation goes on.
var ErrTruncated = errors.New("observer: run byte budget exhausted")

// chunkSeqFormat numbers a stream's chunk files, so they sort in write order.
const chunkSeqFormat = "%s-%06d%s"

// chunkWriter writes one append-only stream of a run as numbered chunk files
// (<dir>/<name>-000001<ext>, ...), each started with header and closed
// before it would grow past the run's chunk size. Records are written whole,
// so every chunk can be read on its own; a single record larger than the
// chunk size gets a chunk to itself.
type chunkWriter struct {
	run    *Run
	dir    string
	name   string
	ext    string
	header []byte

	mu   sync.Mutex
	file *os.File
	seq  int
	size int64
}

// newChunkWriter returns a writer for the stream name under the run's
// subdirectory dir (relative to the run), whose chunks end in ext and begin
// with header. Nothing touches the disk until the first record.
func (r *Run) newChunkWriter(dir, name, ext string, header []byte) *chunkWriter {
	return &chunkWriter{run: r, dir: filepath.Join(r.Dir, dir), name: name, ext: ext, header: header}
}

// write appends rec, rotating to a new chunk when it would not fit in the
// current one. It returns ErrTruncated once the run's budget is spent.
func (w *chunkWriter) write(rec []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Close a chunk the record would push past the chunk size
	if w.file != nil && w.size+int64(len(rec)) > w.run.limits.ChunkBytes {
		if err := w.closeLocked(); err != nil {
			return err
		}
	}
	need := int64(len(rec))
	if w.file == nil {
		need += int64(len(w.header))
	}
	if !w.run.Reserve(need) {
		return ErrTruncated
	}
	if w.file == nil {
		if err := w.openNextLocked(); err != nil {
			return err
		}
	}
	n, err := w.file.Write(rec)
	w.size += int64(n)
	if err != nil {
		return fmt.Errorf("observer: write %s: %w", w.name, err)
	}
	return nil
}

// openNextLocked creates the next free chunk file and writes its header. A
// stream reopened after an earlier writer (a node that was reset) continues the
// numbering instead of overwriting.
func (w *chunkWriter) openNextLocked() error {
	if err := os.MkdirAll(w.dir, dirPerm); err != nil {
		return fmt.Errorf("observer: create %s: %w", w.dir, err)
	}
	for {
		w.seq++
		path := filepath.Join(w.dir, fmt.Sprintf(chunkSeqFormat, w.name, w.seq, w.ext))
		// #nosec G304 -- path is built from the run directory and fixed stream names.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("observer: create chunk %s: %w", path, err)
		}
		w.file, w.size = f, 0
		if _, err := f.Write(w.header); err != nil {
			return fmt.Errorf("observer: write chunk header %s: %w", path, err)
		}
		w.size = int64(len(w.header))
		return nil
	}
}

// close closes the current chunk, if any.
func (w *chunkWriter) close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closeLocked()
}

// closeLocked closes the current chunk; the caller holds mu.
func (w *chunkWriter) closeLocked() error {
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return fmt.Errorf("observer: close chunk of %s: %w", w.name, err)
	}
	return nil
}
