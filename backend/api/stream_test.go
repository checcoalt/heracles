package api

import (
	"errors"
	"fmt"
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
		err := sendChunks(io.NopCloser(iotest.OneByteReader(strings.NewReader(body))), 3, false, asDataLoss, func(c []byte) error {
			got.WriteString(string(c) + "|")
			return nil
		})
		if err != nil || got.String() != want {
			t.Fatalf("chunks of %q = %q, %v; want %q", body, got.String(), err, want)
		}
	}
}

// TestSendChunksSendsWhatIsThere checks a chunk leaves as soon as it holds
// something when the source is live.
func TestSendChunksSendsWhatIsThere(t *testing.T) {
	var got []string
	err := sendChunks(io.NopCloser(iotest.OneByteReader(strings.NewReader("abc"))), 3, true, asDataLoss, func(c []byte) error {
		got = append(got, string(c))
		return nil
	})
	if err != nil || strings.Join(got, "|") != "a|b|c" {
		t.Fatalf("chunks = %q, %v; want one per read", got, err)
	}
}

// TestSendChunksMapsOnlyReadFailures checks a failure to read goes through the
// handler's mapper, one that cuts the source short included, while one to send comes
// back untouched.
func TestSendChunksMapsOnlyReadFailures(t *testing.T) {
	for _, broken := range []error{errors.New("disk"), io.ErrUnexpectedEOF, fmt.Errorf("a file cut short: %w", io.EOF)} {
		err := sendChunks(io.NopCloser(&errReader{err: broken}), 3, false, asDataLoss, func([]byte) error { return nil })
		if !errors.Is(err, broken) || connect.CodeOf(err) != connect.CodeDataLoss {
			t.Fatalf("read failure = %v (%v), want it mapped", err, connect.CodeOf(err))
		}
	}
	gone := errors.New("client gone")
	err := sendChunks(io.NopCloser(strings.NewReader("abc")), 3, false, asDataLoss, func([]byte) error { return gone })
	if err != gone { //nolint:errorlint // the very error must come back
		t.Fatalf("send failure = %v, want it unchanged", err)
	}
}

// asDataLoss maps every read failure to one code.
func asDataLoss(err error) *connect.Error { return connect.NewError(connect.CodeDataLoss, err) }
