package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"heracles/backend/orchestration/editing"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// fakeEditing is a scriptable EditingSessions recording what it was asked.
type fakeEditing struct {
	err        error
	generation uint64

	gotMethod, gotID, gotSession string
	gotOpen                      editing.OpenRequest
	gotSequence, gotGeneration   uint64
	gotWork                      editing.Work
}

func (f *fakeEditing) Open(_ context.Context, id string, req editing.OpenRequest) (uint64, error) {
	f.gotMethod, f.gotID, f.gotOpen = "Open", id, req
	return f.generation, f.err
}

func (f *fakeEditing) Update(_ context.Context, id, sessionID string, sequence uint64, work editing.Work) (uint64, error) {
	f.gotMethod, f.gotID, f.gotSession, f.gotSequence, f.gotWork = "Update", id, sessionID, sequence, work
	return f.generation, f.err
}

func (f *fakeEditing) Touch(_ context.Context, id, sessionID string) error {
	f.gotMethod, f.gotID, f.gotSession = "Touch", id, sessionID
	return f.err
}

func (f *fakeEditing) Close(_ context.Context, id, sessionID string) error {
	f.gotMethod, f.gotID, f.gotSession = "Close", id, sessionID
	return f.err
}

func (f *fakeEditing) Release(_ context.Context, id, sessionID string, generation uint64) error {
	f.gotMethod, f.gotID, f.gotSession, f.gotGeneration = "Release", id, sessionID, generation
	return f.err
}

// newEditingClient serves the handler over a test server and returns a client.
func newEditingClient(t *testing.T, svc EditingSessions) heraclesv1connect.EditingServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(heraclesv1connect.NewEditingServiceHandler(NewEditingHandler(svc, slog.New(slog.DiscardHandler))))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return heraclesv1connect.NewEditingServiceClient(srv.Client(), srv.URL)
}

// editingReason extracts the EditingError detail of err, or UNSPECIFIED.
func editingReason(t *testing.T, err error) heraclesv1.EditingReason {
	t.Helper()
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		t.Fatalf("not a Connect error: %v", err)
	}
	for _, d := range cerr.Details() {
		if v, derr := d.Value(); derr == nil {
			if e, ok := v.(*heraclesv1.EditingError); ok {
				return e.GetReason()
			}
		}
	}
	return heraclesv1.EditingReason_EDITING_REASON_UNSPECIFIED
}

func TestEditingSessionCallsRoundTrip(t *testing.T) {
	ctx := context.Background()
	fake := &fakeEditing{generation: 7}
	client := newEditingClient(t, fake)
	work := &heraclesv1.EditingWork{
		Canvas: heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_UNSAVED,
		Buffers: []*heraclesv1.EditingBuffer{
			{Path: "files/run.py", State: heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_DIRTY},
			{Path: "files/a.py", State: heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_SAVING},
			{Path: "files/b.py", State: heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_ERROR},
		},
	}
	res, err := client.OpenEditingSession(ctx, connect.NewRequest(&heraclesv1.OpenEditingSessionRequest{
		ScenarioId: "plant", SessionId: "tab-aaaaaaaa", ClientId: "browser-1", Work: work,
	}))
	if err != nil || res.Msg.GetGeneration() != 7 || fake.gotMethod != "Open" || fake.gotID != "plant" {
		t.Fatalf("OpenEditingSession = %+v, %v (%s)", res, err, fake.gotMethod)
	}
	wantWork := editing.Work{Canvas: "unsaved", Buffers: []editing.Buffer{{Path: "files/run.py", State: "dirty"}, {Path: "files/a.py", State: "saving"}, {Path: "files/b.py", State: "error"}}}
	if fake.gotOpen.SessionID != "tab-aaaaaaaa" || fake.gotOpen.ClientID != "browser-1" || fake.gotOpen.Work.Canvas != wantWork.Canvas || len(fake.gotOpen.Work.Buffers) != 3 || fake.gotOpen.Work.Buffers[2] != wantWork.Buffers[2] {
		t.Fatalf("open request = %+v", fake.gotOpen)
	}
	if _, err := client.UpdateEditingSession(ctx, connect.NewRequest(&heraclesv1.UpdateEditingSessionRequest{
		ScenarioId: "plant", SessionId: "tab-aaaaaaaa", Sequence: 12, Work: &heraclesv1.EditingWork{Canvas: heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_SAVED},
	})); err != nil || fake.gotMethod != "Update" || fake.gotSequence != 12 || fake.gotWork.Canvas != "saved" || len(fake.gotWork.Buffers) != 0 {
		t.Fatalf("UpdateEditingSession = %v (%+v)", err, fake.gotWork)
	}
	// A report without work reaches the service as no canvas state, which
	// it refuses: nothing is invented here.
	if _, err := client.UpdateEditingSession(ctx, connect.NewRequest(&heraclesv1.UpdateEditingSessionRequest{ScenarioId: "plant", SessionId: "tab-aaaaaaaa"})); err != nil || fake.gotWork.Canvas != "" {
		t.Fatalf("empty work = %v (%+v)", err, fake.gotWork)
	}
	if _, err := client.TouchEditingSession(ctx, connect.NewRequest(&heraclesv1.TouchEditingSessionRequest{ScenarioId: "plant", SessionId: "tab-aaaaaaaa"})); err != nil || fake.gotMethod != "Touch" || fake.gotSession != "tab-aaaaaaaa" {
		t.Fatalf("TouchEditingSession = %v", err)
	}
	if _, err := client.CloseEditingSession(ctx, connect.NewRequest(&heraclesv1.CloseEditingSessionRequest{ScenarioId: "plant", SessionId: "tab-aaaaaaaa"})); err != nil || fake.gotMethod != "Close" {
		t.Fatalf("CloseEditingSession = %v", err)
	}
	if _, err := client.ReleaseEditingSession(ctx, connect.NewRequest(&heraclesv1.ReleaseEditingSessionRequest{ScenarioId: "plant", SessionId: "tab-bbbbbbbb", Generation: 3})); err != nil || fake.gotMethod != "Release" || fake.gotSession != "tab-bbbbbbbb" || fake.gotGeneration != 3 {
		t.Fatalf("ReleaseEditingSession = %v", err)
	}
	// A blank scenario id is refused before the service runs.
	fake.gotMethod = ""
	if _, err := client.TouchEditingSession(ctx, connect.NewRequest(&heraclesv1.TouchEditingSessionRequest{ScenarioId: " ", SessionId: "tab-aaaaaaaa"})); connect.CodeOf(err) != connect.CodeInvalidArgument || fake.gotMethod != "" {
		t.Fatalf("blank id = %v (ran %q)", err, fake.gotMethod)
	}
}

func TestEditingSessionRefusalsCarryReasons(t *testing.T) {
	ctx := context.Background()
	fake := &fakeEditing{}
	client := newEditingClient(t, fake)
	for _, c := range []struct {
		err    error
		code   connect.Code
		reason heraclesv1.EditingReason
	}{
		{editing.ErrSessionUnknown, connect.CodeFailedPrecondition, heraclesv1.EditingReason_EDITING_REASON_SESSION_UNKNOWN},
		{editing.ErrSessionReleased, connect.CodeFailedPrecondition, heraclesv1.EditingReason_EDITING_REASON_SESSION_RELEASED},
		{editing.ErrSessionLive, connect.CodeFailedPrecondition, heraclesv1.EditingReason_EDITING_REASON_SESSION_LIVE},
		{editing.ErrSessionStale, connect.CodeAborted, heraclesv1.EditingReason_EDITING_REASON_SESSION_STALE},
		{editing.ErrInvalidSession, connect.CodeInvalidArgument, heraclesv1.EditingReason_EDITING_REASON_INVALID},
	} {
		fake.err = fmt.Errorf("scenario %q: %w", "plant", c.err)
		_, err := client.TouchEditingSession(ctx, connect.NewRequest(&heraclesv1.TouchEditingSessionRequest{ScenarioId: "plant", SessionId: "tab-aaaaaaaa"}))
		if connect.CodeOf(err) != c.code || editingReason(t, err) != c.reason {
			t.Fatalf("%v: %v / %v, want %v / %v", c.err, connect.CodeOf(err), editingReason(t, err), c.code, c.reason)
		}
	}
	fake.err = fmt.Errorf("scenario %q: %w", "plant", fs.ErrNotExist)
	if _, err := client.OpenEditingSession(ctx, connect.NewRequest(&heraclesv1.OpenEditingSessionRequest{ScenarioId: "plant", SessionId: "tab-aaaaaaaa"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing scenario = %v", err)
	}
	fake.err = errors.New("disk on fire")
	if _, err := client.CloseEditingSession(ctx, connect.NewRequest(&heraclesv1.CloseEditingSessionRequest{ScenarioId: "plant", SessionId: "tab-aaaaaaaa"})); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("another error = %v", err)
	}
}
