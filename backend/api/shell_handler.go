package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"

	"heracles/backend/config"
	"heracles/backend/logging"

	"github.com/coder/websocket"
)

// shellMessage is the JSON frame of the shell WebSocket in both
// directions: input and resize from the client, output, error and closed
// from the server. Data carries terminal bytes base64-encoded.
type shellMessage struct {
	Type   string `json:"type"`
	Data   string `json:"data,omitempty"`
	Rows   uint   `json:"rows,omitempty"`
	Cols   uint   `json:"cols,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// NewShellHandler returns the WebSocket endpoint that bridges a browser
// terminal to a node's interactive shell (orchestration.Control.Shell). It
// is a plain HTTP handler because browser support for Connect's
// bidirectional streaming is inconsistent. Only the server's own pages and
// the configured origins may open it.
func NewShellHandler(control ShellOpener, api config.API, shell config.Shell, logger *slog.Logger) (string, http.Handler) {
	h := &shellHandler{control: control, origins: socketOrigins(api), cfg: shell, logger: logging.WithComponent(logger, "api")}
	return "GET /ws/scenarios/{scenario_id}/nodes/{node}/shell", h
}

// shellHandler serves NewShellHandler's route.
type shellHandler struct {
	control ShellOpener
	origins []string
	cfg     config.Shell
	logger  *slog.Logger
}

// ServeHTTP opens the node's shell session and bridges it: one goroutine
// relays output as "output" frames, another applies "input"/"resize"
// frames. The input side closes the session and the output side closes the
// connection, so neither can cut the other's in-flight write short.
func (h *shellHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, scenarioID, node, ok := acceptNodeSocket(w, r, h.origins, h.logger)
	if !ok {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	log := h.logger.With("scenario_id", scenarioID, "node", node)
	ctx := logging.IntoContext(r.Context(), log)

	session, err := h.control.Shell(ctx, scenarioID, node)
	if err != nil {
		logSocketFailure(log, "shell", err)
		_ = writeShellMessage(ctx, conn, shellMessage{Type: "error", Detail: err.Error()})
		_ = conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	log.Info("shell opened")

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()
		buf := make([]byte, h.cfg.ReadBufferBytes)
		for {
			n, rerr := session.Read(buf)
			if n > 0 {
				if werr := writeShellMessage(ctx, conn, shellMessage{
					Type: "output",
					Data: base64.StdEncoding.EncodeToString(buf[:n]),
				}); werr != nil {
					return
				}
			}
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) {
					_ = writeShellMessage(ctx, conn, shellMessage{Type: "error", Detail: rerr.Error()})
				}
				_ = writeShellMessage(ctx, conn, shellMessage{Type: "closed"})
				return
			}
		}
	}()

	go func() {
		defer wg.Done()
		defer func() { _ = session.Close() }()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg shellMessage
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			switch msg.Type {
			case "input":
				decoded, err := base64.StdEncoding.DecodeString(msg.Data)
				if err != nil {
					continue
				}
				if _, err := session.Write(decoded); err != nil {
					return
				}
			case "resize":
				limit := uint(h.cfg.MaxTerminalDimension)
				if msg.Rows == 0 || msg.Cols == 0 || msg.Rows > limit || msg.Cols > limit {
					log.Warn("shell resize out of range", "rows", msg.Rows, "cols", msg.Cols)
					continue
				}
				if err := session.Resize(ctx, msg.Rows, msg.Cols); err != nil {
					log.Warn("shell resize failed", "error", err)
				}
			}
		}
	}()

	wg.Wait()
	log.Info("shell closed")
}

// writeShellMessage sends msg as one JSON text frame.
func writeShellMessage(ctx context.Context, conn *websocket.Conn, msg shellMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, data)
}
