package observer

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"heracles/backend/domain/capture"
	"heracles/backend/domain/medium/canbus"
)

// alone reports whether the test runs in a process of its own, which limitFileSize needs:
// the test tool writes files too. Otherwise it runs the test in one, and reports how that
// went.
func alone(t *testing.T) bool {
	t.Helper()
	const mark = "HERACLES_TEST_ALONE"
	if os.Getenv(mark) != "" {
		return true
	}
	// #nosec G204 -- this very test binary.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$")
	cmd.Env = append(os.Environ(), mark+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	return false
}

// limitFileSize makes every write of the process past byte size of a file fail, after
// writing what fits, as a full disk does, until the returned function is called.
func limitFileSize(t *testing.T, size uint64) func() {
	t.Helper()
	signal.Ignore(syscall.SIGXFSZ)
	var before syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: size, Max: before.Max}); err != nil {
		t.Fatal(err)
	}
	lift := func() { _ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &before) }
	t.Cleanup(lift)
	return lift
}

// noteInto returns what a session gives the collectors to tell their losses through: it
// notes them in r.
func noteInto(t *testing.T, r *Run) func(string) {
	t.Helper()
	return func(msg string) { _ = r.Note(t.Context(), msg) }
}

// TestAStreamSurvivesAFullDisk checks a record the disk has no room for leaves the
// stream whole, is told in the run with the others lost, and does not end the stream.
func TestAStreamSurvivesAFullDisk(t *testing.T) {
	if !alone(t) {
		return
	}
	r := openTestRun(t, 1<<20)
	w := r.newChunkWriter("logs/plc", "plc", ".log", nil, noteInto(t, r))
	w.write([]byte("first\n"))
	lift := limitFileSize(t, 10)
	w.write([]byte("second\n"))
	w.write([]byte("third\n"))
	lift()
	w.write([]byte("fourth\n"))
	w.close()
	if err := r.Close(t.Context(), CloseDestroy, at); err != nil {
		t.Fatal(err)
	}

	if got := readChunk(t, filepath.Join(r.Dir, "logs", "plc", "plc-000001.log")); got != "first\nfourth\n" {
		t.Fatalf("stream = %q, want the two records that fit", got)
	}
	notes := mustReadRecord(t, r.Dir).Notes
	if len(notes) != 2 || !strings.Contains(notes[0], "logs/plc/plc: records are missing from ") || !strings.Contains(notes[0], "file too large") ||
		!strings.Contains(notes[1], "logs/plc/plc: 2 records are missing, from ") {
		t.Fatalf("notes = %q, want the loss told when it began and at the end", notes)
	}
}

// TestAChunkWithoutItsHeaderIsNotLeft checks a chunk whose header does not fit is
// removed, and its number used by the next.
func TestAChunkWithoutItsHeaderIsNotLeft(t *testing.T) {
	if !alone(t) {
		return
	}
	r := openTestRun(t, 1<<20)
	w := r.newChunkWriter("pcap/plc", "eth0", ".pcap", []byte("HEADER"), func(string) {})
	lift := limitFileSize(t, 3)
	w.write([]byte("lost"))
	if entries, err := os.ReadDir(filepath.Join(r.Dir, "pcap", "plc")); err != nil || len(entries) != 0 {
		t.Fatalf("chunks after a header that does not fit = %v, %v; want none", entries, err)
	}
	lift()
	w.write([]byte("kept"))
	w.close()
	if got := readChunk(t, filepath.Join(r.Dir, "pcap", "plc", "eth0-000001.pcap")); got != "HEADERkept" {
		t.Fatalf("chunk = %q", got)
	}
}

// TestCapturesGoOnAfterAFullDisk checks a capture and a CAN recording whose first
// records do not fit still record the ones after.
func TestCapturesGoOnAfterAFullDisk(t *testing.T) {
	if !alone(t) {
		return
	}
	r := openTestRun(t, 1<<20)
	m := &MediaRecorder{run: r, tell: noteInto(t, r), queue: make(chan mediaRecord, 4), done: make(chan struct{})}
	st := &stream{w: r.newChunkWriter("pcap/plc", "eth0", pcapExt, pcapHeader, noteInto(t, r))}
	c := NewCaptures(r, nil, noteInto(t, r))

	// The disk is full for the first frame alone
	lift := limitFileSize(t, 8)
	src := newFakeSource(capture.Packet{Data: []byte{1}, Timestamp: at, Length: 1}, capture.Packet{Data: []byte{2}, Timestamp: at, Length: 1})
	first := src.frames[1:]
	src.frames = src.frames[:1]
	done := make(chan struct{})
	go func() { defer close(done); c.record(capture.Target{Node: "plc", Iface: "eth0"}, src, st) }()
	waitDrained(t, src)
	_ = src.Close()
	<-done
	lift()
	again := newFakeSource(first...)
	done = make(chan struct{})
	go func() { defer close(done); c.record(capture.Target{Node: "plc", Iface: "eth0"}, again, st) }()
	waitDrained(t, again)
	_ = again.Close()
	<-done
	st.w.close()
	if n := countPackets(t, filepath.Join(r.Dir, pcapDir, "plc", "eth0-000001.pcap")); n != 1 {
		t.Fatalf("captured frames = %d, want the one after the disk had room", n)
	}

	m.CANFrame("bus", "a", at, [canbus.FrameSize]byte{})
	go m.write()
	m.Close()
	if n := countPackets(t, filepath.Join(r.Dir, canDir, "bus", "a-000001.pcap")); n != 1 {
		t.Fatalf("CAN frames = %d, want 1", n)
	}
}

// TestANoteOutlivesAFullDisk checks run.json keeps its last whole version when it cannot
// be rewritten, and the next rewrite carries what the failed one held.
func TestANoteOutlivesAFullDisk(t *testing.T) {
	if !alone(t) {
		return
	}
	r := openTestRun(t, 1<<20)
	before, err := os.ReadFile(filepath.Join(r.Dir, runFile))
	if err != nil {
		t.Fatal(err)
	}
	lift := limitFileSize(t, 20)
	if err := r.Note(t.Context(), "lost on a full disk"); err == nil {
		t.Fatal("a note was written on a full disk")
	}
	lift()
	after, err := os.ReadFile(filepath.Join(r.Dir, runFile))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("run.json after the failure = %q, %v; want it as it was", after, err)
	}
	if err := r.Close(t.Context(), CloseDestroy, at); err != nil {
		t.Fatal(err)
	}
	if got := mustReadRecord(t, r.Dir); len(got.Notes) != 1 || got.Closed == nil {
		t.Fatalf("closed record = %+v, want the note and the closing", got)
	}
}

// TestCollectFilesOnAFullDisk checks an entry that does not fit is left out whole, told
// in the error, and keeps no other entry out.
func TestCollectFilesOnAFullDisk(t *testing.T) {
	if !alone(t) {
		return
	}
	r := openTestRun(t, 1<<20)
	lift := limitFileSize(t, 10)
	err := r.CollectFiles(t.Context(), FilesDir("agent"), "/work", tarOf(t, [2]string{"work/", ""}, [2]string{"work/large", strings.Repeat("x", 64)}, [2]string{"work/small", "ok"}))
	lift()
	if err == nil || !strings.Contains(err.Error(), "1 of 3 entries not written") || !strings.Contains(err.Error(), "file too large") {
		t.Fatalf("CollectFiles = %v, want the entry that did not fit counted", err)
	}
	dir := filepath.Join(r.Dir, filesDir, "agent", "work")
	if _, err := os.Stat(filepath.Join(dir, "large")); !os.IsNotExist(err) {
		t.Fatalf("a file cut short was left in the run: %v", err)
	}
	if got := readChunk(t, filepath.Join(dir, "small")); got != "ok" {
		t.Fatalf("the entry after = %q", got)
	}
}

// TestAnOpenRunKeepsRoomForItsClosing checks a run holds space of its own while it is
// open, never part of its files, and gives it back before its closing is written: a disk
// that fills up during the teardown must not make the run look cut short by a crash.
func TestAnOpenRunKeepsRoomForItsClosing(t *testing.T) {
	scenarioDir := t.TempDir()
	r, err := Open(t.Context(), scenarioDir, "plant", nil, at, testChunk)
	if err != nil {
		t.Fatal(err)
	}
	spare, err := os.Stat(filepath.Join(r.Dir, spareFile))
	if err != nil || spare.Size() != spareBytes {
		t.Fatalf("spare of an open run = %v, %v", spare, err)
	}
	if files, err := ListFiles(t.Context(), scenarioDir, r.ID); err != nil || len(files) != 1 || files[0].Path != runFile {
		t.Fatalf("files of an open run = %v, %v; want run.json alone", files, err)
	}
	if err := r.Close(t.Context(), CloseDestroy, at); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, spareFile)); !os.IsNotExist(err) {
		t.Fatalf("spare of a closed run = %v, want it gone", err)
	}
}
