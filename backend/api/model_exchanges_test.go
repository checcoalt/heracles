package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// TestWatchModelExchangesOverWire checks every step of a model call
// crosses the Connect stream with its fields, in order, and the request
// reaches the orchestrator with the handler's chunk size.
func TestWatchModelExchangesOverWire(t *testing.T) {
	started := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	finished := started.Add(time.Second)
	var gotID, gotNode string
	var gotChunk int
	ctrl := &fakeControl{watchModelFn: func(_ context.Context, id, node string, chunk int, emit func(orchestration.ModelExchangeEvent) error) error {
		gotID, gotNode, gotChunk = id, node, chunk
		for _, ev := range []orchestration.ModelExchangeEvent{
			{Kind: orchestration.ModelExchangeStarted, ID: "x1", Provider: "local", Method: "POST", URI: "/chat/completions", Started: started},
			{Kind: orchestration.ModelRequestBytes, ID: "x1", Data: []byte(`{"stream":true}`)},
			{Kind: orchestration.ModelResponseStarted, ID: "x1", Status: 200, ContentType: "text/event-stream"},
			{Kind: orchestration.ModelResponseBytes, ID: "x1", Data: []byte("data: hi\n\n")},
			{Kind: orchestration.ModelExchangeFinished, ID: "x1", Status: 200, Finished: finished, Error: "cut"},
		} {
			if err := emit(ev); err != nil {
				return err
			}
		}
		return nil
	}}
	client := newTestClient(t, ctrl)

	stream, err := client.WatchModelExchanges(context.Background(), connect.NewRequest(&heraclesv1.WatchModelExchangesRequest{ScenarioId: "demo", Node: "attacker"}))
	if err != nil {
		t.Fatal(err)
	}
	var got []*heraclesv1.ModelExchangeEvent
	for stream.Receive() {
		got = append(got, stream.Msg())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if gotID != "demo" || gotNode != "attacker" || gotChunk != 65536 {
		t.Fatalf("orchestrator got %q %q %d", gotID, gotNode, gotChunk)
	}
	if len(got) != 5 {
		t.Fatalf("got %d events, want 5", len(got))
	}
	for _, ev := range got {
		if ev.GetExchangeId() != "x1" {
			t.Fatalf("event %v lost its exchange id", ev)
		}
	}
	if s := got[0].GetStarted(); s.GetProvider() != "local" || s.GetMethod() != "POST" || s.GetUri() != "/chat/completions" || !s.GetStarted().AsTime().Equal(started) {
		t.Fatalf("started = %v", s)
	}
	if string(got[1].GetRequestChunk()) != `{"stream":true}` {
		t.Fatalf("request chunk = %q", got[1].GetRequestChunk())
	}
	if r := got[2].GetResponseStarted(); r.GetStatus() != 200 || r.GetContentType() != "text/event-stream" {
		t.Fatalf("response started = %v", r)
	}
	if string(got[3].GetResponseChunk()) != "data: hi\n\n" {
		t.Fatalf("response chunk = %q", got[3].GetResponseChunk())
	}
	if f := got[4].GetFinished(); f.GetStatus() != 200 || f.GetError() != "cut" || !f.GetFinished().AsTime().Equal(finished) {
		t.Fatalf("finished = %v", f)
	}
}

// TestWatchModelExchangesErrorCodes checks each refusal and failure maps
// to its Connect code, including a dropped watcher after events were sent.
func TestWatchModelExchangesErrorCodes(t *testing.T) {
	cases := map[string]struct {
		err  error
		want connect.Code
	}{
		"not running":   {fmt.Errorf("scenario: %w", orchestration.ErrNotRunning), connect.CodeNotFound},
		"not an actor":  {fmt.Errorf("node: %w", orchestration.ErrNotAnActor), connect.CodeFailedPrecondition},
		"proxy off":     {orchestration.ErrModelProxyDisabled, connect.CodeFailedPrecondition},
		"fell behind":   {orchestration.ErrModelWatchOverflow, connect.CodeResourceExhausted},
		"backend fault": {errors.New("boom"), connect.CodeInternal},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctrl := &fakeControl{watchModelFn: func(_ context.Context, _, _ string, _ int, emit func(orchestration.ModelExchangeEvent) error) error {
				if err := emit(orchestration.ModelExchangeEvent{Kind: orchestration.ModelExchangeStarted, ID: "x1"}); err != nil {
					return err
				}
				return tc.err
			}}
			stream, err := newTestClient(t, ctrl).WatchModelExchanges(context.Background(), connect.NewRequest(&heraclesv1.WatchModelExchangesRequest{ScenarioId: "demo", Node: "attacker"}))
			if err != nil {
				t.Fatal(err)
			}
			for stream.Receive() {
			}
			if code := connect.CodeOf(stream.Err()); code != tc.want {
				t.Fatalf("code = %v, want %v", code, tc.want)
			}
		})
	}
}

// TestWatchModelExchangesRejectsBadNames checks malformed names never
// reach the orchestrator.
func TestWatchModelExchangesRejectsBadNames(t *testing.T) {
	ctrl := &fakeControl{watchModelFn: func(context.Context, string, string, int, func(orchestration.ModelExchangeEvent) error) error {
		t.Fatal("a malformed request reached the orchestrator")
		return nil
	}}
	stream, err := newTestClient(t, ctrl).WatchModelExchanges(context.Background(), connect.NewRequest(&heraclesv1.WatchModelExchangesRequest{ScenarioId: "demo", Node: ""}))
	if err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
	}
	if code := connect.CodeOf(stream.Err()); code != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", code)
	}
}

// failingSender is a stream whose every send fails with err.
type failingSender struct{ err error }

// Send fails with err.
func (f failingSender) Send(*heraclesv1.ModelExchangeEvent) error { return f.err }

// TestWatchModelExchangesClientGone checks a failed send and the client's
// own cancellation end the call with their own error, not a mapped fault.
func TestWatchModelExchangesClientGone(t *testing.T) {
	gone := errors.New("client gone")
	ctrl := &fakeControl{watchModelFn: func(_ context.Context, _, _ string, _ int, emit func(orchestration.ModelExchangeEvent) error) error {
		return emit(orchestration.ModelExchangeEvent{Kind: orchestration.ModelExchangeStarted})
	}}
	h := NewControlHandler(ctrl, 64, slog.New(slog.DiscardHandler))
	if err := h.watchModelExchanges(context.Background(), "demo", "attacker", failingSender{err: gone}); !errors.Is(err, gone) {
		t.Fatalf("send failure = %v, want it as is", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h = NewControlHandler(&fakeControl{watchModelFn: func(ctx context.Context, _, _ string, _ int, _ func(orchestration.ModelExchangeEvent) error) error {
		return fmt.Errorf("watch: %w", ctx.Err())
	}}, 64, slog.New(slog.DiscardHandler))
	if err := h.watchModelExchanges(ctx, "demo", "attacker", failingSender{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled = %v, want context.Canceled", err)
	}
}
