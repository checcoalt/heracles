package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"heracles/backend/logging"
)

// editingRel is the scenario-relative file recording the browser tabs'
// editing sessions, outside src/ so it is never exported or deployed.
const editingRel = localRel + "/editing.json"

// editingFormat is the editing.json format.
const editingFormat = 1

// EditingBufferState is where one editor buffer of a session stands.
type EditingBufferState string

// The buffer states a session reports; a clean buffer is not reported.
const (
	// EditingDirty: the text differs from what is saved.
	EditingDirty EditingBufferState = "dirty"
	// EditingSaving: a save is on the wire, its outcome unknown yet.
	EditingSaving EditingBufferState = "saving"
	// EditingSaveError: the last save failed; the text is still unsaved.
	EditingSaveError EditingBufferState = "error"
)

// Valid reports whether s is one of the reported buffer states.
func (s EditingBufferState) Valid() bool {
	switch s {
	case EditingDirty, EditingSaving, EditingSaveError:
		return true
	}
	return false
}

// EditingCanvasState is where a session's canvas stands relative to its
// autosave.
type EditingCanvasState string

// The canvas states a session reports.
const (
	EditingCanvasSaved   EditingCanvasState = "saved"
	EditingCanvasUnsaved EditingCanvasState = "unsaved"
	EditingCanvasSaving  EditingCanvasState = "saving"
	EditingCanvasError   EditingCanvasState = "error"
)

// Valid reports whether s is one of the canvas states.
func (s EditingCanvasState) Valid() bool {
	switch s {
	case EditingCanvasSaved, EditingCanvasUnsaved, EditingCanvasSaving, EditingCanvasError:
		return true
	}
	return false
}

// EditingBuffer is one editor buffer a session holds unsaved work in.
type EditingBuffer struct {
	Path  string             `json:"path"`
	State EditingBufferState `json:"state"`
}

// EditingWork is the unsaved work a session reports: the buffers that are
// not clean, and the canvas state.
type EditingWork struct {
	Buffers []EditingBuffer    `json:"buffers,omitempty"`
	Canvas  EditingCanvasState `json:"canvas"`
}

// Clean reports whether the work holds nothing unsaved, in flight, or
// failed: no buffer at all, and a saved canvas.
func (w EditingWork) Clean() bool {
	return len(w.Buffers) == 0 && w.Canvas == EditingCanvasSaved
}

// EditingSession is one browser tab's editing session on a scenario
// instance, as recorded. Reachability is not recorded: it is what the
// backend last heard, kept in memory by the editing service.
type EditingSession struct {
	// ID is the tab's own identifier for its session on this scenario.
	ID string `json:"id"`
	// ClientID identifies the browser profile, so a removal summary can tell
	// another tab of the same browser from another browser.
	ClientID string    `json:"client_id,omitempty"`
	OpenedAt time.Time `json:"opened_at"`
	// Sequence is the tab's counter of the last report applied; an older
	// report is ignored.
	Sequence uint64 `json:"sequence"`
	// Generation changes with every registration or report; a release names
	// the generation it saw.
	Generation uint64      `json:"generation"`
	Work       EditingWork `json:"work"`
}

// editingFile is the on-disk shape of .heracles/editing.json.
type editingFile struct {
	Format   int              `json:"format"`
	Instance string           `json:"instance_id"`
	Sessions []EditingSession `json:"sessions"`
}

// editingSessionIDPattern is the shape of a session id a tab may choose:
// long enough to be unguessable in practice, nothing a path could carry.
var editingSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidEditingSessionID reports whether id has the shape of a session id.
func ValidEditingSessionID(id string) bool {
	return editingSessionIDPattern.MatchString(id)
}

// ReadEditingSessions reads the editing sessions recorded for scenario id's
// instance. An absent file or one recorded for another instance reads as
// none; a malformed file is an error.
func (r *Repository) ReadEditingSessions(ctx context.Context, id, instance string) ([]EditingSession, error) {
	logging.Trace(ctx, nil, "read editing sessions", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return nil, err
	}
	// Read the file, then check its format, instance and session ids.
	// #nosec G304 -- a fixed name under a validated scenario directory.
	data, err := os.ReadFile(filepath.Join(dir, editingRel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scenario %q: read editing sessions: %w", id, err)
	}
	var f editingFile
	if err := json.Unmarshal(data, &f); err != nil || f.Format != editingFormat {
		return nil, fmt.Errorf("scenario %q: editing sessions file is malformed", id)
	}
	if f.Instance != instance {
		return nil, nil
	}
	for _, s := range f.Sessions {
		if !ValidEditingSessionID(s.ID) {
			return nil, fmt.Errorf("scenario %q: editing sessions file is malformed", id)
		}
	}
	return f.Sessions, nil
}

// WriteEditingSessions records sessions for scenario id's instance,
// atomically; no session removes the file. A session id ReadEditingSessions
// would refuse is refused. The caller holds the scenario lock.
func (r *Repository) WriteEditingSessions(ctx context.Context, id, instance string, sessions []EditingSession) error {
	logging.Trace(ctx, nil, "write editing sessions", "scenario_id", id, "sessions", len(sessions))
	for _, s := range sessions {
		if !ValidEditingSessionID(s.ID) {
			return fmt.Errorf("scenario %q: invalid editing session id %q", id, s.ID)
		}
	}
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return err
	}
	// No session removes the file; otherwise it is rewritten atomically.
	path := filepath.Join(dir, editingRel)
	if len(sessions) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("scenario %q: remove editing sessions: %w", id, err)
		}
		return nil
	}
	data, err := json.MarshalIndent(editingFile{Format: editingFormat, Instance: instance, Sessions: sessions}, "", "  ")
	if err != nil {
		return fmt.Errorf("scenario %q: encode editing sessions: %w", id, err)
	}
	tmpDir, err := ensureLocalTmp(dir)
	if err != nil {
		return err
	}
	return writeFileAtomic(tmpDir, path, data)
}
