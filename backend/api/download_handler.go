package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strconv"
	"time"

	"heracles/backend/orchestration"
	"heracles/backend/orchestration/management"

	"connectrpc.com/connect"
)

// downloadPrefix is where every download lives: OriginPolicy tells one by it.
const downloadPrefix = "/download/"

// downloadHandler serves what a browser saves as a file, each from an address of its own,
// so the browser's download holds the bytes and outlives the page that starts it.
type downloadHandler struct {
	control    orchestration.Control
	mgmt       management.Management
	chunkBytes int
	requests   *requestLogging
}

// NewDownloadHandler returns the route and handler of the downloads, sent in writes of
// chunkBytes. OriginPolicy decides which pages may start one.
func NewDownloadHandler(control orchestration.Control, mgmt management.Management, chunkBytes int, logger *slog.Logger) (string, http.Handler) {
	h := &downloadHandler{control: control, mgmt: mgmt, chunkBytes: chunkBytes, requests: newRequestLogging(logger)}
	mux := http.NewServeMux()
	const scenario = "GET " + downloadPrefix + "scenarios/{scenario_id}/"
	mux.Handle(scenario+"archive", h.serve(h.scenarioArchive))
	mux.Handle(scenario+"file", h.serve(h.scenarioFile))
	mux.Handle(scenario+"nodes/{node}/log", h.serve(h.nodeLog))
	mux.Handle(scenario+"runs/{run_id}/archive", h.serve(h.runArchive))
	mux.Handle(scenario+"runs/{run_id}/file", h.serve(h.runFile))
	return downloadPrefix, mux
}

// openDownload opens what a request asks for: the name of the file it is saved as and its
// bytes, or the Connect error of a request that is refused.
type openDownload func(r *http.Request) (name string, body io.ReadCloser, err error)

// scenarioArchive opens a scenario's export, with its secrets only when include_secrets
// is true.
func (h *downloadHandler) scenarioArchive(r *http.Request) (string, io.ReadCloser, error) {
	id, err := scenarioID(r.PathValue("scenario_id"))
	if err != nil {
		return "", nil, err
	}
	secrets, err := strconv.ParseBool(queryOr(r, "include_secrets", "false"))
	if err != nil {
		return "", nil, connect.NewError(connect.CodeInvalidArgument, errors.New("include_secrets is neither true nor false"))
	}
	body, err := h.mgmt.Export(r.Context(), id, secrets)
	if err != nil {
		return "", nil, mapManagementError(err)
	}
	return id + ".tar.gz", body, nil
}

// scenarioFile opens the file of a scenario's src/files/ that path names.
func (h *downloadHandler) scenarioFile(r *http.Request) (string, io.ReadCloser, error) {
	id, err := scenarioID(r.PathValue("scenario_id"))
	if err != nil {
		return "", nil, err
	}
	file := r.URL.Query().Get("path")
	body, err := h.mgmt.DownloadScenarioFile(r.Context(), id, file)
	if err != nil {
		return "", nil, mapManagementError(err)
	}
	return path.Base(file), body, nil
}

// nodeLog opens a node's container log, only its last lines when tail is positive.
func (h *downloadHandler) nodeLog(r *http.Request) (string, io.ReadCloser, error) {
	id, node, err := scenarioAndNode(r.PathValue("scenario_id"), r.PathValue("node"))
	if err != nil {
		return "", nil, err
	}
	tail, err := strconv.ParseUint(queryOr(r, "tail", "0"), 10, 31)
	if err != nil {
		return "", nil, connect.NewError(connect.CodeInvalidArgument, errors.New("tail is not a number of lines"))
	}
	body, err := h.control.Logs(r.Context(), id, node, false, int(tail))
	if err != nil {
		return "", nil, mapControlError(err)
	}
	return node + ".log", body, nil
}

// runArchive opens an observed run whole, as a gzip-compressed tar.
func (h *downloadHandler) runArchive(r *http.Request) (string, io.ReadCloser, error) {
	id, run, err := scenarioAndRun(r.PathValue("scenario_id"), r.PathValue("run_id"))
	if err != nil {
		return "", nil, err
	}
	body, err := h.control.DownloadObservedRun(r.Context(), id, run)
	if err != nil {
		return "", nil, mapControlError(err)
	}
	return id + "-" + run + ".tar.gz", body, nil
}

// runFile opens the file of an observed run that path names.
func (h *downloadHandler) runFile(r *http.Request) (string, io.ReadCloser, error) {
	id, run, err := scenarioAndRun(r.PathValue("scenario_id"), r.PathValue("run_id"))
	if err != nil {
		return "", nil, err
	}
	file := r.URL.Query().Get("path")
	body, err := h.control.DownloadObservedFile(r.Context(), id, run, file, 0)
	if err != nil {
		return "", nil, mapControlError(err)
	}
	return path.Base(file), body, nil
}

// serve answers a request with the file open gives, logging a failure once. A failure
// before the first byte is a status with one line of text; a later one breaks the
// connection, so the browser never takes a truncated file for a whole one.
func (h *downloadHandler) serve(open openDownload) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := h.requests.begin(r.Context(), r.Pattern)
		started, err := h.send(w, r.WithContext(ctx), open)
		logOutcome(ctx, err)
		switch {
		case started && err != nil:
			panic(http.ErrAbortHandler)
		case err != nil:
			refuseDownload(w, err)
		}
	})
}

// send opens the file r asks for and writes it to w until its end, or until r's context
// ends. started tells whether any byte left; a HEAD request gets the headers alone.
func (h *downloadHandler) send(w http.ResponseWriter, r *http.Request, open openDownload) (started bool, err error) {
	name, body, err := open(r)
	if err != nil {
		return false, err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if r.Method == http.MethodHead {
		return false, body.Close()
	}
	// A write to a client that does not read waits for no context
	stop := context.AfterFunc(r.Context(), func() { _ = http.NewResponseController(w).SetWriteDeadline(time.Now()) })
	defer stop()
	err = sendChunks(body, h.chunkBytes, false, commonError, func(chunk []byte) error {
		started = true
		_, err := w.Write(chunk)
		return err
	})
	return started, err
}

// refuseDownload answers a download that did not start with the status of err's Connect
// code and its message.
func refuseDownload(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch connect.CodeOf(err) {
	case connect.CodeInvalidArgument:
		status = http.StatusBadRequest
	case connect.CodeNotFound:
		status = http.StatusNotFound
	case connect.CodeFailedPrecondition, connect.CodeAborted:
		status = http.StatusConflict
	case connect.CodeUnavailable:
		status = http.StatusServiceUnavailable
	default:
	}
	message := err.Error()
	if cerr := new(connect.Error); errors.As(err, &cerr) {
		message = cerr.Message()
	}
	w.Header().Del("Content-Disposition")
	http.Error(w, message, status)
}

// queryOr returns the query parameter name of r, or fallback when it has none.
func queryOr(r *http.Request, name, fallback string) string {
	if v := r.URL.Query().Get(name); v != "" {
		return v
	}
	return fallback
}
