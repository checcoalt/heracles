package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"

	"heracles/backend/orchestration"
	"heracles/backend/orchestration/session"

	"connectrpc.com/connect"
)

// TestContextErrorKeepsCancelAndDeadlineApart checks a client hang-up is
// Canceled, a deadline DeadlineExceeded, and anything else not a context
// error, also when wrapped.
func TestContextErrorKeepsCancelAndDeadlineApart(t *testing.T) {
	if got := contextError(fmt.Errorf("op: %w", context.Canceled)); got == nil || got.Code() != connect.CodeCanceled {
		t.Fatalf("canceled = %v, want Canceled", got)
	}
	if got := contextError(context.DeadlineExceeded); got == nil || got.Code() != connect.CodeDeadlineExceeded {
		t.Fatalf("deadline = %v, want DeadlineExceeded", got)
	}
	if got := contextError(errors.New("boom")); got != nil {
		t.Fatalf("other = %v, want nil", got)
	}
}

// TestHandlersMapCancellationToCanceled checks every handler's error mapper
// reports a client hang-up as Canceled rather than a timeout.
func TestHandlersMapCancellationToCanceled(t *testing.T) {
	err := fmt.Errorf("op: %w", context.Canceled)
	for name, cerr := range map[string]*connect.Error{
		"control":    mapControlError(err),
		"management": mapManagementError(err, connect.CodeInternal),
		"vcs":        mapVCSError(err),
		"editing":    mapEditingError(err),
	} {
		if cerr.Code() != connect.CodeCanceled {
			t.Errorf("%s = %v, want Canceled", name, cerr.Code())
		}
	}
}

// TestHandlersMapAMissingScenarioToNotFound checks every handler's error
// mapper answers a scenario that does not exist with NotFound, without the
// path it was looked for at.
func TestHandlersMapAMissingScenarioToNotFound(t *testing.T) {
	err := fmt.Errorf("scenario %q: %w", "ghost", &fs.PathError{Op: "open", Path: "/srv/scenarios/ghost", Err: fs.ErrNotExist})
	for name, cerr := range map[string]*connect.Error{
		"control":    mapControlError(err),
		"management": mapManagementReadError(err),
		"vcs":        mapVCSError(err),
		"editing":    mapEditingError(err),
	} {
		if cerr.Code() != connect.CodeNotFound || strings.Contains(cerr.Message(), "/srv") {
			t.Errorf("%s = %v, want NotFound without the host path", name, cerr)
		}
	}
}

// TestControlRefusalsAreFailedPrecondition checks a scenario that cannot be
// deployed or a busy wifi medium is the caller's precondition, not a fault.
func TestControlRefusalsAreFailedPrecondition(t *testing.T) {
	for _, sentinel := range []error{orchestration.ErrNotDeployable, session.ErrHostBusy} {
		if got := mapControlError(fmt.Errorf("deploy: %w", sentinel)).Code(); got != connect.CodeFailedPrecondition {
			t.Errorf("%v = %v, want FailedPrecondition", sentinel, got)
		}
	}
}

// TestSanitizeErrorStripsAbsolutePaths checks host paths from PathError and
// LinkError are replaced with their base name while relative paths and sentinel
// chains stay intact.
func TestSanitizeErrorStripsAbsolutePaths(t *testing.T) {
	if sanitizeError(nil) != nil {
		t.Fatal("sanitizeError(nil) != nil")
	}
	absErr := fmt.Errorf("scenario %q: %w", "ghost", &fs.PathError{
		Op:   "open",
		Path: "/home/hostuser/.heracles/scenarios/ghost/src/scenario.yaml",
		Err:  fs.ErrNotExist,
	})
	clean := sanitizeError(absErr)
	if !errors.Is(clean, fs.ErrNotExist) {
		t.Fatal("sanitizeError lost fs.ErrNotExist unwrap chain")
	}
	if strings.Contains(clean.Error(), "/home/hostuser") {
		t.Fatalf("sanitizeError leaked host path: %q", clean.Error())
	}
	if !strings.Contains(clean.Error(), "scenario.yaml") {
		t.Fatalf("sanitizeError dropped filename: %q", clean.Error())
	}

	// Relative scenario paths stay readable for the user.
	relErr := &fs.PathError{Op: "open", Path: "files/plant.py", Err: fs.ErrNotExist}
	if got := sanitizeError(relErr); !errors.Is(got, relErr) || got.Error() != relErr.Error() {
		t.Fatalf("relative PathError was modified: %q", got.Error())
	}

	// LinkError and joined errors strip absolute paths too.
	linkErr := &os.LinkError{Op: "rename", Old: "/var/tmp/a.tmp", New: "/var/lib/heracles/b.yaml", Err: fs.ErrPermission}
	joined := errors.Join(linkErr, &fs.PathError{Op: "stat", Path: "/", Err: fs.ErrPermission})
	joinedClean := sanitizeError(joined)
	if strings.Contains(joinedClean.Error(), "/var/tmp") || strings.Contains(joinedClean.Error(), "/var/lib") {
		t.Fatalf("joined sanitizeError leaked host path: %q", joinedClean.Error())
	}
}
