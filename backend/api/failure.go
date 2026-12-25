package api

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// refusals maps the sentinels of one service to their Connect code and wire
// reason.
type refusals[R any] []struct {
	err    error
	code   connect.Code
	reason R
}

// find returns the code and reason of the sentinel err wraps; false when it
// wraps none, with the zero reason, UNSPECIFIED.
func (rs refusals[R]) find(err error) (code connect.Code, reason R, ok bool) {
	for _, r := range rs {
		if errors.Is(err, r.err) {
			return r.code, r.reason, true
		}
	}
	return 0, reason, false
}

// detailedError returns err as a Connect error of code carrying detail.
func detailedError(code connect.Code, err error, detail proto.Message) *connect.Error {
	cerr := connect.NewError(code, err)
	if d, detailErr := connect.NewErrorDetail(detail); detailErr == nil {
		cerr.AddDetail(d)
	}
	return cerr
}

// commonError maps an error no service names: the request's own end, a
// missing scenario NotFound, or Internal.
func commonError(err error) *connect.Error {
	if cerr := contextError(err); cerr != nil {
		return cerr
	}
	if errors.Is(err, fs.ErrNotExist) {
		return connect.NewError(connect.CodeNotFound, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// wholeSeconds is d in seconds, rounded up, so a client told to wait that
// long never comes back early.
func wholeSeconds(d time.Duration) int64 {
	return int64((d + time.Second - 1) / time.Second)
}

// contextError maps the request's own cancellation or deadline to its
// Connect code, or returns nil for any other error.
func contextError(err error) *connect.Error {
	switch {
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, err)
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, err)
	}
	return nil
}
