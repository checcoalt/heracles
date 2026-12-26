//go:build e2e

// Package e2e drives a real heracles backend process through its public
// wire API only: the Connect clients generated from proto/ and the shell and
// display WebSocket endpoints. e2e/harness builds, starts and stops the
// process. Run it with `go test -tags=e2e ./...` as root (docs/modules/e2e.md).
package e2e

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestMain runs the suite and removes the binary the harness built.
func TestMain(m *testing.M) {
	os.Exit(harness.Run(m))
}

// alpineImage is the image of the suite's plain nodes: small and quick to
// pull.
var alpineImage = &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Ref{Ref: "alpine:3.20"}}

// alpineNode is a plain node named name, on alpineImage, with ifaces. It has
// no type, so it sets everything itself.
func alpineNode(name string, ifaces ...*heraclesv1.Interface) *heraclesv1.Node {
	return &heraclesv1.Node{
		Name:       name,
		Runtime:    "image",
		Image:      alpineImage,
		Cmd:        []string{"sleep", "infinity"},
		Interfaces: ifaces,
	}
}

// createScenario creates an empty scenario id and registers its teardown.
func createScenario(t *testing.T, srv *harness.Server, id string) {
	t.Helper()
	if _, err := srv.Management.CreateScenario(context.Background(), connect.NewRequest(&heraclesv1.CreateScenarioRequest{ScenarioId: id})); err != nil {
		t.Fatalf("CreateScenario(%s): %v", id, err)
	}
	t.Cleanup(func() { teardownScenario(srv, id) })
}

// putTopology replaces scenario id's topology at its current revision.
func putTopology(t *testing.T, srv *harness.Server, id string, topology *heraclesv1.Topology) {
	t.Helper()
	if _, err := srv.Management.PutTopology(context.Background(), connect.NewRequest(&heraclesv1.PutTopologyRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: topology,
	})); err != nil {
		t.Fatalf("PutTopology(%s): %v", id, err)
	}
}

// deploy deploys scenario id at its current revision, recording a run, and
// fails t on an error event or a stream error.
func deploy(t *testing.T, srv *harness.Server, id string) {
	t.Helper()
	stream, err := srv.Control.Deploy(context.Background(), connect.NewRequest(&heraclesv1.DeployRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Record: true,
	}))
	if err != nil {
		t.Fatalf("Deploy(%s): %v", id, err)
	}
	drainEvents(t, "Deploy", stream)
}

// deployTopology creates scenario id with topology, deploys it and
// registers its teardown.
func deployTopology(t *testing.T, srv *harness.Server, id string, topology *heraclesv1.Topology) {
	t.Helper()
	createScenario(t, srv, id)
	putTopology(t, srv, id, topology)
	deploy(t, srv, id)
}

// destroy destroys running scenario id and fails t on an error event or a
// stream error.
func destroy(t *testing.T, srv *harness.Server, id string) {
	t.Helper()
	stream, err := srv.Control.Destroy(context.Background(), connect.NewRequest(&heraclesv1.DestroyRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("Destroy(%s): %v", id, err)
	}
	drainEvents(t, "Destroy", stream)
}

// teardownScenario destroys and deletes scenario id, best effort, for a
// cleanup: a scenario already gone, or never deployed, is no failure.
func teardownScenario(srv *harness.Server, id string) {
	ctx := context.Background()
	_ = streamErr(srv.Control.Destroy(ctx, connect.NewRequest(&heraclesv1.DestroyRequest{ScenarioId: id})))
	_, _ = srv.Management.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: bestEffortRevision(srv, id)}))
}

// drainEvents reads a Deploy, Destroy or Build stream to its end and fails
// t on an error event or a stream error.
func drainEvents(t *testing.T, method string, stream *connect.ServerStreamForClient[heraclesv1.Event]) {
	t.Helper()
	for stream.Receive() {
		ev := stream.Msg()
		if ev.GetLevel() == heraclesv1.EventLevel_EVENT_LEVEL_ERROR {
			t.Fatalf("%s: error event: %s", method, ev.GetMessage())
		}
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("%s: stream: %v", method, err)
	}
}

// streamErr drains a server stream opened with err and returns what ended
// it: the error opening it, the stream's error, or nil.
func streamErr[T any](stream *connect.ServerStreamForClient[T], err error) error {
	if err != nil {
		return err
	}
	for stream.Receive() {
		_ = stream.Msg()
	}
	return stream.Err()
}

// dialWS opens a WebSocket to url sending header, and returns the
// handshake's HTTP status, 0 without a response; it closes the response
// body.
func dialWS(ctx context.Context, url string, header http.Header) (*websocket.Conn, int, error) {
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: header})
	if resp == nil {
		return conn, 0, err
	}
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	return conn, resp.StatusCode, err
}

// requireCode fails t unless err carries code.
func requireCode(t *testing.T, what string, err error, code connect.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s succeeded, want %v", what, code)
	}
	if got := connect.CodeOf(err); got != code {
		t.Fatalf("%s = %v, want %v", what, err, code)
	}
}

// errorDetail returns err's first detail of type T, or T's zero value when
// it carries none; it fails t when err is not a Connect error.
func errorDetail[T proto.Message](t *testing.T, err error) T {
	t.Helper()
	var zero T
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		t.Fatalf("error %v is not a Connect error", err)
	}
	for _, d := range cerr.Details() {
		msg, derr := d.Value()
		if derr != nil {
			t.Fatalf("decode error detail: %v", derr)
		}
		if v, ok := msg.(T); ok {
			return v
		}
	}
	return zero
}

// download returns the content of one file of a run.
func download(t *testing.T, srv *harness.Server, id, runID, path string) []byte {
	t.Helper()
	stream, err := srv.Control.DownloadObservedFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadObservedFileRequest{ScenarioId: id, RunId: runID, Path: path}))
	if err != nil {
		t.Fatalf("DownloadObservedFile(%s): %v", path, err)
	}
	var content []byte
	for stream.Receive() {
		content = append(content, stream.Msg().GetChunk()...)
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("DownloadObservedFile(%s): %v", path, err)
	}
	return content
}

// save returns the file a page of the backend's own site downloads from address under
// /download/, which must be named name.
func save(t *testing.T, srv *harness.Server, address, name string) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.BaseURL+"/download/"+address, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("download %s: %v", address, err)
	}
	defer func() { _ = resp.Body.Close() }()
	content, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Disposition") != "attachment; filename="+name {
		t.Fatalf("download %s = %s %v, %d bytes, %v; want %s", address, resp.Status, resp.Header, len(content), err, name)
	}
	return content
}

// currentRunID returns the id of running scenario id's run, as Status reports it.
func currentRunID(t *testing.T, srv *harness.Server, id string) string {
	t.Helper()
	status, err := srv.Control.Status(context.Background(), connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("Status(%s): %v", id, err)
	}
	if status.Msg.GetRunId() == "" {
		t.Fatalf("Status(%s) has no run id, want the deploy's recorded run", id)
	}
	return status.Msg.GetRunId()
}

// tryTemplate does what a chapter's "Try it yourself" does, creating
// scenario id from template, then deploys it and registers its teardown.
func tryTemplate(t *testing.T, srv *harness.Server, id, template string) {
	t.Helper()
	if _, err := srv.Management.CreateScenario(context.Background(), connect.NewRequest(&heraclesv1.CreateScenarioRequest{
		ScenarioId: id, Name: id, Template: template,
	})); err != nil {
		t.Fatalf("CreateScenario from template %q: %v", template, err)
	}
	t.Cleanup(func() { teardownScenario(srv, id) })
	deploy(t, srv, id)
}

// waitFor polls check every interval until it reports done or timeout
// passes, and returns whether it was done.
func waitFor(timeout, interval time.Duration, check func() bool) bool {
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(interval) {
		if check() {
			return true
		}
	}
	return false
}

// signalValue reads signal's current value in scenario id.
func signalValue(t *testing.T, srv *harness.Server, id, signal string) *heraclesv1.SignalValue {
	t.Helper()
	resp, err := srv.Control.ReadSignals(context.Background(), connect.NewRequest(&heraclesv1.ReadSignalsRequest{ScenarioId: id, SignalIds: []string{signal}}))
	if err != nil {
		t.Fatalf("ReadSignals(%s): %v", signal, err)
	}
	return resp.Msg.GetSignals()[signal]
}

// waitSignal waits up to timeout for signal in scenario id to satisfy ok,
// failing the test with the last value otherwise.
func waitSignal(t *testing.T, srv *harness.Server, id, signal string, timeout time.Duration, ok func(float64) bool) {
	t.Helper()
	var last *heraclesv1.SignalValue
	if !waitFor(timeout, 500*time.Millisecond, func() bool {
		last = signalValue(t, srv, id, signal)
		return last.GetSeq() > 0 && ok(last.GetValue())
	}) {
		t.Fatalf("%s never met the expected value: last %+v", signal, last)
	}
}

// near reports a function that accepts a value within tolerance of want.
func near(want, tolerance float64) func(float64) bool {
	return func(v float64) bool { return math.Abs(v-want) < tolerance }
}

// nodeLog returns node's whole log.
func nodeLog(t *testing.T, srv *harness.Server, id, node string) string {
	t.Helper()
	stream, err := srv.Control.Logs(context.Background(), connect.NewRequest(&heraclesv1.LogsRequest{ScenarioId: id, Node: node}))
	if err != nil {
		t.Fatalf("Logs(%s): %v", node, err)
	}
	var sb strings.Builder
	for stream.Receive() {
		sb.Write(stream.Msg().GetChunk())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("Logs(%s): %v", node, err)
	}
	return sb.String()
}

// pingOK and pingLost are the summaries of a ping every probe of which was
// answered, and of one none of which was ("0% packet loss" alone would also
// match "100% packet loss").
const (
	pingOK   = ", 0% packet loss"
	pingLost = "100% packet loss"
)
