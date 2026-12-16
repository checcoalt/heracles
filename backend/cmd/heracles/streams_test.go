package main

import (
	"context"
	"testing"

	"connectrpc.com/connect"
)

// TestStreamScopeLeavesClientStreamsAlone checks the client side keeps the
// caller's context even after the scope ended: only handlers are scoped.
func TestStreamScopeLeavesClientStreamsAlone(t *testing.T) {
	scope := newStreamScope()
	scope.End()
	var seen context.Context
	next := func(ctx context.Context, _ connect.Spec) connect.StreamingClientConn {
		seen = ctx
		return nil
	}
	ctx := context.Background()
	scope.WrapStreamingClient(next)(ctx, connect.Spec{})
	if seen != ctx {
		t.Fatalf("client stream context = %v, want the caller's", seen)
	}
}
