package api

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"heracles/backend/orchestration"
	"heracles/backend/orchestration/management"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// refusals maps the sentinels of one service to their Connect code and, for a
// refusal answered with a detail, its wire reason.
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

// serviceError maps a service's error to its Connect error by sentinel, so
// the mapping survives rewording: a source conflict, a version-control refusal
// and an unreachable dependency with their details, then the code sentinels
// gives, then commonError's.
func serviceError(err error, sentinels refusals[struct{}]) *connect.Error {
	for _, detailed := range []func(error) *connect.Error{sourceConflictError, versionControlError, dependencyError} {
		if cerr := detailed(err); cerr != nil {
			return cerr
		}
	}
	if code, _, ok := sentinels.find(err); ok {
		return connect.NewError(code, err)
	}
	return commonError(err)
}

// commonErrors maps the sentinels every service shares to their Connect code: a
// taken scenario id, a source that is not valid, a missing scenario.
var commonErrors = refusals[struct{}]{
	{err: management.ErrScenarioExists, code: connect.CodeAlreadyExists},
	{err: orchestration.ErrInvalidSource, code: connect.CodeFailedPrecondition},
	{err: fs.ErrNotExist, code: connect.CodeNotFound},
}

// commonError maps an error no service names: the request's own end, one of
// commonErrors, or Internal.
func commonError(err error) *connect.Error {
	if cerr := contextError(err); cerr != nil {
		return cerr
	}
	if code, _, ok := commonErrors.find(err); ok {
		return connect.NewError(code, err)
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
