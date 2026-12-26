package api

import (
	"context"
	"io"

	"connectrpc.com/connect"
)

// streamSender is the one-message-send subset of connect.ServerStream the relay
// loops below use. Depending on it rather than the concrete stream lets the
// loops be unit-tested with a fake that can fail a send or count messages,
// without standing up a live Connect stream; *connect.ServerStream[T] satisfies
// it directly.
type streamSender[T any] interface {
	Send(*T) error
}

// relay sends every event of events onto stream, converted by conv, until
// the channel closes, because the source ended, or ctx does, which closes the
// channel too and is then the error.
func relay[E, P any](ctx context.Context, events <-chan E, stream streamSender[P], conv func(E) *P) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e, ok := <-events:
			if !ok {
				return ctx.Err()
			}
			if err := stream.Send(conv(e)); err != nil {
				return err
			}
		}
	}
}

// sendChunks sends rc through send in slices of size bytes, the last one shorter, none
// for an empty source; it always closes rc. The slices of a live source are what each
// read gives, so nothing waits for a slice to fill. A failure to read is returned as mapRead maps
// it, one to send (the client went away) as it is.
func sendChunks(rc io.ReadCloser, size int, live bool, mapRead func(error) *connect.Error, send func(chunk []byte) error) error {
	defer func() { _ = rc.Close() }()
	buf := make([]byte, size)
	for {
		// A pipe gives what one write put in it, so a read may be short
		var n int
		var readErr error
		for full := false; !full && readErr == nil; full = live || n == size {
			var m int
			m, readErr = rc.Read(buf[n:])
			n += m
		}
		if n > 0 {
			if err := send(buf[:n]); err != nil {
				return err
			}
		}
		// A failure that wraps an EOF, such as a source cut short, is not the end
		if readErr == io.EOF { //nolint:errorlint // see above; an io.Reader ends with io.EOF itself
			return nil
		}
		if readErr != nil {
			return mapRead(readErr)
		}
	}
}
