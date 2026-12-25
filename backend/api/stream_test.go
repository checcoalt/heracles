package api

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"connectrpc.com/connect"
)

// TestSendChunksSlicesTheSource checks the source arrives in size-byte slices,
// and an empty one in none.
func TestSendChunksSlicesTheSource(t *testing.T) {
	for body, want := range map[string]string{"abcdefg": "abc|def|g|", "abcdef": "abc|def|", "": ""} {
		var got strings.Builder
		// A source that gives its bytes one at a time, as a pipe gives small writes.
		err := sendChunks(io.NopCloser(iotest.OneByteReader(strings.NewReader(body))), 3, func(c []byte) error {
			got.WriteString(string(c) + "|")
			return nil
		})
		if err != nil || got.String() != want {
			t.Fatalf("chunks of %q = %q, %v; want %q", body, got.String(), err, want)
		}
	}
}

// TestSendChunksSeparatesReadAndSendFailures checks a read failure wraps
// errChunkRead and a send failure comes back untouched.
func TestSendChunksSeparatesReadAndSendFailures(t *testing.T) {
	boom := errors.New("disk")
	err := sendChunks(io.NopCloser(&errReader{err: boom}), 3, func([]byte) error { return nil })
	if !errors.Is(err, errChunkRead) || !errors.Is(err, boom) {
		t.Fatalf("read failure = %v", err)
	}
	gone := errors.New("client gone")
	err = sendChunks(io.NopCloser(strings.NewReader("abc")), 3, func([]byte) error { return gone })
	if !errors.Is(err, gone) || errors.Is(err, errChunkRead) {
		t.Fatalf("send failure = %v", err)
	}
}

// TestDownloadErrorMapsOnlyReadFailures checks a read failure goes through
// the handler's mapper while a send failure is returned as it is.
func TestDownloadErrorMapsOnlyReadFailures(t *testing.T) {
	mapRead := func(err error) *connect.Error { return connect.NewError(connect.CodeDataLoss, err) }
	gone := errors.New("client gone")
	if err := downloadError(gone, mapRead); !errors.Is(err, gone) || connect.CodeOf(err) != connect.CodeUnknown {
		t.Fatalf("send failure = %v (%v), want it unchanged", err, connect.CodeOf(err))
	}
	readErr := errors.Join(errChunkRead, errors.New("disk"))
	if err := downloadError(readErr, mapRead); connect.CodeOf(err) != connect.CodeDataLoss {
		t.Fatalf("read failure code = %v, want data_loss", connect.CodeOf(err))
	}
}
