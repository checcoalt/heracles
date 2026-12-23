// Package api is the backend's network boundary (L4): the Connect services
// of proto/, the node WebSockets and the static frontend. A handler
// validates the request, calls the orchestration service behind it and
// encodes the result; it holds no lifecycle logic. The interceptor of
// HandlerOptions gives each request a logger in its context and logs a
// failure once; a handler logs a change's success at INFO.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ControlHandler serves the ControlService contract over an
// orchestration.Control.
type ControlHandler struct {
	control    orchestration.Control
	chunkBytes int
	logger     *slog.Logger
}

// NewControlHandler builds a handler over the given control plane. chunkBytes
// (management.export_chunk_bytes) is the frame size of every download and
// the longest log line sent whole.
func NewControlHandler(control orchestration.Control, chunkBytes int, logger *slog.Logger) *ControlHandler {
	return &ControlHandler{control: control, chunkBytes: chunkBytes, logger: logging.WithComponent(logger, "api")}
}

// ControlHandler implements the generated Connect server interface.
var _ heraclesv1connect.ControlServiceHandler = (*ControlHandler)(nil)

// List returns a summary of every available scenario.
func (h *ControlHandler) List(ctx context.Context, _ *connect.Request[heraclesv1.ListRequest]) (*connect.Response[heraclesv1.ListResponse], error) {
	summaries, err := h.control.List(ctx)
	if err != nil {
		return nil, mapControlError(err)
	}
	out := make([]*heraclesv1.Summary, 0, len(summaries))
	for _, s := range summaries {
		out = append(out, toProtoSummary(s))
	}
	return connect.NewResponse(&heraclesv1.ListResponse{Summaries: out}), nil
}

// Build builds a scenario's node images and forwards its progress events to the
// client until building is done or the client disconnects; a build the
// Docker daemon's absence failed ends the stream with that error.
func (h *ControlHandler) Build(ctx context.Context, req *connect.Request[heraclesv1.BuildRequest], stream *connect.ServerStream[heraclesv1.Event]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	progress, err := h.control.Build(ctx, id, req.Msg.GetExpectedRevision())
	if err != nil {
		return mapControlError(err)
	}
	return relayProgress(ctx, progress, stream)
}

// Deploy starts a scenario and forwards its lifecycle events to the client until
// its startup ends or the client disconnects; a startup the Docker daemon's
// absence failed ends the stream with that error.
func (h *ControlHandler) Deploy(ctx context.Context, req *connect.Request[heraclesv1.DeployRequest], stream *connect.ServerStream[heraclesv1.Event]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	progress, err := h.control.Deploy(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetRecord())
	if err != nil {
		return mapControlError(err)
	}
	return relayProgress(ctx, progress, stream)
}

// Destroy stops a running scenario and forwards its teardown events to the
// client; a teardown the Docker daemon's absence failed ends the stream with
// that error.
func (h *ControlHandler) Destroy(ctx context.Context, req *connect.Request[heraclesv1.DestroyRequest], stream *connect.ServerStream[heraclesv1.Event]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	progress, err := h.control.Destroy(ctx, id)
	if err != nil {
		return mapControlError(err)
	}
	return relayProgress(ctx, progress, stream)
}

// Pause stops every node's container in a running scenario without releasing
// its links, wireless radios, or medium.
func (h *ControlHandler) Pause(ctx context.Context, req *connect.Request[heraclesv1.PauseRequest]) (*connect.Response[heraclesv1.PauseResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.control.Pause(ctx, id); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.PauseResponse{}), nil
}

// Resume restarts every node's container in a paused scenario, bringing it
// back to running.
func (h *ControlHandler) Resume(ctx context.Context, req *connect.Request[heraclesv1.ResumeRequest]) (*connect.Response[heraclesv1.ResumeResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.control.Resume(ctx, id); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.ResumeResponse{}), nil
}

// Status reports a scenario's current snapshot. A scenario that is not
// running is an answer here, an empty-phase snapshot, not an error: a
// polling client cannot know in advance whether it is deployed.
func (h *ControlHandler) Status(ctx context.Context, req *connect.Request[heraclesv1.StatusRequest]) (*connect.Response[heraclesv1.StatusResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	st, err := h.control.Status(ctx, id)
	if errors.Is(err, orchestration.ErrNotRunning) {
		return connect.NewResponse(toProtoStatus(orchestration.Status{ScenarioID: id})), nil
	}
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(toProtoStatus(st)), nil
}

// Events streams a running scenario's runtime events until it stops or the
// client disconnects.
func (h *ControlHandler) Events(ctx context.Context, req *connect.Request[heraclesv1.EventsRequest], stream *connect.ServerStream[heraclesv1.Event]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	events, err := h.control.Events(ctx, id)
	if err != nil {
		return mapControlError(err)
	}
	return relay(ctx, events, stream, toProtoEvent)
}

// Logs streams one node's container logs to the client until the logs end (when
// not following), the client disconnects, or an error occurs.
func (h *ControlHandler) Logs(ctx context.Context, req *connect.Request[heraclesv1.LogsRequest], stream *connect.ServerStream[heraclesv1.LogLine]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	node, err := requiredField("node", req.Msg.GetNode())
	if err != nil {
		return err
	}
	rc, err := h.control.Logs(ctx, id, node, req.Msg.GetFollow(), int(req.Msg.GetTail()))
	if err != nil {
		return mapControlError(err)
	}
	return forwardLogs(ctx, rc, h.chunkBytes, stream)
}

// Metrics reports one node's observed resource usage.
func (h *ControlHandler) Metrics(ctx context.Context, req *connect.Request[heraclesv1.MetricsRequest]) (*connect.Response[heraclesv1.NodeMetrics], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	m, err := h.control.Metrics(ctx, id, node)
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(toProtoMetrics(m)), nil
}

// LinkDiagnostics reports one endpoint's kernel packet counters for a wired
// or wireless link in a running scenario.
func (h *ControlHandler) LinkDiagnostics(ctx context.Context, req *connect.Request[heraclesv1.LinkDiagnosticsRequest]) (*connect.Response[heraclesv1.LinkDiagnosticsResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	iface := strings.TrimSpace(req.Msg.GetIface())
	if iface == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("iface is required"))
	}
	d, err := h.control.LinkDiagnostics(ctx, id, node, iface)
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(toProtoLinkDiagnostics(d)), nil
}

// ConditionLink changes, on a running scenario's wired link, what the frames
// leaving and arriving at the named endpoint are subjected to.
func (h *ControlHandler) ConditionLink(ctx context.Context, req *connect.Request[heraclesv1.ConditionLinkRequest]) (*connect.Response[heraclesv1.ConditionLinkResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	iface := strings.TrimSpace(req.Msg.GetIface())
	if iface == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("iface is required"))
	}
	outbound := fromProtoConditioning(req.Msg.GetOutbound())
	inbound := fromProtoConditioning(req.Msg.GetInbound())
	if err := h.control.ConditionLink(ctx, id, node, iface, outbound, inbound); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.ConditionLinkResponse{}), nil
}

// SignalDiagnostics reports an electrical signal's current value
// in a running scenario.
func (h *ControlHandler) SignalDiagnostics(ctx context.Context, req *connect.Request[heraclesv1.SignalDiagnosticsRequest]) (*connect.Response[heraclesv1.SignalDiagnosticsResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	signalID := strings.TrimSpace(req.Msg.GetSignalId())
	if signalID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("signal_id is required"))
	}
	d, err := h.control.SignalDiagnostics(ctx, id, signalID)
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(toProtoSignalDiagnostics(d)), nil
}

// Health reports the backend's readiness checks.
func (h *ControlHandler) Health(ctx context.Context, _ *connect.Request[heraclesv1.HealthRequest]) (*connect.Response[heraclesv1.HealthResponse], error) {
	checks, err := h.control.Health(ctx)
	if err != nil {
		return nil, mapControlError(err)
	}
	out := make([]*heraclesv1.Check, 0, len(checks))
	for _, c := range checks {
		out = append(out, toProtoCheck(c))
	}
	return connect.NewResponse(&heraclesv1.HealthResponse{Checks: out}), nil
}

// RestartNode restarts one node's container in a running scenario.
func (h *ControlHandler) RestartNode(ctx context.Context, req *connect.Request[heraclesv1.RestartNodeRequest]) (*connect.Response[heraclesv1.RestartNodeResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	if err := h.control.RestartNode(ctx, id, node); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("node restarted", "scenario_id", id, "node", node)
	return connect.NewResponse(&heraclesv1.RestartNodeResponse{}), nil
}

// StopNode stops one node's container in a running scenario without removing it.
func (h *ControlHandler) StopNode(ctx context.Context, req *connect.Request[heraclesv1.StopNodeRequest]) (*connect.Response[heraclesv1.StopNodeResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	if err := h.control.StopNode(ctx, id, node); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("node stopped", "scenario_id", id, "node", node)
	return connect.NewResponse(&heraclesv1.StopNodeResponse{}), nil
}

// RemoveNode stops, removes, and rebuilds one node's container in a running
// scenario, re-wiring only the links that touch it.
func (h *ControlHandler) RemoveNode(ctx context.Context, req *connect.Request[heraclesv1.RemoveNodeRequest]) (*connect.Response[heraclesv1.RemoveNodeResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	if err := h.control.RemoveNode(ctx, id, node); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.RemoveNodeResponse{}), nil
}

// Snapshot saves a vm node's full running guest state under a name, for a
// later RestoreSnapshot.
func (h *ControlHandler) Snapshot(ctx context.Context, req *connect.Request[heraclesv1.SnapshotRequest]) (*connect.Response[heraclesv1.SnapshotResponse], error) {
	id, node, name, err := scenarioNodeAndName(req.Msg.GetScenarioId(), req.Msg.GetNode(), req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	if err := h.control.Snapshot(ctx, id, node, name); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("snapshot taken", "scenario_id", id, "node", node, "name", name)
	return connect.NewResponse(&heraclesv1.SnapshotResponse{}), nil
}

// RestoreSnapshot loads a vm node's snapshot previously written by Snapshot.
func (h *ControlHandler) RestoreSnapshot(ctx context.Context, req *connect.Request[heraclesv1.RestoreSnapshotRequest]) (*connect.Response[heraclesv1.RestoreSnapshotResponse], error) {
	id, node, name, err := scenarioNodeAndName(req.Msg.GetScenarioId(), req.Msg.GetNode(), req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	if err := h.control.RestoreSnapshot(ctx, id, node, name); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("snapshot restored", "scenario_id", id, "node", node, "name", name)
	return connect.NewResponse(&heraclesv1.RestoreSnapshotResponse{}), nil
}

// ListSnapshots lists a vm node's snapshots, newest first.
func (h *ControlHandler) ListSnapshots(ctx context.Context, req *connect.Request[heraclesv1.ListSnapshotsRequest]) (*connect.Response[heraclesv1.ListSnapshotsResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	snapshots, err := h.control.ListSnapshots(ctx, id, node)
	if err != nil {
		return nil, mapControlError(err)
	}
	out := make([]*heraclesv1.SnapshotInfo, len(snapshots))
	for i, s := range snapshots {
		out[i] = &heraclesv1.SnapshotInfo{Name: s.Name, Taken: timestamppb.New(s.Taken), SizeBytes: s.SizeBytes}
	}
	return connect.NewResponse(&heraclesv1.ListSnapshotsResponse{Snapshots: out}), nil
}

// scenarioID trims a request's scenario id, InvalidArgument when empty or malformed.
func scenarioID(raw string) (string, error) {
	id, err := requiredField("scenario_id", raw)
	if err != nil {
		return "", err
	}
	if !orchestration.ValidScenarioID(id) {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid scenario_id %q", id))
	}
	return id, nil
}

// optionalScenarioID trims an optional scenario id, allowing empty while
// rejecting a non-empty malformed id as InvalidArgument.
func optionalScenarioID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", nil
	}
	if !orchestration.ValidScenarioID(id) {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid scenario_id %q", id))
	}
	return id, nil
}

// requiredField trims a request field named name, InvalidArgument when
// empty.
func requiredField(name, raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s is required", name))
	}
	return id, nil
}

// scenarioAndNode trims a request's scenario id and node name, the first
// empty one InvalidArgument.
func scenarioAndNode(rawID, rawNode string) (id, node string, err error) {
	if id, err = scenarioID(rawID); err != nil {
		return "", "", err
	}
	if node, err = requiredField("node", rawNode); err != nil {
		return "", "", err
	}
	return id, node, nil
}

// snapshotName trims a request's snapshot name and refuses, as
// InvalidArgument, one QEMU's monitor would not read as a single literal
// word: empty, holding a space or control character, or starting with a
// quote (the rule of qmp's checkSnapshotName); and one made only of digits,
// which QEMU would also match against snapshot ids.
func snapshotName(raw string) (string, error) {
	name, err := requiredField("name", raw)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(name, `"`) || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("snapshot name %q must be one word not starting with a quote", name))
	}
	// QEMU looks a name up among snapshot ids too, so "1" could replace or load snapshot id 1.
	if strings.Trim(name, "0123456789") == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("snapshot name %q is all digits; QEMU would match it against snapshot ids, so use a name with a letter", name))
	}
	return name, nil
}

// scenarioNodeAndName validates a request's scenario id, node name and
// snapshot name, the first invalid one InvalidArgument.
func scenarioNodeAndName(rawID, rawNode, rawName string) (id, node, name string, err error) {
	if id, node, err = scenarioAndNode(rawID, rawNode); err != nil {
		return "", "", "", err
	}
	if name, err = snapshotName(rawName); err != nil {
		return "", "", "", err
	}
	return id, node, name, nil
}

// relayProgress forwards p's events onto stream until they end, then ends
// the stream with the dependency failure p ended with, mapped as a unary
// answer is; any other outcome ends it cleanly, its events having said it.
func relayProgress(ctx context.Context, p orchestration.Progress, stream streamSender[heraclesv1.Event]) error {
	if err := relay(ctx, p.Events, stream, toProtoEvent); err != nil {
		return err
	}
	if err := p.Err(); err != nil {
		return mapControlError(err)
	}
	return nil
}

// mapControlError maps a Control error to its Connect error by sentinel,
// so the mapping survives rewording: a source refusal and an unreachable
// dependency with their details; an unrecognised error is Internal.
func mapControlError(err error) *connect.Error {
	if conflict := sourceConflictError(err); conflict != nil {
		return conflict
	}
	if unavailable := dependencyError(err); unavailable != nil {
		return unavailable
	}
	if cerr := contextError(err); cerr != nil {
		return cerr
	}
	switch {
	case errors.Is(err, orchestration.ErrNotRunning),
		errors.Is(err, orchestration.ErrNodeNotFound),
		errors.Is(err, orchestration.ErrSignalNotFound),
		errors.Is(err, orchestration.ErrLinkNotFound),
		errors.Is(err, orchestration.ErrObservedRunNotFound),
		errors.Is(err, orchestration.ErrObservedFileNotFound),
		errors.Is(err, orchestration.ErrDeployLogNotFound),
		errors.Is(err, orchestration.ErrScenarioNotFound):
		return connect.NewError(connect.CodeNotFound, sanitizeError(err))
	case errors.Is(err, orchestration.ErrAlreadyRunning):
		return connect.NewError(connect.CodeAlreadyExists, sanitizeError(err))
	case errors.Is(err, orchestration.ErrNotPaused),
		errors.Is(err, orchestration.ErrNotDeployable),
		errors.Is(err, orchestration.ErrWifiBusy),
		errors.Is(err, orchestration.ErrHardwareNode),
		errors.Is(err, orchestration.ErrLinkNotWired),
		errors.Is(err, orchestration.ErrNotAVMNode),
		errors.Is(err, orchestration.ErrRunInProgress),
		errors.Is(err, orchestration.ErrModelProxyDisabled),
		errors.Is(err, orchestration.ErrNotAnActor):
		return connect.NewError(connect.CodeFailedPrecondition, sanitizeError(err))
	case errors.Is(err, orchestration.ErrModelWatchOverflow):
		return connect.NewError(connect.CodeResourceExhausted, sanitizeError(err))
	case errors.Is(err, orchestration.ErrShuttingDown),
		errors.Is(err, orchestration.ErrVMNotReady),
		errors.Is(err, orchestration.ErrVMMonitorBusy):
		return connect.NewError(connect.CodeUnavailable, sanitizeError(err))
	case errors.Is(err, orchestration.ErrInvalidScenarioID),
		errors.Is(err, orchestration.ErrInvalidConditioning),
		errors.Is(err, orchestration.ErrNothingToDelete):
		return connect.NewError(connect.CodeInvalidArgument, sanitizeError(err))
	default:
		return connect.NewError(connect.CodeInternal, sanitizeError(err))
	}
}

// dependencyError returns the Connect error for a failure to reach
// something the backend depends on: Unavailable with a
// DependencyUnavailable detail naming it, which an Unavailable from
// anything in front of the backend never carries. It is nil for any other
// error.
func dependencyError(err error) *connect.Error {
	if !errors.Is(err, orchestration.ErrDockerUnreachable) {
		return nil
	}
	cerr := connect.NewError(connect.CodeUnavailable, err)
	if detail, detailErr := connect.NewErrorDetail(&heraclesv1.DependencyUnavailable{Dependency: heraclesv1.Dependency_DEPENDENCY_DOCKER}); detailErr == nil {
		cerr.AddDetail(detail)
	}
	return cerr
}

// toProtoSummary maps a Control summary onto its proto message.
func toProtoSummary(s orchestration.Summary) *heraclesv1.Summary {
	counts := make([]*heraclesv1.RuntimeCount, 0, len(s.RuntimeCounts))
	for _, rc := range s.RuntimeCounts {
		counts = append(counts, &heraclesv1.RuntimeCount{Runtime: rc.Runtime, Count: clampInt32(rc.Count)})
	}
	types := make([]*heraclesv1.NodeTypeCount, 0, len(s.NodeTypes))
	for _, tc := range s.NodeTypes {
		types = append(types, &heraclesv1.NodeTypeCount{Type: tc.Type, Category: tc.Category, Count: clampInt32(tc.Count)})
	}
	// A zero time is an unknown one: leave the timestamp unset
	var updatedAt *timestamppb.Timestamp
	if !s.UpdatedAt.IsZero() {
		updatedAt = timestamppb.New(s.UpdatedAt)
	}
	return &heraclesv1.Summary{
		Id:               s.ID,
		NodeCount:        clampInt32(s.NodeCount),
		LinkCount:        clampInt32(s.LinkCount),
		SignalCount:      clampInt32(s.SignalCount),
		Name:             s.Name,
		Description:      s.Description,
		Icon:             s.Icon,
		RuntimeCounts:    counts,
		Revision:         s.Revision,
		GithubRepository: toProtoRemoteRepository(s.GitHubRepository),
		NodeTypes:        types,
		Phase:            s.Phase,
		Failure:          s.Failure,
		UpdatedAt:        updatedAt,
	}
}

// toProtoMetrics maps a Control node-metrics snapshot onto its proto message.
func toProtoMetrics(m orchestration.NodeMetrics) *heraclesv1.NodeMetrics {
	return &heraclesv1.NodeMetrics{
		Node:          m.Node,
		CpuPercent:    m.CPUPercent,
		MemBytes:      m.MemBytes,
		MemLimitBytes: m.MemLimitBytes,
		NetRxBytes:    m.NetRxBytes,
		NetTxBytes:    m.NetTxBytes,
		UptimeSeconds: m.UptimeSeconds,
	}
}

// toProtoLinkDiagnostics maps a Control link-diagnostics sample onto its
// proto message.
func toProtoLinkDiagnostics(d orchestration.LinkDiagnostics) *heraclesv1.LinkDiagnosticsResponse {
	return &heraclesv1.LinkDiagnosticsResponse{
		TxPackets: d.TxPackets,
		RxPackets: d.RxPackets,
		TxDropped: d.TxDropped,
		RxDropped: d.RxDropped,
	}
}

// toProtoSignalDiagnostics maps a Control signal-diagnostics sample onto its
// proto message.
func toProtoSignalDiagnostics(d orchestration.SignalDiagnostics) *heraclesv1.SignalDiagnosticsResponse {
	return &heraclesv1.SignalDiagnosticsResponse{Value: d.Value, Seq: d.Seq}
}

// toProtoCheck maps a Control readiness check onto its proto message.
func toProtoCheck(c orchestration.Check) *heraclesv1.Check {
	return &heraclesv1.Check{Id: c.ID, Ok: c.OK, Detail: c.Detail}
}

// toProtoStatus maps a Control status snapshot onto its proto message.
func toProtoStatus(s orchestration.Status) *heraclesv1.StatusResponse {
	nodes := make([]*heraclesv1.NodeStatus, 0, len(s.Nodes))
	for _, n := range s.Nodes {
		nodes = append(nodes, &heraclesv1.NodeStatus{
			Name:     n.Name,
			Image:    n.Image,
			State:    n.State,
			Health:   n.Health,
			ExitCode: clampInt32(n.ExitCode),
			Ip:       n.IP,
		})
	}
	links := make([]*heraclesv1.LinkStatus, 0, len(s.Links))
	for _, l := range s.Links {
		links = append(links, &heraclesv1.LinkStatus{
			A: l.A,
			B: l.B,
		})
	}
	return &heraclesv1.StatusResponse{
		ScenarioId: s.ScenarioID,
		Phase:      s.Phase,
		RunId:      s.RunID,
		Nodes:      nodes,
		Links:      links,
	}
}

// toProtoEvent maps a Control event onto its proto message: the message
// bare, the level, component and attributes as fields.
func toProtoEvent(e orchestration.Event) *heraclesv1.Event {
	attrs := make([]*heraclesv1.EventAttr, len(e.Attrs))
	for i, a := range e.Attrs {
		attrs[i] = &heraclesv1.EventAttr{Key: a.Key, Value: a.Value}
	}
	return &heraclesv1.Event{
		Kind:      toProtoEventKind(e.Kind),
		Scenario:  e.Scenario,
		Message:   e.Message,
		Time:      timestamppb.New(e.Time),
		Level:     toProtoEventLevel(e.Level),
		Component: e.Component,
		Attrs:     attrs,
	}
}

// eventLevels maps the level names an event carries to the wire's levels.
var eventLevels = map[string]heraclesv1.EventLevel{
	"TRACE": heraclesv1.EventLevel_EVENT_LEVEL_TRACE,
	"DEBUG": heraclesv1.EventLevel_EVENT_LEVEL_DEBUG,
	"INFO":  heraclesv1.EventLevel_EVENT_LEVEL_INFO,
	"WARN":  heraclesv1.EventLevel_EVENT_LEVEL_WARN,
	"ERROR": heraclesv1.EventLevel_EVENT_LEVEL_ERROR,
}

// toProtoEventLevel maps an event's level name onto its wire level; a level
// between two names ("INFO+2") maps to the lower one, and an empty or
// unknown name to the unspecified level.
func toProtoEventLevel(level string) heraclesv1.EventLevel {
	name, _, _ := strings.Cut(level, "+")
	return eventLevels[name]
}

// toProtoEventKind maps a Control event severity onto its proto enum value.
func toProtoEventKind(k orchestration.EventKind) heraclesv1.EventKind {
	switch k {
	case orchestration.EventInfo:
		return heraclesv1.EventKind_EVENT_KIND_INFO
	case orchestration.EventWarning:
		return heraclesv1.EventKind_EVENT_KIND_WARNING
	case orchestration.EventError:
		return heraclesv1.EventKind_EVENT_KIND_ERROR
	default:
		return heraclesv1.EventKind_EVENT_KIND_UNSPECIFIED
	}
}

// ListDockerResources lists every host Docker resource, with sizes.
func (h *ControlHandler) ListDockerResources(ctx context.Context, _ *connect.Request[heraclesv1.ListDockerResourcesRequest]) (*connect.Response[heraclesv1.ListDockerResourcesResponse], error) {
	inv, err := h.control.ListDockerResources(ctx)
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(toProtoDockerInventory(inv)), nil
}

// dockerKinds maps the wire's resource kinds to orchestration's; the
// unspecified kind has no entry.
var dockerKinds = map[heraclesv1.DockerResourceKind]orchestration.DockerResourceKind{
	heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_CONTAINERS:  orchestration.DockerContainers,
	heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_IMAGES:      orchestration.DockerImages,
	heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_BUILD_CACHE: orchestration.DockerBuildCache,
	heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_VOLUMES:     orchestration.DockerVolumes,
	heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_NETWORKS:    orchestration.DockerNetworks,
}

// PruneDocker removes the unused host resources of one kind.
func (h *ControlHandler) PruneDocker(ctx context.Context, req *connect.Request[heraclesv1.PruneDockerRequest]) (*connect.Response[heraclesv1.PruneDockerResponse], error) {
	kind, ok := dockerKinds[req.Msg.GetKind()]
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown resource kind %v", req.Msg.GetKind()))
	}
	res, err := h.control.PruneDocker(ctx, kind)
	if err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("docker pruned", "kind", kind, "deleted", res.Deleted, "reclaimed_bytes", res.SpaceReclaimedBytes)
	return connect.NewResponse(&heraclesv1.PruneDockerResponse{
		Deleted:             clampInt32(res.Deleted),
		SpaceReclaimedBytes: clampToInt64(res.SpaceReclaimedBytes),
	}), nil
}

// RemoveDockerContainer force-removes one host container by id.
func (h *ControlHandler) RemoveDockerContainer(ctx context.Context, req *connect.Request[heraclesv1.RemoveDockerContainerRequest]) (*connect.Response[heraclesv1.RemoveDockerContainerResponse], error) {
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := h.control.RemoveDockerContainer(ctx, id); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("docker container removed", "id", id)
	return connect.NewResponse(&heraclesv1.RemoveDockerContainerResponse{}), nil
}

// RemoveDockerImage removes one host image by id.
func (h *ControlHandler) RemoveDockerImage(ctx context.Context, req *connect.Request[heraclesv1.RemoveDockerImageRequest]) (*connect.Response[heraclesv1.RemoveDockerImageResponse], error) {
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := h.control.RemoveDockerImage(ctx, id); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("docker image removed", "id", id)
	return connect.NewResponse(&heraclesv1.RemoveDockerImageResponse{}), nil
}

// RemoveDockerVolume removes one host volume by name.
func (h *ControlHandler) RemoveDockerVolume(ctx context.Context, req *connect.Request[heraclesv1.RemoveDockerVolumeRequest]) (*connect.Response[heraclesv1.RemoveDockerVolumeResponse], error) {
	name, err := requiredField("name", req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	if err := h.control.RemoveDockerVolume(ctx, name); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("docker volume removed", "name", name)
	return connect.NewResponse(&heraclesv1.RemoveDockerVolumeResponse{}), nil
}

// RemoveDockerNetwork removes one host network by id.
func (h *ControlHandler) RemoveDockerNetwork(ctx context.Context, req *connect.Request[heraclesv1.RemoveDockerNetworkRequest]) (*connect.Response[heraclesv1.RemoveDockerNetworkResponse], error) {
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := h.control.RemoveDockerNetwork(ctx, id); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("docker network removed", "id", id)
	return connect.NewResponse(&heraclesv1.RemoveDockerNetworkResponse{}), nil
}

// DownloadDeployLog streams a scenario's deploy log to the client in
// fixed-size chunks until it is fully sent or the client disconnects.
func (h *ControlHandler) DownloadDeployLog(ctx context.Context, req *connect.Request[heraclesv1.DownloadDeployLogRequest], stream *connect.ServerStream[heraclesv1.DownloadDeployLogResponse]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	rc, err := h.control.DownloadDeployLog(ctx, id)
	if err != nil {
		return mapControlError(err)
	}
	if err := sendChunks(rc, h.chunkBytes, func(chunk []byte, _ bool) error {
		return stream.Send(&heraclesv1.DownloadDeployLogResponse{Chunk: chunk})
	}); err != nil {
		return downloadError(err, mapControlError)
	}
	return nil
}

// ListObservedRuns lists the observer runs of one scenario, or of every
// scenario when none is named, newest first.
func (h *ControlHandler) ListObservedRuns(ctx context.Context, req *connect.Request[heraclesv1.ListObservedRunsRequest]) (*connect.Response[heraclesv1.ListObservedRunsResponse], error) {
	id, err := optionalScenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	runs, err := h.control.ListObservedRuns(ctx, id)
	if err != nil {
		return nil, mapControlError(err)
	}
	out := &heraclesv1.ListObservedRunsResponse{Runs: make([]*heraclesv1.ObservedRun, len(runs))}
	for i, r := range runs {
		out.Runs[i] = toProtoObservedRun(r)
	}
	return connect.NewResponse(out), nil
}

// toProtoObservedRun maps one observer run onto its proto message; a run
// with no closing leaves closed unset, one without a source identity source.
func toProtoObservedRun(r orchestration.ObservedRun) *heraclesv1.ObservedRun {
	msg := &heraclesv1.ObservedRun{
		ScenarioId:    r.Scenario,
		RunId:         r.ID,
		Revision:      r.Revision,
		Started:       timestamppb.New(r.Started),
		CloseReason:   string(r.CloseReason),
		InProgress:    r.InProgress,
		Truncated:     r.Truncated,
		Notes:         r.Notes,
		SizeBytes:     r.SizeBytes,
		FormatVersion: uint32(r.FormatVersion), // #nosec G115 -- a layout version is a small non-negative constant.
	}
	if !r.Closed.IsZero() {
		msg.Closed = timestamppb.New(r.Closed)
	}
	if r.Source != nil {
		msg.Source = &heraclesv1.ObservedSource{Tree: r.Source.Tree, Commit: r.Source.Commit, Clean: r.Source.Clean}
	}
	if r.Start != nil {
		msg.Start = &heraclesv1.ObservedStart{MonotonicNs: r.Start.Monotonic.Nanoseconds(), At: timestamppb.New(r.Start.At)}
	}
	for _, e := range r.NodeExits {
		msg.NodeExits = append(msg.NodeExits, &heraclesv1.NodeExit{
			Node:     e.Node,
			ExitCode: int32(e.ExitCode), // #nosec G115 -- a process exit status fits in 32 bits.
			At:       timestamppb.New(e.At),
		})
	}
	for _, c := range r.ConditioningChanges {
		msg.ConditioningChanges = append(msg.ConditioningChanges, &heraclesv1.ConditioningChange{
			Node:     c.Node,
			Iface:    c.Iface,
			Outbound: toProtoObservedConditioning(c.Outbound),
			Inbound:  toProtoObservedConditioning(c.Inbound),
			At:       timestamppb.New(c.At),
		})
	}
	return msg
}

// toProtoObservedConditioning translates one recorded direction to the
// wire, unset for a clean one.
func toProtoObservedConditioning(c orchestration.ObservedConditioning) *heraclesv1.LinkConditioning {
	return toProtoConditioning(schema.Conditioning{
		Delay:          c.Delay,
		Jitter:         c.Jitter,
		LossPercent:    c.LossPercent,
		CorruptPercent: c.CorruptPercent,
		RateBitsPerSec: c.RateBitsPerSec,
	})
}

// ListObservedFiles lists every file of one observer run.
func (h *ControlHandler) ListObservedFiles(ctx context.Context, req *connect.Request[heraclesv1.ListObservedFilesRequest]) (*connect.Response[heraclesv1.ListObservedFilesResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	files, err := h.control.ListObservedFiles(ctx, id, req.Msg.GetRunId())
	if err != nil {
		return nil, mapControlError(err)
	}
	out := &heraclesv1.ListObservedFilesResponse{Files: make([]*heraclesv1.ObservedFile, len(files))}
	for i, f := range files {
		out.Files[i] = &heraclesv1.ObservedFile{Path: f.Path, SizeBytes: f.SizeBytes}
	}
	return connect.NewResponse(out), nil
}

// DownloadObservedFile streams one file of an observer run to the client in
// fixed-size chunks.
func (h *ControlHandler) DownloadObservedFile(ctx context.Context, req *connect.Request[heraclesv1.DownloadObservedFileRequest], stream *connect.ServerStream[heraclesv1.DownloadObservedFileResponse]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	rc, err := h.control.DownloadObservedFile(ctx, id, req.Msg.GetRunId(), req.Msg.GetPath())
	if err != nil {
		return mapControlError(err)
	}
	if err := sendChunks(rc, h.chunkBytes, func(chunk []byte, _ bool) error {
		return stream.Send(&heraclesv1.DownloadObservedFileResponse{Chunk: chunk})
	}); err != nil {
		return downloadError(err, mapControlError)
	}
	return nil
}

// DownloadObservedRun streams one observer run's directory to the client as
// a gzip-compressed tar, in fixed-size chunks.
func (h *ControlHandler) DownloadObservedRun(ctx context.Context, req *connect.Request[heraclesv1.DownloadObservedRunRequest], stream *connect.ServerStream[heraclesv1.DownloadObservedRunResponse]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	rc, err := h.control.DownloadObservedRun(ctx, id, req.Msg.GetRunId())
	if err != nil {
		return mapControlError(err)
	}
	if err := sendChunks(rc, h.chunkBytes, func(chunk []byte, _ bool) error {
		return stream.Send(&heraclesv1.DownloadObservedRunResponse{Chunk: chunk})
	}); err != nil {
		return downloadError(err, mapControlError)
	}
	return nil
}

// DeleteObservedRuns deletes the named observer runs, or every run not in
// progress older than the given time.
func (h *ControlHandler) DeleteObservedRuns(ctx context.Context, req *connect.Request[heraclesv1.DeleteObservedRunsRequest]) (*connect.Response[heraclesv1.DeleteObservedRunsResponse], error) {
	refs := make([]orchestration.ObservedRunRef, len(req.Msg.GetRuns()))
	for i, r := range req.Msg.GetRuns() {
		id, err := scenarioID(r.GetScenarioId())
		if err != nil {
			return nil, err
		}
		refs[i] = orchestration.ObservedRunRef{Scenario: id, RunID: r.GetRunId()}
	}
	var olderThan time.Time
	if req.Msg.GetOlderThan() != nil {
		olderThan = req.Msg.GetOlderThan().AsTime()
	}
	deleted, freed, err := h.control.DeleteObservedRuns(ctx, refs, olderThan)
	if err != nil {
		return nil, mapControlError(err)
	}
	out := &heraclesv1.DeleteObservedRunsResponse{SpaceReclaimedBytes: freed, Deleted: make([]*heraclesv1.ObservedRunRef, len(deleted))}
	for i, r := range deleted {
		out.Deleted[i] = &heraclesv1.ObservedRunRef{ScenarioId: r.Scenario, RunId: r.RunID}
	}
	logging.FromContext(ctx, h.logger).Info("observed runs deleted", "runs", len(deleted), "reclaimed_bytes", freed)
	return connect.NewResponse(out), nil
}

// GetConfig returns the backend's saved configuration and the running one.
func (h *ControlHandler) GetConfig(ctx context.Context, _ *connect.Request[heraclesv1.GetConfigRequest]) (*connect.Response[heraclesv1.GetConfigResponse], error) {
	view, err := h.control.GetConfig(ctx)
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.GetConfigResponse{
		Config:  toProtoResolvedConfig(view.Saved),
		Running: toProtoResolvedConfig(view.Running),
	}), nil
}

// PutConfig edits the backend's configuration. A refused edit (unknown path,
// unparsable value, invalid result) is InvalidArgument; only a failure to
// save the validated file (ErrConfigSaveFailed) is Internal.
func (h *ControlHandler) PutConfig(ctx context.Context, req *connect.Request[heraclesv1.PutConfigRequest]) (*connect.Response[heraclesv1.PutConfigResponse], error) {
	lists := make(map[string][]string, len(req.Msg.GetListUpdates()))
	for path, l := range req.Msg.GetListUpdates() {
		lists[path] = l.GetItems()
	}
	cfg, err := h.control.PutConfig(ctx, req.Msg.GetUpdates(), lists, req.Msg.GetRemovals())
	if errors.Is(err, orchestration.ErrConfigSaveFailed) {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	logging.FromContext(ctx, h.logger).Info("config updated", "keys", slices.Sorted(maps.Keys(req.Msg.GetUpdates())), "list_keys", slices.Sorted(maps.Keys(lists)), "removals", req.Msg.GetRemovals())
	return connect.NewResponse(&heraclesv1.PutConfigResponse{
		Config: toProtoResolvedConfig(cfg),
	}), nil
}
