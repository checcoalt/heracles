package api

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"sync/atomic"

	"heracles/backend/config"
	"heracles/backend/logging"
	"heracles/backend/orchestration/session"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

// Request size bounds: a request message is read whole into memory, so it
// is refused with ResourceExhausted past the largest of minReadMaxBytes and
// the biggest payload management accepts in one call, plus envelopeBytes for
// the message around it.
const (
	minReadMaxBytes = 16 << 20
	envelopeBytes   = 64 << 10
)

// HandlerOptions are the options every Connect service is built with: the
// request read limit for the management limits m, and the request logging
// over logger.
func HandlerOptions(m config.Management, logger *slog.Logger) []connect.HandlerOption {
	return []connect.HandlerOption{
		connect.WithReadMaxBytes(readMaxBytes(m)),
		connect.WithInterceptors(newRequestLogging(logger)),
	}
}

// readMaxBytes is the largest request message a handler reads: big enough
// for one upload chunk or one whole scenario file, never below
// minReadMaxBytes.
func readMaxBytes(m config.Management) int {
	largest := max(int64(minReadMaxBytes), int64(m.UploadChunkBytes), m.MaxFileBytes)
	return int(min(largest+envelopeBytes, math.MaxInt))
}

// requestLogging is the interceptor that gives each request a logger, in
// its context, tagged with the procedure and a request id, and logs a
// failed request's outcome once.
type requestLogging struct {
	logger *slog.Logger
	lastID atomic.Uint64
}

// newRequestLogging builds the interceptor over logger.
func newRequestLogging(logger *slog.Logger) *requestLogging {
	return &requestLogging{logger: logging.WithComponent(logger, "api")}
}

// WrapUnary runs a unary handler under the request's logger.
func (l *requestLogging) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		ctx = l.begin(ctx, req.Spec().Procedure)
		res, err := next(ctx, req)
		logOutcome(ctx, err)
		return res, err
	}
}

// WrapStreamingClient leaves client streams as they are: the server only
// handles requests.
func (*requestLogging) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler runs a streaming handler under the request's logger.
func (l *requestLogging) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		ctx = l.begin(ctx, conn.Spec().Procedure)
		err := next(ctx, conn)
		logOutcome(ctx, err)
		return err
	}
}

// begin returns ctx carrying the logger of a new request to procedure.
func (l *requestLogging) begin(ctx context.Context, procedure string) context.Context {
	id := strconv.FormatUint(l.lastID.Add(1), 10)
	return logging.IntoContext(ctx, l.logger.With("request_id", id, "procedure", procedure))
}

// logOutcome logs a failed request once on ctx's logger: at ERROR when the
// backend is at fault, at WARN when the request was refused, at DEBUG when
// the client went away or polled a scenario that is not running. A GitHub
// refusal is logged by its reason only, since its message may quote a
// request to GitHub.
func logOutcome(ctx context.Context, err error) {
	if err == nil {
		return
	}
	log := logging.FromContext(ctx, nil)
	code := connect.CodeOf(err)
	detail := []any{"code", code.String(), "error", err}
	if reason, ok := gitHubRefusalReason(err); ok {
		detail = []any{"code", code.String(), "reason", reason.String()}
	}
	switch {
	case ctx.Err() != nil || errors.Is(err, session.ErrNotRunning):
		log.Debug("request ended", detail...)
	case code == connect.CodeInternal || code == connect.CodeUnknown || code == connect.CodeUnavailable || code == connect.CodeDataLoss:
		log.Error("request failed", detail...)
	default:
		log.Warn("request refused", detail...)
	}
}

// gitHubRefusalReason returns the reason of err's GitHubError detail.
func gitHubRefusalReason(err error) (heraclesv1.GitHubErrorReason, bool) {
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		return 0, false
	}
	for _, d := range cerr.Details() {
		if msg, derr := d.Value(); derr == nil {
			if g, ok := msg.(*heraclesv1.GitHubError); ok {
				return g.GetReason(), true
			}
		}
	}
	return 0, false
}
