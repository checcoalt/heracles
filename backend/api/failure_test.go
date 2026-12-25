package api

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"heracles/backend/orchestration"

	"connectrpc.com/connect"
)

// TestInternalErrorKeepsCancelAndDeadlineApart checks a client hang-up is
// Canceled, a deadline DeadlineExceeded, and anything else Internal, a missing
// host file included, also when wrapped.
func TestInternalErrorKeepsCancelAndDeadlineApart(t *testing.T) {
	if got := internalError(fmt.Errorf("op: %w", context.Canceled)); got.Code() != connect.CodeCanceled {
		t.Fatalf("canceled = %v, want Canceled", got)
	}
	if got := internalError(context.DeadlineExceeded); got.Code() != connect.CodeDeadlineExceeded {
		t.Fatalf("deadline = %v, want DeadlineExceeded", got)
	}
	if got := internalError(fmt.Errorf("open /proc/stat: %w", fs.ErrNotExist)); got.Code() != connect.CodeInternal {
		t.Fatalf("other = %v, want Internal", got)
	}
}

// TestHandlersMapCancellationToCanceled checks every handler's error mapper
// reports a client hang-up as Canceled rather than a timeout.
func TestHandlersMapCancellationToCanceled(t *testing.T) {
	err := fmt.Errorf("op: %w", context.Canceled)
	for name, cerr := range map[string]*connect.Error{
		"control":    mapControlError(err),
		"management": mapManagementError(err),
		"vcs":        mapVCSError(err),
		"editing":    mapEditingError(err),
	} {
		if cerr.Code() != connect.CodeCanceled {
			t.Errorf("%s = %v, want Canceled", name, cerr.Code())
		}
	}
}

// TestHandlersMapAMissingScenarioToNotFound checks every handler's error
// mapper answers a scenario that does not exist with NotFound and the path it
// was looked for at.
func TestHandlersMapAMissingScenarioToNotFound(t *testing.T) {
	err := fmt.Errorf("scenario %q: %w", "ghost", &fs.PathError{Op: "open", Path: "/srv/scenarios/ghost", Err: fs.ErrNotExist})
	for name, cerr := range map[string]*connect.Error{
		"control":    mapControlError(err),
		"management": mapManagementError(err),
		"vcs":        mapVCSError(err),
		"editing":    mapEditingError(err),
	} {
		if cerr.Code() != connect.CodeNotFound || !strings.Contains(cerr.Message(), "/srv/scenarios/ghost") {
			t.Errorf("%s = %v, want NotFound with the path", name, cerr)
		}
	}
}

// TestHandlersMapAnInvalidSourceToFailedPrecondition checks every handler's
// error mapper answers a scenario whose source is not valid with
// FailedPrecondition, not as a fault of the backend.
func TestHandlersMapAnInvalidSourceToFailedPrecondition(t *testing.T) {
	err := fmt.Errorf("scenario %q: %w", "demo", orchestration.ErrInvalidSource)
	for name, cerr := range map[string]*connect.Error{
		"control":    mapControlError(err),
		"management": mapManagementError(err),
		"vcs":        mapVCSError(err),
		"editing":    mapEditingError(err),
	} {
		if cerr.Code() != connect.CodeFailedPrecondition {
			t.Errorf("%s = %v, want FailedPrecondition", name, cerr)
		}
	}
}

// TestNotDeployableIsFailedPrecondition checks a scenario that cannot be
// deployed is the caller's precondition, not a fault.
func TestNotDeployableIsFailedPrecondition(t *testing.T) {
	if got := mapControlError(fmt.Errorf("deploy: %w", orchestration.ErrNotDeployable)).Code(); got != connect.CodeFailedPrecondition {
		t.Errorf("ErrNotDeployable = %v, want FailedPrecondition", got)
	}
}
