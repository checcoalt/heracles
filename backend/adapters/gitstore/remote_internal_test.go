package gitstore

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/revlist"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
)

// TestScanPackRefusesOversizedDeltaTargets refuses a delta that rebuilds an
// object over the limit.
func TestScanPackRefusesOversizedDeltaTargets(t *testing.T) {
	// A pack with one REF-delta object whose delta header rebuilds 1 GiB:
	// refused without inflating anything else.
	var pack bytes.Buffer
	pack.WriteString("PACK")
	_ = binary.Write(&pack, binary.BigEndian, uint32(2))
	_ = binary.Write(&pack, binary.BigEndian, uint32(1))
	delta := []byte{0x05}                               // source size 5
	delta = append(delta, 0x80, 0x80, 0x80, 0x80, 0x04) // target size 1 GiB
	pack.WriteByte(byte(7<<4) | byte(len(delta)&0x0f))  // REF delta, its size
	pack.Write(bytes.Repeat([]byte{0xab}, 20))          // base reference
	zw := zlib.NewWriter(&pack)
	_, _ = zw.Write(delta)
	_ = zw.Close()
	pack.Write(bytes.Repeat([]byte{0}, 20))
	if _, _, err := scanPack(&pack, TransferLimits{MaxObjects: 10, MaxObjectBytes: 1 << 20}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("scanPack = %v, want ErrLimitExceeded", err)
	}
	if _, err := deltaTargetSize([]byte{0x80}); err == nil {
		t.Fatal("deltaTargetSize accepted a truncated varint")
	}
}

// TestScanPackRefusesDeltasWhoseOwnDataIsOversized refuses delta data over
// the limit before inflating it.
func TestScanPackRefusesDeltasWhoseOwnDataIsOversized(t *testing.T) {
	// A REF delta that claims to rebuild five bytes but declares 2 MiB of
	// delta data: its own size is refused before any of it is inflated.
	var pack bytes.Buffer
	pack.WriteString("PACK")
	_ = binary.Write(&pack, binary.BigEndian, uint32(2))
	_ = binary.Write(&pack, binary.BigEndian, uint32(1))
	size := uint64(2 << 20)
	pack.WriteByte(byte(7<<4) | byte(size&0x0f) | 0x80)
	for size >>= 4; size > 0; size >>= 7 {
		b := byte(size & 0x7f)
		if size > 0x7f {
			b |= 0x80
		}
		pack.WriteByte(b)
	}
	pack.Write(bytes.Repeat([]byte{0xab}, 20))
	if _, _, err := scanPack(&pack, TransferLimits{MaxObjects: 10, MaxObjectBytes: 1 << 20}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("scanPack = %v, want ErrLimitExceeded", err)
	}
}

// TestDefiniteRefusalSeparatesRefusalsFromUncertainty treats only 4xx as
// certain refusals.
func TestDefiniteRefusalSeparatesRefusalsFromUncertainty(t *testing.T) {
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://example.invalid/r.git/git-receive-pack", http.NoBody)
	for code, want := range map[int]bool{http.StatusForbidden: true, http.StatusUnprocessableEntity: true, http.StatusInternalServerError: false, http.StatusBadGateway: false} {
		herr := &githttp.Err{Response: &http.Response{StatusCode: code, Request: req}}
		if got := definiteRefusal(peel(plumbing.NewUnexpectedError(herr))); got != want {
			t.Fatalf("definiteRefusal(HTTP %d) = %v, want %v", code, got, want)
		}
	}
	if definiteRefusal(errors.New("connection reset")) {
		t.Fatal("definiteRefusal accepted a transport failure")
	}
	if got := printable("ok\x07 \x00x", 512); got != "ok   x" {
		t.Fatalf("printable = %q", got)
	}
	if got := printable("protected branch hook declined", 9); got != "protected" {
		t.Fatalf("printable cut at 9 = %q", got)
	}
}

// TestARemoteNeverFallsBackToADefaultTransport refuses a client without a
// transport of its own.
func TestARemoteNeverFallsBackToADefaultTransport(t *testing.T) {
	var reached atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	for _, client := range []*http.Client{nil, {}} {
		r := NewRemote(client, srv.URL+"/o/r.git", "t")
		if _, err := r.Branches(context.Background(), TransferLimits{MaxBytes: 1 << 20}); err == nil {
			t.Fatal("a remote without a transport of its own was usable")
		}
	}
	if n := reached.Load(); n != 0 {
		t.Fatalf("%d requests went out through a default transport", n)
	}
}

// TestReceivePackDropsTrailingBytes keeps bytes sent after the checksum out
// of the stored packfile.
func TestReceivePackDropsTrailingBytes(t *testing.T) {
	s := newStore(t)
	c := commitFiles(t, s, "", "", map[string]string{"a": "1", "b/c": "2"})
	hashes, err := revlist.Objects(s.repo.Storer, []plumbing.Hash{plumbing.NewHash(c)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pack bytes.Buffer
	if _, err := packfile.NewEncoder(&pack, s.repo.Storer, false).Encode(hashes, 10); err != nil {
		t.Fatal(err)
	}
	want := int64(pack.Len())
	stream := io.MultiReader(bytes.NewReader(pack.Bytes()), bytes.NewReader(bytes.Repeat([]byte("junk"), 4096)))
	dest := filepath.Join(t.TempDir(), "in.pack")
	n, err := receivePack(stream, dest, TransferLimits{MaxObjects: 100, MaxObjectBytes: 1 << 20})
	if err != nil || n != int64(len(hashes)) {
		t.Fatalf("receivePack = %d, %v", n, err)
	}
	info, err := os.Stat(dest)
	if err != nil || info.Size() != want {
		t.Fatalf("stored pack is %v bytes (%v), want %d", info.Size(), err, want)
	}
	if err := s.InstallPack(dest); err != nil {
		t.Fatalf("InstallPack: %v", err)
	}
}

// TestFailMapsEveryAnswer maps HTTP statuses, cancellation and timeouts onto
// the remote sentinels.
func TestFailMapsEveryAnswer(t *testing.T) {
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.invalid/r.git/info/refs", http.NoBody)
	herr := func(code int) error {
		return &githttp.Err{Response: &http.Response{StatusCode: code, Request: req}}
	}
	op := &operation{budget: &byteBudget{max: 1}}
	ctx := context.Background()
	for name, c := range map[string]struct {
		err  error
		want error
	}{
		"redirect":    {herr(http.StatusMovedPermanently), ErrRemoteMoved},
		"rate limit":  {herr(http.StatusTooManyRequests), ErrRemoteUnavailable},
		"server":      {herr(http.StatusBadGateway), ErrRemoteUnavailable},
		"other 4xx":   {herr(http.StatusTeapot), ErrRemoteProtocol},
		"permanent":   {plumbing.NewPermanentError(herr(http.StatusServiceUnavailable)), ErrRemoteUnavailable},
		"timeout":     {timeoutError{}, ErrRemoteUnavailable},
		"incomplete":  {ErrIncompleteHistory, ErrIncompleteHistory},
		"connection":  {errors.New("dial tcp: refused"), ErrRemoteUnavailable},
		"over budget": {ErrLimitExceeded, ErrLimitExceeded},
	} {
		if got := op.fail(ctx, c.err); !errors.Is(got, c.want) {
			t.Fatalf("%s: fail = %v, want %v", name, got, c.want)
		}
	}
	if got := op.fail(ctx, timeoutError{}); got.Error() != ErrRemoteUnavailable.Error()+": request timed out" {
		t.Fatalf("timeout = %q", got)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got := op.fail(cancelled, errors.New("x")); !errors.Is(got, context.Canceled) {
		t.Fatalf("cancelled = %v", got)
	}
}

// timeoutError is a net.Error that timed out.
type timeoutError struct{}

// Error implements error.
func (timeoutError) Error() string { return "i/o timeout" }

// Timeout reports a timeout.
func (timeoutError) Timeout() bool { return true }
