package observer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openTestRun opens a run in a fresh scenario directory whose chunks hold chunkBytes.
func openTestRun(t *testing.T, chunkBytes int64) *Run {
	t.Helper()
	r, err := Open(t.Context(), t.TempDir(), "plant", nil, at, chunkBytes)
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
	r := openTestRun(t, 10)
	w := r.newChunkWriter("logs/plc", "plc", ".log", []byte("H\n"), func(m string) { t.Errorf("told %q", m) })
	for _, rec := range []string{"aaaa\n", "bb\n", "cccc\n", "dddddddddddd\n"} {
		w.write([]byte(rec))
	}
	w.close()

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
	r := openTestRun(t, 100)
	for i := range 2 {
		w := r.newChunkWriter("pcap/plc", "eth0", ".pcap", nil, func(m string) { t.Errorf("told %q", m) })
		w.write([]byte{byte('a' + i)})
		w.close()
	}
	dir := filepath.Join(r.Dir, "pcap", "plc")
	if a, b := readChunk(t, filepath.Join(dir, "eth0-000001.pcap")), readChunk(t, filepath.Join(dir, "eth0-000002.pcap")); a != "a" || b != "b" {
		t.Fatalf("chunks = %q, %q", a, b)
	}
}

// TestChunkWriterTellsWhatItCannotWrite checks a stream directory that cannot be created
// and a chunk that fails under the writer are told, and the next chunk goes on.
func TestChunkWriterTellsWhatItCannotWrite(t *testing.T) {
	r := openTestRun(t, 100)
	var told []string
	tell := func(m string) { told = append(told, m) }
	// A regular file where the stream directory belongs
	if err := os.WriteFile(filepath.Join(r.Dir, "blocked"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	blocked := r.newChunkWriter("blocked", "s", ".log", nil, tell)
	blocked.write([]byte("x"))
	blocked.write([]byte("x"))
	if len(told) != 1 || !strings.Contains(told[0], "blocked/s: records are missing from ") {
		t.Fatalf("told %q, want the start of the loss once", told)
	}
	blocked.close()
	if len(told) != 2 || !strings.Contains(told[1], "blocked/s: 2 records are missing") {
		t.Fatalf("told %q, want the count at the close", told)
	}

	// A chunk file closed under the writer cannot even be cut back
	w := r.newChunkWriter("ok", "s", ".log", nil, tell)
	w.write([]byte("x"))
	_ = w.file.Close()
	w.write([]byte("y"))
	w.write([]byte("z"))
	_ = w.file.Close()
	told = nil
	w.close()
	if got := readChunk(t, filepath.Join(r.Dir, "ok", "s-000002.log")); got != "z" {
		t.Fatalf("next chunk = %q", got)
	}
	if len(told) != 2 || !strings.Contains(told[0], "the end may be missing") {
		t.Fatalf("told %q, want the failed close and the loss", told)
	}
}
