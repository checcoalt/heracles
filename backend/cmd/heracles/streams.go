package main

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
)

// streamScope ends every stream when shutdown starts, while unary requests
// keep their own context and drain: Connect streaming handlers through its
// interceptor, the node WebSockets and the downloads through Wrap.
type streamScope struct {
	ctx context.Context
	end context.CancelFunc
}

// newStreamScope returns a scope whose streams run until End.
func newStreamScope() *streamScope {
	ctx, end := context.WithCancel(context.Background())
	return &streamScope{ctx: ctx, end: end}
}

// End ends every stream bound to the scope, now and later.
func (s *streamScope) End() {
	s.end()
}

// bind returns ctx, also ended when the scope ends, and its release.
func (s *streamScope) bind(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// WrapUnary leaves a unary call on its request context, so it drains.
func (s *streamScope) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return next
}

// WrapStreamingClient leaves client streams alone: the server makes none.
func (s *streamScope) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler runs a streaming handler on a context the scope ends.
func (s *streamScope) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		ctx, release := s.bind(ctx)
		defer release()
		return next(ctx, conn)
	}
}

// Wrap runs a WebSocket or download handler on a request context the scope ends.
func (s *streamScope) Wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, release := s.bind(r.Context())
		defer release()
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}
