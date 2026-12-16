package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"

	"heracles/backend/logging"
	"heracles/backend/orchestration/editing"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// EditingSessions is the surface the editing handler serves: the editing
// sessions browser tabs hold on a scenario (orchestration/editing).
type EditingSessions interface {
	Open(ctx context.Context, id string, req editing.OpenRequest) (uint64, error)
	Update(ctx context.Context, id, sessionID string, sequence uint64, work editing.Work) (uint64, error)
	Touch(ctx context.Context, id, sessionID string) error
	Close(ctx context.Context, id, sessionID string) error
	Release(ctx context.Context, id, sessionID string, generation uint64) error
}

// EditingHandler serves the EditingService contract over an
// EditingSessions: thin translation between the wire messages and the
// orchestration's types, every refusal mapped to its Connect code and
// EditingError detail. No GitHub session is involved: the identity of a
// call is the session id the tab generated.
type EditingHandler struct {
	svc    EditingSessions
	logger *slog.Logger
}

// NewEditingHandler builds a handler over svc; logger is the fallback of
// its success lines.
func NewEditingHandler(svc EditingSessions, logger *slog.Logger) *EditingHandler {
	return &EditingHandler{svc: svc, logger: logging.WithComponent(logger, "api")}
}

// EditingHandler implements the generated Connect server interface.
var _ heraclesv1connect.EditingServiceHandler = (*EditingHandler)(nil)

// OpenEditingSession registers a tab's session on a scenario.
func (h *EditingHandler) OpenEditingSession(ctx context.Context, req *connect.Request[heraclesv1.OpenEditingSessionRequest]) (*connect.Response[heraclesv1.EditingSessionResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	generation, err := h.svc.Open(ctx, id, editing.OpenRequest{
		SessionID: req.Msg.GetSessionId(), ClientID: req.Msg.GetClientId(), Work: fromProtoEditingWork(req.Msg.GetWork()),
	})
	if err != nil {
		return nil, mapEditingError(err)
	}
	logging.FromContext(ctx, h.logger).Info("editing session opened", "scenario_id", id, "session", req.Msg.GetSessionId(), "generation", generation)
	return connect.NewResponse(&heraclesv1.EditingSessionResponse{Generation: generation}), nil
}

// UpdateEditingSession reports the work a session holds.
func (h *EditingHandler) UpdateEditingSession(ctx context.Context, req *connect.Request[heraclesv1.UpdateEditingSessionRequest]) (*connect.Response[heraclesv1.EditingSessionResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	generation, err := h.svc.Update(ctx, id, req.Msg.GetSessionId(), req.Msg.GetSequence(), fromProtoEditingWork(req.Msg.GetWork()))
	if err != nil {
		return nil, mapEditingError(err)
	}
	return connect.NewResponse(&heraclesv1.EditingSessionResponse{Generation: generation}), nil
}

// TouchEditingSession is the heartbeat.
func (h *EditingHandler) TouchEditingSession(ctx context.Context, req *connect.Request[heraclesv1.TouchEditingSessionRequest]) (*connect.Response[heraclesv1.TouchEditingSessionResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.svc.Touch(ctx, id, req.Msg.GetSessionId()); err != nil {
		return nil, mapEditingError(err)
	}
	return connect.NewResponse(&heraclesv1.TouchEditingSessionResponse{}), nil
}

// CloseEditingSession ends a session.
func (h *EditingHandler) CloseEditingSession(ctx context.Context, req *connect.Request[heraclesv1.CloseEditingSessionRequest]) (*connect.Response[heraclesv1.CloseEditingSessionResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.svc.Close(ctx, id, req.Msg.GetSessionId()); err != nil {
		return nil, mapEditingError(err)
	}
	logging.FromContext(ctx, h.logger).Info("editing session closed", "scenario_id", id, "session", req.Msg.GetSessionId())
	return connect.NewResponse(&heraclesv1.CloseEditingSessionResponse{}), nil
}

// ReleaseEditingSession drops a session that cannot be reached.
func (h *EditingHandler) ReleaseEditingSession(ctx context.Context, req *connect.Request[heraclesv1.ReleaseEditingSessionRequest]) (*connect.Response[heraclesv1.ReleaseEditingSessionResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.svc.Release(ctx, id, req.Msg.GetSessionId(), req.Msg.GetGeneration()); err != nil {
		return nil, mapEditingError(err)
	}
	logging.FromContext(ctx, h.logger).Info("editing session released", "scenario_id", id, "session", req.Msg.GetSessionId())
	return connect.NewResponse(&heraclesv1.ReleaseEditingSessionResponse{}), nil
}

// editingErrors maps each editing sentinel to its Connect code and wire
// reason (editing.proto, EditingReason).
var editingErrors = []struct {
	err    error
	code   connect.Code
	reason heraclesv1.EditingReason
}{
	{editing.ErrSessionUnknown, connect.CodeFailedPrecondition, heraclesv1.EditingReason_EDITING_REASON_SESSION_UNKNOWN},
	{editing.ErrSessionReleased, connect.CodeFailedPrecondition, heraclesv1.EditingReason_EDITING_REASON_SESSION_RELEASED},
	{editing.ErrSessionLive, connect.CodeFailedPrecondition, heraclesv1.EditingReason_EDITING_REASON_SESSION_LIVE},
	{editing.ErrSessionStale, connect.CodeAborted, heraclesv1.EditingReason_EDITING_REASON_SESSION_STALE},
	{editing.ErrInvalidSession, connect.CodeInvalidArgument, heraclesv1.EditingReason_EDITING_REASON_INVALID},
}

// mapEditingError maps an editing-session error to its Connect error: an
// editing refusal with its EditingError detail, a source conflict with its
// detail, a missing scenario NotFound, a cancelled call, or Internal.
func mapEditingError(err error) *connect.Error {
	for _, c := range editingErrors {
		if errors.Is(err, c.err) {
			cerr := connect.NewError(c.code, err)
			if d, derr := connect.NewErrorDetail(&heraclesv1.EditingError{Reason: c.reason}); derr == nil {
				cerr.AddDetail(d)
			}
			return cerr
		}
	}
	if conflict := sourceConflictError(err); conflict != nil {
		return conflict
	}
	if cerr := contextError(err); cerr != nil {
		return cerr
	}
	if errors.Is(err, fs.ErrNotExist) {
		return connect.NewError(connect.CodeNotFound, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// bufferStateToProto maps buffer states to the wire; bufferStateFromProto is
// its inverse, where UNSPECIFIED maps to an empty state the service refuses.
var bufferStateToProto = map[editing.BufferState]heraclesv1.EditingBufferState{
	editing.Dirty:     heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_DIRTY,
	editing.Saving:    heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_SAVING,
	editing.SaveError: heraclesv1.EditingBufferState_EDITING_BUFFER_STATE_ERROR,
}

var bufferStateFromProto = invert(bufferStateToProto)

// canvasStateToProto maps canvas states to the wire; a state this code does
// not know stays UNSPECIFIED, which the client reads as unsaved, never as
// saved. canvasStateFromProto is its inverse, where UNSPECIFIED maps to an
// empty state the service refuses.
var canvasStateToProto = map[editing.CanvasState]heraclesv1.EditingCanvasState{
	editing.CanvasSaved:   heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_SAVED,
	editing.CanvasUnsaved: heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_UNSAVED,
	editing.CanvasSaving:  heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_SAVING,
	editing.CanvasError:   heraclesv1.EditingCanvasState_EDITING_CANVAS_STATE_ERROR,
}

var canvasStateFromProto = invert(canvasStateToProto)

// fromProtoEditingWork maps reported work; an absent message is empty work
// with no canvas state, which the service refuses.
func fromProtoEditingWork(w *heraclesv1.EditingWork) editing.Work {
	out := editing.Work{Canvas: canvasStateFromProto[w.GetCanvas()]}
	for _, b := range w.GetBuffers() {
		out.Buffers = append(out.Buffers, editing.Buffer{Path: b.GetPath(), State: bufferStateFromProto[b.GetState()]})
	}
	return out
}

// toProtoEditingSessions maps the sessions of a removal summary.
func toProtoEditingSessions(sessions []editing.Session) []*heraclesv1.EditingSession {
	out := make([]*heraclesv1.EditingSession, 0, len(sessions))
	for _, s := range sessions {
		work := &heraclesv1.EditingWork{Canvas: canvasStateToProto[s.Work.Canvas]}
		for _, b := range s.Work.Buffers {
			work.Buffers = append(work.Buffers, &heraclesv1.EditingBuffer{Path: b.Path, State: bufferStateToProto[b.State]})
		}
		out = append(out, &heraclesv1.EditingSession{
			SessionId:  s.ID,
			ClientId:   s.ClientID,
			OpenedAt:   timestamppb.New(s.OpenedAt),
			Reachable:  s.Reachable,
			LastSeen:   optionalTimestamp(s.LastSeen),
			Work:       work,
			Generation: s.Generation,
			Requester:  s.Requester,
		})
	}
	return out
}
