package api

import (
	"log/slog"
	"net/http"
	"sync"

	"heracles/backend/config"
	"heracles/backend/logging"

	"github.com/coder/websocket"
)

// NewDisplayHandler returns the WebSocket endpoint that bridges a browser's
// VNC client to a vm node's guest framebuffer (orchestration.Control.Display).
// Frames carry no envelope: each binary message is one chunk of the RFB
// stream in either direction. Only the server's own pages and the configured
// origins may open it.
func NewDisplayHandler(control DisplayOpener, api config.API, display config.Display, logger *slog.Logger) (string, http.Handler) {
	h := &displayHandler{control: control, origins: socketOrigins(api), readBufferBytes: display.ReadBufferBytes, logger: logging.WithComponent(logger, "api")}
	return "GET /ws/scenarios/{scenario_id}/nodes/{node}/display", h
}

// displayHandler serves NewDisplayHandler's route.
type displayHandler struct {
	control         DisplayOpener
	origins         []string
	readBufferBytes int
	logger          *slog.Logger
}

// ServeHTTP opens the node's display session and relays raw bytes both
// ways until either side ends; the first to end closes the session, which
// unblocks the other, and both are joined before returning.
func (h *displayHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, scenarioID, node, ok := acceptNodeSocket(w, r, h.origins, h.logger)
	if !ok {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	log := h.logger.With("scenario_id", scenarioID, "node", node)
	ctx := logging.IntoContext(r.Context(), log)

	session, err := h.control.Display(ctx, scenarioID, node)
	if err != nil {
		logSocketFailure(log, "display", err)
		_ = conn.Close(websocket.StatusPolicyViolation, closeReason(err))
		return
	}
	log.Info("display opened")

	var wg sync.WaitGroup
	var closeOnce sync.Once
	end := func() {
		closeOnce.Do(func() {
			_ = session.Close()
			_ = conn.Close(websocket.StatusNormalClosure, "")
		})
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer end()
		buf := make([]byte, h.readBufferBytes)
		for {
			n, rerr := session.Read(buf)
			if n > 0 {
				if werr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		defer end()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			if _, err := session.Write(data); err != nil {
				return
			}
		}
	}()
	wg.Wait()
	log.Info("display closed")
}
