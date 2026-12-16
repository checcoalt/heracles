package observer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// openTestRun opens a run in a fresh scenario directory with limits.
func openTestRun(t *testing.T, limits Limits) *Run {
	t.Helper()
	r, err := Open(t.Context(), t.TempDir(), "plant", "r", nil, at, limits)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return r
}

// readChunk returns a chunk file's content.
func readChunk(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestChunkWriterRotates checks records go to numbered chunks, each starting
// with the header and never past the chunk size unless one record alone is
// larger.
func TestChunkWriterRotates(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 10, MaxRunBytes: 1 << 20})
	w := r.newChunkWriter("logs/plc", "plc", ".log", []byte("H\n"))
	for _, rec := range []string{"aaaa\n", "bb\n", "cccc\n", "dddddddddddd\n"} {
		if err := w.write([]byte(rec)); err != nil {
			t.Fatalf("write %q: %v", rec, err)
		}
	}
	if err := w.close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	dir := filepath.Join(r.Dir, "logs", "plc")
	want := map[string]string{
		"plc-000001.log": "H\naaaa\nbb\n",
		"plc-000002.log": "H\ncccc\n",
		"plc-000003.log": "H\ndddddddddddd\n",
	}
	for name, content := range want {
		if got := readChunk(t, filepath.Join(dir, name)); got != content {
			t.Fatalf("%s = %q, want %q", name, got, content)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != len(want) {
		t.Fatalf("%d chunks, want %d", len(entries), len(want))
	}
}

// TestChunkWriterContinuesNumbering checks a second writer on the same
// stream starts after the chunks already there instead of overwriting them.
func TestChunkWriterContinuesNumbering(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 100, MaxRunBytes: 1 << 20})
	for i := range 2 {
		w := r.newChunkWriter("pcap/plc", "eth0", ".pcap", nil)
		if err := w.write([]byte{byte('a' + i)}); err != nil {
			t.Fatal(err)
		}
		_ = w.close()
	}
	dir := filepath.Join(r.Dir, "pcap", "plc")
	if a, b := readChunk(t, filepath.Join(dir, "eth0-000001.pcap")), readChunk(t, filepath.Join(dir, "eth0-000002.pcap")); a != "a" || b != "b" {
		t.Fatalf("chunks = %q, %q", a, b)
	}
}

// TestChunkWriterTruncatesRun checks the run's budget, header included, stops
// a stream with ErrTruncated and marks the run truncated, which Close keeps.
func TestChunkWriterTruncatesRun(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 100, MaxRunBytes: 6})
	w := r.newChunkWriter("x", "s", ".log", []byte("H"))
	if err := w.write([]byte("abcd")); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := w.write([]byte("efgh")); !errors.Is(err, ErrTruncated) {
		t.Fatalf("second write = %v, want ErrTruncated", err)
	}
	if err := w.write([]byte("i")); !errors.Is(err, ErrTruncated) {
		t.Fatalf("write after truncation = %v, want ErrTruncated", err)
	}
	if !mustReadRecord(t, r.Dir).Truncated {
		t.Fatal("run.json not marked truncated")
	}
	if err := r.Close(t.Context(), CloseDestroy, at); err != nil {
		t.Fatal(err)
	}
	if got := mustReadRecord(t, r.Dir); !got.Truncated || got.Closed == nil {
		t.Fatalf("closed record = %+v, want truncated and closed", got)
	}
	_ = w.close()
}

// TestChunkWriterErrors checks a stream directory that cannot be created and
// a closed file are reported.
func TestChunkWriterErrors(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 100, MaxRunBytes: 1 << 20})
	// A regular file where the stream directory belongs
	if err := os.WriteFile(filepath.Join(r.Dir, "blocked"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.newChunkWriter("blocked", "s", ".log", nil).write([]byte("x")); err == nil {
		t.Fatal("write succeeded under a regular file")
	}

	// A chunk file closed under the writer fails the next write
	w := r.newChunkWriter("ok", "s", ".log", nil)
	if err := w.write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	_ = w.file.Close()
	if err := w.write([]byte("y")); err == nil {
		t.Fatal("write succeeded on a closed chunk")
	}
	if err := w.close(); err == nil {
		t.Fatal("close of an already closed chunk reported no error")
	}
	if err := w.close(); err != nil {
		t.Fatalf("close with no chunk = %v", err)
	}
}
