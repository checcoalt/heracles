package api

import (
	"context"
	"errors"

	"connectrpc.com/connect"
)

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
