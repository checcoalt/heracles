package api

import (
	"errors"
	"io"
	"strings"
	"testing"

	"connectrpc.com/connect"
)

// TestSendChunksSlicesTheSource checks the source arrives in size-byte
// slices, first flagged once.
func TestSendChunksSlicesTheSource(t *testing.T) {
	var chunks []string
	var firsts int
	err := sendChunks(io.NopCloser(strings.NewReader("abcdefg")), 3, func(c []byte, first bool) error {
		chunks = append(chunks, string(c))
		if first {
			firsts++
		}
		return nil
	})
	if err != nil || strings.Join(chunks, "|") != "abc|def|g" || firsts != 1 {
		t.Fatalf("chunks = %q, firsts %d, err %v", chunks, firsts, err)
	}
}

// TestSendChunksSendsOneFrameForAnEmptySource checks an empty file still
// gets the frame that carries its metadata.
func TestSendChunksSendsOneFrameForAnEmptySource(t *testing.T) {
	frames := 0
	if err := sendChunks(io.NopCloser(strings.NewReader("")), 3, func(c []byte, first bool) error {
		if !first || len(c) != 0 {
			t.Fatalf("frame = %q first %v", c, first)
		}
		frames++
		return nil
	}); err != nil || frames != 1 {
		t.Fatalf("frames = %d, err %v", frames, err)
	}
}

// TestSendChunksSeparatesReadAndSendFailures checks a read failure wraps
// errChunkRead and a send failure comes back untouched.
func TestSendChunksSeparatesReadAndSendFailures(t *testing.T) {
	boom := errors.New("disk")
	err := sendChunks(io.NopCloser(&errReader{err: boom}), 3, func([]byte, bool) error { return nil })
	if !errors.Is(err, errChunkRead) || !errors.Is(err, boom) {
		t.Fatalf("read failure = %v", err)
	}
	gone := errors.New("client gone")
	err = sendChunks(io.NopCloser(strings.NewReader("abc")), 3, func([]byte, bool) error { return gone })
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
