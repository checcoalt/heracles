package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEditingSessionsRoundTripPerInstance checks sessions round-trip for their
// instance and read as none for another.
func TestEditingSessionsRoundTripPerInstance(t *testing.T) {
	r, _, _ := sourceFixture(t)
	instance, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.ReadEditingSessions(t.Context(), "demo", instance); err != nil || len(got) != 0 {
		t.Fatalf("sessions of a fresh scenario = %v, %v", got, err)
	}
	when := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	sessions := []EditingSession{
		{ID: "tab-aaaaaaaa", ClientID: "browser-1", OpenedAt: when, Sequence: 3, Generation: 4,
			Work: EditingWork{Buffers: []EditingBuffer{{Path: "files/run.py", State: EditingDirty}}, Canvas: EditingCanvasSaved}},
		{ID: "tab-bbbbbbbb", OpenedAt: when, Generation: 1, Work: EditingWork{Canvas: EditingCanvasSaving}},
	}
	if err := r.WriteEditingSessions(t.Context(), "demo", instance, sessions); err != nil {
		t.Fatalf("WriteEditingSessions: %v", err)
	}
	got, err := r.ReadEditingSessions(t.Context(), "demo", instance)
	if err != nil || len(got) != 2 || got[0].ID != "tab-aaaaaaaa" || got[0].Work.Buffers[0].Path != "files/run.py" ||
		got[0].Work.Buffers[0].State != EditingDirty || got[0].Generation != 4 || got[0].Sequence != 3 || !got[0].OpenedAt.Equal(when) ||
		got[1].Work.Canvas != EditingCanvasSaving || got[1].ClientID != "" {
		t.Fatalf("ReadEditingSessions = %+v, %v", got, err)
	}
	// Recorded outside the sources: the scan of src/ does not see it.
	entries, err := r.ScanSource(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Base(e.Path) == "editing.json" {
			t.Fatalf("the sessions file is part of the sources: %+v", e)
		}
	}
	// A scenario re-created under the same id has another instance: the
	// file of the old one is read as no session.
	if got, err := r.ReadEditingSessions(t.Context(), "demo", "another-instance"); err != nil || len(got) != 0 {
		t.Fatalf("sessions of another instance = %v, %v", got, err)
	}
	// No session removes the file.
	if err := r.WriteEditingSessions(t.Context(), "demo", instance, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.mustDir(t, "demo")), "demo", editingRel)); !os.IsNotExist(err) {
		t.Fatalf("an empty record kept the file: %v", err)
	}
	if err := r.WriteEditingSessions(t.Context(), "demo", instance, nil); err != nil {
		t.Fatalf("removing an absent record = %v", err)
	}
}

// mustDir is the scenario's directory, for assertions on its files.
func (r *Repository) mustDir(t *testing.T, id string) string {
	t.Helper()
	dir, err := r.Dir(id)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestEditingSessionsRefuseWhatCannotBeTrusted checks a malformed sessions
// file is an error, session ids are validated, and only a saved canvas with
// no buffer is clean.
func TestEditingSessionsRefuseWhatCannotBeTrusted(t *testing.T) {
	r, _, _ := sourceFixture(t)
	instance, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(r.mustDir(t, "demo"), editingRel)
	// A malformed file is an error, never silently no session: an unknown
	// state must not pass for the absence of work.
	for name, body := range map[string]string{
		"garbage":        "not json",
		"other format":   `{"format": 2, "instance_id": "` + instance + `", "sessions": []}`,
		"bad session id": `{"format": 1, "instance_id": "` + instance + `", "sessions": [{"id": "../x", "work": {"canvas": "saved"}}]}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadEditingSessions(t.Context(), "demo", instance); err == nil {
			t.Fatalf("%s: a malformed sessions file was read as sessions", name)
		}
	}
	if _, err := r.ReadEditingSessions(t.Context(), "ghost", instance); err == nil {
		t.Fatal("sessions of a missing scenario were read")
	}
	for id, ok := range map[string]bool{
		"tab-aaaaaaaa": true, "ABCDEFGH_12345678-x": true, "short": false, "": false,
		"has space here": false, "has/slash1": false, "x" + string(make([]byte, 70)): false,
	} {
		if ValidEditingSessionID(id) != ok {
			t.Fatalf("ValidEditingSessionID(%q) = %v", id, !ok)
		}
	}
	if w := (EditingWork{Canvas: EditingCanvasSaved}); !w.Clean() {
		t.Fatalf("%+v is not clean", w)
	}
	// A canvas state never reported (a malformed record) is not read as saved.
	for _, w := range []EditingWork{
		{}, {Canvas: EditingCanvasUnsaved}, {Canvas: EditingCanvasSaving}, {Canvas: EditingCanvasError},
		{Canvas: EditingCanvasSaved, Buffers: []EditingBuffer{{Path: "a", State: EditingDirty}}},
	} {
		if w.Clean() {
			t.Fatalf("%+v is clean", w)
		}
	}
}

// TestEditingStatesValid checks Valid accepts exactly the declared states.
func TestEditingStatesValid(t *testing.T) {
	for _, s := range []EditingBufferState{EditingDirty, EditingSaving, EditingSaveError} {
		if !s.Valid() {
			t.Errorf("%q.Valid() = false", s)
		}
	}
	for _, s := range []EditingCanvasState{EditingCanvasSaved, EditingCanvasUnsaved, EditingCanvasSaving, EditingCanvasError} {
		if !s.Valid() {
			t.Errorf("%q.Valid() = false", s)
		}
	}
	if EditingBufferState("clean").Valid() || EditingCanvasState("").Valid() {
		t.Error("an undeclared state is valid")
	}
}
