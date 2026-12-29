package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"heracles/backend/logging"
	"heracles/backend/orchestration/session"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
)

// socketBufferBytes is the most a node WebSocket sends in one message.
const socketBufferBytes = 32 << 10

// ShellOpener opens a node's interactive shell; orchestration.Control
// satisfies it.
type ShellOpener interface {
	Shell(ctx context.Context, scenarioID, node string) (session.ShellSession, error)
}

// DisplayOpener opens a vm node's display; orchestration.Control satisfies it.
type DisplayOpener interface {
	Display(ctx context.Context, scenarioID, node string) (io.ReadWriteCloser, error)
}

// NewShellHandler returns the WebSocket endpoint that joins a browser terminal
// to a node's interactive shell, which has timeout to open and to take each input.
// Besides the bytes, it takes the size of the terminal, a terminalSize. It is a plain HTTP handler
// because browser support for Connect's bidirectional streaming is inconsistent.
// OriginPolicy decides which pages may open it.
func NewShellHandler(control ShellOpener, timeout time.Duration, logger *slog.Logger) (string, http.Handler) {
	open := func(ctx context.Context, scenarioID, node string) (io.ReadWriteCloser, error) {
		return control.Shell(ctx, scenarioID, node)
	}
	return newNodeSocket("shell", open, timeout, logger)
}

// NewDisplayHandler returns the WebSocket endpoint that joins a browser's VNC
// client to a vm node's guest framebuffer, which has timeout to open and to take each
// input: the bytes are the RFB stream. OriginPolicy decides which pages may open it.
func NewDisplayHandler(control DisplayOpener, timeout time.Duration, logger *slog.Logger) (string, http.Handler) {
	return newNodeSocket("display", control.Display, timeout, logger)
}

// nodeSocket serves one of a node's WebSockets. Binary messages carry the
// session's bytes both ways; a text message carries a terminalSize from the client
// and, before the socket closes, the error that ended the session from the server.
type nodeSocket struct {
	// endpoint names the socket in the route and in the log.
	endpoint string
	open     func(ctx context.Context, scenarioID, node string) (io.ReadWriteCloser, error)
	// timeout bounds the opening of a session, and each write to it.
	timeout time.Duration
	logger  *slog.Logger
}

// newNodeSocket returns the route and handler of the socket named endpoint, whose
// sessions open opens.
func newNodeSocket(endpoint string, open func(ctx context.Context, scenarioID, node string) (io.ReadWriteCloser, error), timeout time.Duration, logger *slog.Logger) (string, http.Handler) {
	h := &nodeSocket{endpoint: endpoint, open: open, timeout: timeout, logger: logging.WithComponent(logger, "api")}
	return "GET /ws/scenarios/{scenario_id}/nodes/{node}/" + endpoint, h
}

// ServeHTTP accepts the WebSocket, opens the node's session and relays it until
// either side ends.
func (h *nodeSocket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// OriginPolicy has already judged the origin
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		h.logger.Warn("refused node websocket", "path", r.URL.Path, "error", err)
		return
	}
	defer func() { _ = conn.CloseNow() }()
	scenarioID, node := r.PathValue("scenario_id"), r.PathValue("node")
	log := h.logger.With("scenario_id", scenarioID, "node", node, "endpoint", h.endpoint)
	ctx := logging.IntoContext(r.Context(), log)

	// The limit is on the opening alone: a session outlives its context
	openCtx, cancel := context.WithTimeout(ctx, h.timeout)
	sess, err := h.open(openCtx, scenarioID, node)
	cancel()
	if err != nil {
		logSocketFailure(log, err)
		closeWithError(ctx, conn, closeCode(err), err)
		return
	}
	log.Info("node session opened")
	h.relaySession(ctx, conn, sess, log)
	log.Info("node session closed")
}

// logSocketFailure logs a node WebSocket whose session could not open: at ERROR
// when the backend is at fault, at DEBUG for a vm still booting, whose display page
// asks again every moment, and for a client that left meanwhile, at WARN when the
// request was refused (a stopped scenario, an unknown node).
func logSocketFailure(log *slog.Logger, err error) {
	level := slog.LevelWarn
	switch {
	case errors.Is(err, session.ErrVMNotReady), errors.Is(err, context.Canceled):
		level = slog.LevelDebug
	case closeCode(err) == websocket.StatusInternalError:
		level = slog.LevelError
	}
	log.Log(context.Background(), level, "node session not opened", "error", err)
}

// closeCode is the WebSocket close code of a session that could not open: one that
// says to try again when the node, or Docker, may answer later, an internal error
// for a fault of the backend, and a policy violation for a refused request.
func closeCode(err error) websocket.StatusCode {
	switch mapControlError(err).Code() {
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return websocket.StatusTryAgainLater
	case connect.CodeInternal:
		return websocket.StatusInternalError
	default:
		return websocket.StatusPolicyViolation
	}
}

// closeWithError sends err's text, which a close frame is too short for, and
// closes conn with code.
func closeWithError(ctx context.Context, conn *websocket.Conn, code websocket.StatusCode, err error) {
	_ = conn.Write(ctx, websocket.MessageText, []byte(err.Error()))
	_ = conn.Close(code, "")
}

// Why the input side of a relay closed the session.
var (
	errClientLeft     = errors.New("the client left")
	errMessageRefused = errors.New("message refused")
	errInputStuck     = errors.New("the program in the session does not read its input")
)

// relaySession joins conn and sess until either ends, then closes both. The output
// side runs to the session's end before the socket closes, so the last bytes arrive,
// and the close says why: its own end, what broke it, or what the input side closed it
// for.
func (h *nodeSocket) relaySession(ctx context.Context, conn *websocket.Conn, sess io.ReadWriteCloser, log *slog.Logger) {
	relay, end := context.WithCancelCause(ctx)
	// The first cause is the one that counts: the end of sess follows from it
	finish := func(cause error) {
		end(cause)
		_ = sess.Close()
	}
	inputEnded := make(chan struct{})
	go func() {
		defer close(inputEnded)
		finish(h.relayInput(ctx, conn, sess, finish))
	}()

	err := relayOutput(ctx, conn, sess)
	if relay.Err() != nil {
		err = context.Cause(relay)
	}
	switch {
	case err == nil:
		_ = conn.Close(websocket.StatusNormalClosure, "")
	// A client that leaves as its socket opens cancels the request
	case errors.Is(err, errClientLeft), errors.Is(err, context.Canceled):
	case errors.Is(err, errMessageRefused):
		log.Warn("node session refused a message", "error", err)
		closeWithError(ctx, conn, websocket.StatusPolicyViolation, err)
	default:
		log.Warn("node session broke", "error", err)
		closeWithError(ctx, conn, websocket.StatusInternalError, err)
	}
	<-inputEnded
}

// relayOutput sends sess's output to conn until sess or conn ends; the error is
// what broke sess, nil for its own end.
func relayOutput(ctx context.Context, conn *websocket.Conn, sess io.Reader) error {
	buf := make([]byte, socketBufferBytes)
	for {
		n, err := sess.Read(buf)
		if n > 0 && conn.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
			return nil
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// relayInput gives sess what conn sends until the client leaves or sends a message
// that is not one of the endpoint's, and returns which. A write sess does not take in
// time ends it through finish.
func (h *nodeSocket) relayInput(ctx context.Context, conn *websocket.Conn, sess io.ReadWriteCloser, finish func(error)) error {
	ended := false
	for {
		typ, data, err := conn.Read(ctx)
		switch {
		case err != nil:
			return errClientLeft
		case typ == websocket.MessageText:
			if err := resizeTerminal(ctx, sess, data); err != nil {
				return fmt.Errorf("%w: %w", errMessageRefused, err)
			}
		case !ended:
			stuck := time.AfterFunc(h.timeout, func() { finish(errInputStuck) })
			_, err := sess.Write(data)
			stuck.Stop()
			// The session is over, as its output tells: only the client's end is left
			ended = err != nil
		}
	}
}

// terminalSize is the text message that sets the size of a shell's terminal.
type terminalSize struct {
	Rows uint16 `json:"rows"`
	Cols uint16 `json:"cols"`
}

// resizeTerminal applies the terminalSize message data to sess, a shell; the error
// is a message that is not one, or that sess does not take.
func resizeTerminal(ctx context.Context, sess io.Writer, data []byte) error {
	shell, ok := sess.(session.ShellSession)
	if !ok {
		return errors.New("a display takes no text message")
	}
	var size terminalSize
	if err := json.Unmarshal(data, &size); err != nil {
		return fmt.Errorf("terminal size: %w", err)
	}
	if size.Rows == 0 || size.Cols == 0 {
		return fmt.Errorf("terminal size: %d rows and %d columns", size.Rows, size.Cols)
	}
	if err := shell.Resize(ctx, uint(size.Rows), uint(size.Cols)); err != nil {
		// The terminal keeps its size, and the session tells its own end
		logging.FromContext(ctx, nil).Warn("terminal not resized", "error", err)
	}
	return nil
}
