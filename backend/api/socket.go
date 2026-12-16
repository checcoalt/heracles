package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"heracles/backend/config"
	"heracles/backend/orchestration"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
)

// globSpecial are the characters coder/websocket's path.Match would read as
// a pattern in an origin ("[::1]" is a character class otherwise).
var globSpecial = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`)

// ShellOpener opens a node's interactive shell; orchestration.Control
// satisfies it.
type ShellOpener interface {
	Shell(ctx context.Context, scenarioID, node string) (orchestration.ShellSession, error)
}

// DisplayOpener opens a vm node's display; orchestration.Control satisfies it.
type DisplayOpener interface {
	Display(ctx context.Context, scenarioID, node string) (orchestration.ShellSession, error)
}

// socketOrigins returns the cross-origin pages allowed to open a node
// WebSocket besides the server's own: the CORS origin and every allowed
// origin, escaped so each matches only itself. Same-host pages always pass.
func socketOrigins(a config.API) []string {
	origins, _ := a.AllowedOriginSet()
	if a.CORSOrigin != "" {
		origins = append(origins, a.CORSOrigin)
	}
	for i, o := range origins {
		origins[i] = globSpecial.Replace(o)
	}
	return origins
}

// logSocketFailure logs a node WebSocket whose session (endpoint "shell"
// or "display") could not open: at ERROR when the backend is at fault, at
// WARN when the request was refused (a stopped scenario, an unknown node).
func logSocketFailure(log *slog.Logger, endpoint string, err error) {
	if mapControlError(err).Code() == connect.CodeInternal {
		log.Error("node session not opened", "endpoint", endpoint, "error", err)
		return
	}
	log.Warn("node session not opened", "endpoint", endpoint, "error", err)
}

// maxCloseReason is the longest reason a WebSocket close frame carries.
const maxCloseReason = 123

// closeReason is err's text cut to fit a close frame, which would
// otherwise be refused and sent without its reason.
func closeReason(err error) string {
	text := err.Error()
	if len(text) <= maxCloseReason {
		return text
	}
	return strings.ToValidUTF8(text[:maxCloseReason], "")
}

// acceptNodeSocket upgrades a request for one node's WebSocket, refusing a
// page whose origin is neither the server's own nor one of origins, and
// returns the connection with the scenario and node the path names. ok is
// false when the upgrade failed or the path lacked an id; the connection is
// then already answered.
func acceptNodeSocket(w http.ResponseWriter, r *http.Request, origins []string, logger *slog.Logger) (conn *websocket.Conn, scenarioID, node string, ok bool) {
	scenarioID = strings.TrimSpace(r.PathValue("scenario_id"))
	node = strings.TrimSpace(r.PathValue("node"))
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: origins})
	if err != nil {
		logger.Warn("refused node websocket", "path", r.URL.Path, "error", err)
		return nil, "", "", false
	}
	if scenarioID == "" || node == "" {
		logger.Warn("node websocket without scenario_id or node", "path", r.URL.Path)
		_ = conn.Close(websocket.StatusPolicyViolation, "scenario_id and node are required")
		return nil, "", "", false
	}
	return conn, scenarioID, node, true
}
