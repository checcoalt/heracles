package api

import (
	"context"
	"errors"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// WatchModelExchanges streams one actor node's model calls: the recorded
// ones, then the live ones, as raw bytes the client parses.
func (h *ControlHandler) WatchModelExchanges(ctx context.Context, req *connect.Request[heraclesv1.WatchModelExchangesRequest], stream *connect.ServerStream[heraclesv1.ModelExchangeEvent]) error {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return err
	}
	return h.watchModelExchanges(ctx, id, node, stream)
}

// watchModelExchanges relays the orchestrator's model-call events onto
// stream. A send failure or the client's own cancellation ends the call
// unlogged; any other failure is mapped and logged once.
func (h *ControlHandler) watchModelExchanges(ctx context.Context, id, node string, stream streamSender[heraclesv1.ModelExchangeEvent]) error {
	var sendErr error
	err := h.control.WatchModelExchanges(ctx, id, node, h.chunkBytes, func(ev orchestration.ModelExchangeEvent) error {
		sendErr = stream.Send(toProtoModelExchangeEvent(ev))
		return sendErr
	})
	switch {
	case err == nil:
		return nil
	case sendErr != nil && errors.Is(err, sendErr):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return mapControlError(err)
}

// toProtoModelExchangeEvent maps one model-call step onto its proto message.
func toProtoModelExchangeEvent(ev orchestration.ModelExchangeEvent) *heraclesv1.ModelExchangeEvent {
	msg := &heraclesv1.ModelExchangeEvent{ExchangeId: ev.ID}
	switch ev.Kind {
	case orchestration.ModelExchangeStarted:
		msg.Step = &heraclesv1.ModelExchangeEvent_Started{Started: &heraclesv1.ModelExchangeStarted{
			Provider: ev.Provider,
			Method:   ev.Method,
			Uri:      ev.URI,
			Started:  timestamppb.New(ev.Started),
		}}
	case orchestration.ModelRequestBytes:
		msg.Step = &heraclesv1.ModelExchangeEvent_RequestChunk{RequestChunk: ev.Data}
	case orchestration.ModelResponseStarted:
		msg.Step = &heraclesv1.ModelExchangeEvent_ResponseStarted{ResponseStarted: &heraclesv1.ModelExchangeResponseStarted{
			Status:      clampInt32(ev.Status),
			ContentType: ev.ContentType,
		}}
	case orchestration.ModelResponseBytes:
		msg.Step = &heraclesv1.ModelExchangeEvent_ResponseChunk{ResponseChunk: ev.Data}
	case orchestration.ModelExchangeFinished:
		msg.Step = &heraclesv1.ModelExchangeEvent_Finished{Finished: &heraclesv1.ModelExchangeFinished{
			Finished: timestamppb.New(ev.Finished),
			Status:   clampInt32(ev.Status),
			Error:    ev.Error,
		}}
	}
	return msg
}
