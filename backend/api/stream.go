package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	heraclesv1 "heracles/proto/gen/heracles/v1"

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

// forwardLogs relays a node's log reader onto a Connect stream, one line at a
// time; a line longer than maxLine bytes, which a guest controls, is sent in
// maxLine pieces instead of ending the stream, and bytes that are not UTF-8,
// which a message cannot carry, are replaced. It always closes the reader,
// which stops the underlying follow. A client disconnect is reported as the
// context error, not Internal, so it is not mistaken for a fault.
func forwardLogs(ctx context.Context, rc io.ReadCloser, maxLine int, stream streamSender[heraclesv1.LogLine]) error {
	defer func() { _ = rc.Close() }()
	r := bufio.NewReaderSize(rc, maxLine)
	for {
		line, _, err := r.ReadLine()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return connect.NewError(connect.CodeInternal, err)
		}
		if err := stream.Send(&heraclesv1.LogLine{Text: strings.ToValidUTF8(string(line), "\uFFFD")}); err != nil {
			return err
		}
	}
}

// relay sends every event of events onto stream, converted by conv, until
// the channel closes (the source ended) or the client's context is
// cancelled.
func relay[E, P any](ctx context.Context, events <-chan E, stream streamSender[P], conv func(E) *P) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e, ok := <-events:
			if !ok {
				return nil
			}
			if err := stream.Send(conv(e)); err != nil {
				return err
			}
		}
	}
}

// errChunkRead marks a failure reading the source of a download, as
// opposed to a failure sending to the client.
var errChunkRead = errors.New("read download source")

// downloadError maps a failed download: a read failure through mapRead, a
// send failure (the client went away) as it is.
func downloadError(err error, mapRead func(error) *connect.Error) error {
	if errors.Is(err, errChunkRead) {
		return mapRead(err)
	}
	return err
}

// sendChunks sends rc through send in slices of size bytes, the last one
// shorter, none for an empty source; it always closes rc. A read failure wraps
// errChunkRead, a send failure is returned as it is.
func sendChunks(rc io.ReadCloser, size int, send func(chunk []byte) error) error {
	defer func() { _ = rc.Close() }()
	buf := make([]byte, size)
	for {
		// A pipe gives what one write put in it: read on until the slice is full
		var n int
		var readErr error
		for n < size && readErr == nil {
			var m int
			m, readErr = rc.Read(buf[n:])
			n += m
		}
		if n > 0 {
			if err := send(buf[:n]); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("%w: %w", errChunkRead, readErr)
		}
	}
}
