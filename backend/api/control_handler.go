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

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/session"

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
// (management.download_chunk_bytes) is the frame size of every download and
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
	out := mapSlice(summaries, toProtoSummary)
	return connect.NewResponse(&heraclesv1.ListResponse{Summaries: out}), nil
}

// Build builds a scenario's node images and forwards its events to the client until
// building is done, ending the stream with why it failed, or the client disconnects.
func (h *ControlHandler) Build(ctx context.Context, req *connect.Request[heraclesv1.BuildRequest], stream *connect.ServerStream[heraclesv1.Event]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	progress, err := h.control.Build(ctx, id)
	if err != nil {
		return mapControlError(err)
	}
	return relayProgress(ctx, progress, stream)
}

// Deploy starts a scenario and forwards its events to the client until its startup
// ends, ending the stream with why it failed, or the client disconnects.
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

// Destroy stops a scenario, running or starting, and forwards its teardown events to
// the client, ending the stream with what was left on the host, if anything.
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

// Pause freezes every node of a running scenario in place.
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

// Resume thaws every node of a paused scenario.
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

// Status reports a scenario's phase and, while it is deployed, its run and nodes.
func (h *ControlHandler) Status(ctx context.Context, req *connect.Request[heraclesv1.StatusRequest]) (*connect.Response[heraclesv1.StatusResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	st, err := h.control.Status(ctx, id)
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(toProtoStatus(st)), nil
}

// Events streams a deployed scenario's events, from the first of its deploy, until
// it stops or the client disconnects.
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

// ConditionLink changes, on a running or paused scenario's wired link, what the frames
// leaving and arriving at the named endpoint are subjected to.
func (h *ControlHandler) ConditionLink(ctx context.Context, req *connect.Request[heraclesv1.ConditionLinkRequest]) (*connect.Response[heraclesv1.ConditionLinkResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	iface, err := requiredField("iface", req.Msg.GetIface())
	if err != nil {
		return nil, err
	}
	// An unset direction is left as it is, an empty one lifted
	direction := func(c *heraclesv1.LinkConditioning) *schema.Conditioning {
		if c == nil {
			return nil
		}
		v := fromProtoConditioning(c)
		return &v
	}
	if err := h.control.ConditionLink(ctx, id, node, iface, direction(req.Msg.GetOutbound()), direction(req.Msg.GetInbound())); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.ConditionLinkResponse{}), nil
}

// ReadSignals returns signals of a running scenario as they are at one instant.
func (h *ControlHandler) ReadSignals(ctx context.Context, req *connect.Request[heraclesv1.ReadSignalsRequest]) (*connect.Response[heraclesv1.ReadSignalsResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	signals, err := h.control.ReadSignals(ctx, id, req.Msg.GetSignalIds())
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(toProtoSignals(signals)), nil
}

// RestartNode starts one node's container in a running scenario again.
func (h *ControlHandler) RestartNode(ctx context.Context, req *connect.Request[heraclesv1.RestartNodeRequest]) (*connect.Response[heraclesv1.RestartNodeResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	if err := h.control.RestartNode(ctx, id, node); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.RestartNodeResponse{}), nil
}

// StopNode stops one node's container in a running scenario.
func (h *ControlHandler) StopNode(ctx context.Context, req *connect.Request[heraclesv1.StopNodeRequest]) (*connect.Response[heraclesv1.StopNodeResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	if err := h.control.StopNode(ctx, id, node); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.StopNodeResponse{}), nil
}

// ResetNode starts one node of a running scenario again from its image.
func (h *ControlHandler) ResetNode(ctx context.Context, req *connect.Request[heraclesv1.ResetNodeRequest]) (*connect.Response[heraclesv1.ResetNodeResponse], error) {
	id, node, err := scenarioAndNode(req.Msg.GetScenarioId(), req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	if err := h.control.ResetNode(ctx, id, node); err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.ResetNodeResponse{}), nil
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
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return scenarioID(raw)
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

// relayProgress forwards p's events onto stream until they end, then ends the stream
// with the failure p ended with: mapped as a unary answer is when it is one this API
// names, and Internal for any other, whatever it wraps, since a file that is missing
// or a wait that is over in the background says nothing about the request.
func relayProgress(ctx context.Context, p orchestration.Progress, stream streamSender[heraclesv1.Event]) error {
	if err := relay(ctx, p.Events, stream, toProtoEvent); err != nil {
		return err
	}
	err := p.Err()
	if err == nil {
		return nil
	}
	if cerr := dependencyError(err); cerr != nil {
		return cerr
	}
	if code, _, ok := controlErrors.find(err); ok {
		return connect.NewError(code, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// controlErrors maps the Control sentinels to their Connect code.
var controlErrors = refusals[struct{}]{
	{err: session.ErrNotRunning, code: connect.CodeNotFound},
	{err: session.ErrNodeNotFound, code: connect.CodeNotFound},
	{err: session.ErrSignalNotFound, code: connect.CodeNotFound},
	{err: session.ErrLinkNotFound, code: connect.CodeNotFound},
	{err: observer.ErrRunNotFound, code: connect.CodeNotFound},
	{err: observer.ErrFileNotFound, code: connect.CodeNotFound},
	{err: orchestration.ErrDeployLogNotFound, code: connect.CodeNotFound},
	{err: orchestration.ErrScenarioNotFound, code: connect.CodeNotFound},
	{err: session.ErrAlreadyRunning, code: connect.CodeAlreadyExists},
	{err: session.ErrWrongPhase, code: connect.CodeFailedPrecondition},
	{err: session.ErrNoContainer, code: connect.CodeFailedPrecondition},
	{err: orchestration.ErrNotDeployable, code: connect.CodeFailedPrecondition},
	{err: session.ErrHardwareNode, code: connect.CodeFailedPrecondition},
	{err: session.ErrLinkNotWired, code: connect.CodeFailedPrecondition},
	{err: session.ErrNotAVMNode, code: connect.CodeFailedPrecondition},
	{err: orchestration.ErrRunInProgress, code: connect.CodeFailedPrecondition},
	{err: session.ErrDockerRefused, code: connect.CodeFailedPrecondition},
	{err: orchestration.ErrDeployInProgress, code: connect.CodeFailedPrecondition},
	{err: orchestration.ErrShuttingDown, code: connect.CodeUnavailable},
	{err: session.ErrVMNotReady, code: connect.CodeUnavailable},
	{err: session.ErrVMMonitorBusy, code: connect.CodeUnavailable},
	{err: management.ErrInvalidScenarioID, code: connect.CodeInvalidArgument},
	{err: session.ErrInvalidConditioning, code: connect.CodeInvalidArgument},
	{err: orchestration.ErrNothingToDelete, code: connect.CodeInvalidArgument},
}

// mapControlError maps a Control error to its Connect error.
func mapControlError(err error) *connect.Error {
	return serviceError(err, controlErrors)
}

// dependencyError returns the Connect error for a failure to reach
// something the backend depends on: Unavailable with a
// DependencyUnavailable detail naming it, which an Unavailable from
// anything in front of the backend never carries. It is nil for any other
// error.
func dependencyError(err error) *connect.Error {
	if !errors.Is(err, session.ErrDockerUnreachable) {
		return nil
	}
	return detailedError(connect.CodeUnavailable, err, &heraclesv1.DependencyUnavailable{Dependency: heraclesv1.Dependency_DEPENDENCY_DOCKER})
}

// phases maps a scenario's lifecycle stage to the wire's.
var phases = map[session.Phase]heraclesv1.Phase{
	session.PhaseStarting: heraclesv1.Phase_PHASE_STARTING,
	session.PhaseRunning:  heraclesv1.Phase_PHASE_RUNNING,
	session.PhasePaused:   heraclesv1.Phase_PHASE_PAUSED,
	session.PhaseStopping: heraclesv1.Phase_PHASE_STOPPING,
	session.PhaseStopped:  heraclesv1.Phase_PHASE_STOPPED,
	session.PhaseFailed:   heraclesv1.Phase_PHASE_FAILED,
}

// toProtoSummary maps a Control summary onto its proto message.
func toProtoSummary(s session.Summary) *heraclesv1.Summary {
	types := mapSlice(s.NodeTypes, func(tc session.NodeTypeCount) *heraclesv1.NodeTypeCount {
		return &heraclesv1.NodeTypeCount{Type: tc.Type, Category: tc.Category, Count: clampInt32(tc.Count)}
	})
	// A zero time is an unknown one: leave the timestamp unset
	var updatedAt *timestamppb.Timestamp
	if !s.UpdatedAt.IsZero() {
		updatedAt = timestamppb.New(s.UpdatedAt)
	}
	return &heraclesv1.Summary{
		Id:               s.ID,
		LinkCount:        clampInt32(s.LinkCount),
		Name:             s.Name,
		Description:      s.Description,
		Icon:             s.Icon,
		Revision:         s.Revision,
		GithubRepository: toProtoRemoteRepository(s.GitHubRepository),
		NodeTypes:        types,
		Phase:            phases[s.Phase],
		Failure:          s.Failure,
		LoadError:        s.LoadError,
		UpdatedAt:        updatedAt,
	}
}

// toProtoMetrics maps a Control node-metrics snapshot onto its proto message.
func toProtoMetrics(m session.NodeMetrics) *heraclesv1.NodeMetrics {
	return &heraclesv1.NodeMetrics{
		Node:          m.Node,
		CpuPercent:    m.CPUPercent,
		MemBytes:      m.MemBytes,
		MemLimitBytes: m.MemLimitBytes,
		UptimeSeconds: m.UptimeSeconds,
	}
}

// toProtoSignals maps the signals read, by id, onto their proto message.
func toProtoSignals(signals map[string]session.Signal) *heraclesv1.ReadSignalsResponse {
	out := make(map[string]*heraclesv1.SignalValue, len(signals))
	for id, s := range signals {
		out[id] = &heraclesv1.SignalValue{Value: s.Value, Seq: s.Seq, Writer: s.Writer}
	}
	return &heraclesv1.ReadSignalsResponse{Signals: out}
}

// toProtoStatus maps a Control status snapshot onto its proto message.
func toProtoStatus(s session.Status) *heraclesv1.StatusResponse {
	nodes := mapSlice(s.Nodes, func(n session.NodeStatus) *heraclesv1.NodeStatus {
		return &heraclesv1.NodeStatus{
			Name:     n.Name,
			Image:    n.Image,
			State:    n.State,
			Health:   n.Health,
			ExitCode: clampInt32(n.ExitCode),
			Ip:       n.IP,
		}
	})
	links := mapSlice(s.Links, func(l session.LinkState) *heraclesv1.LinkState {
		return &heraclesv1.LinkState{Deployed: toProtoLink(l.Deployed), Current: toProtoLink(l.Current)}
	})
	return &heraclesv1.StatusResponse{Phase: phases[s.Phase], Failure: s.Failure, RunId: s.RunID, Nodes: nodes, Links: links}
}

// toProtoEvent maps a Control event onto its proto message: the message
// bare, the level, component and attributes as fields.
func toProtoEvent(e events.Event) *heraclesv1.Event {
	attrs := make([]*heraclesv1.EventAttr, len(e.Attrs))
	for i, a := range e.Attrs {
		attrs[i] = &heraclesv1.EventAttr{Key: a.Key, Value: a.Value}
	}
	return &heraclesv1.Event{
		Time:      timestamppb.New(e.Time),
		Level:     toProtoEventLevel(e.Level),
		Component: e.Component,
		Message:   e.Message,
		Attrs:     attrs,
	}
}

// toProtoEventLevel maps an event's level onto the wire's severities.
func toProtoEventLevel(level slog.Level) heraclesv1.EventLevel {
	switch {
	case level >= slog.LevelError:
		return heraclesv1.EventLevel_EVENT_LEVEL_ERROR
	case level >= slog.LevelWarn:
		return heraclesv1.EventLevel_EVENT_LEVEL_WARN
	default:
		return heraclesv1.EventLevel_EVENT_LEVEL_INFO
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

// RemoveDockerResource removes one host resource by id.
func (h *ControlHandler) RemoveDockerResource(ctx context.Context, req *connect.Request[heraclesv1.RemoveDockerResourceRequest]) (*connect.Response[heraclesv1.RemoveDockerResourceResponse], error) {
	kind, ok := dockerKinds[req.Msg.GetKind()]
	if !ok || kind == orchestration.DockerBuildCache {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("no single resource of kind %v can be removed", req.Msg.GetKind()))
	}
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := h.control.RemoveDockerResource(ctx, kind, id); err != nil {
		return nil, mapControlError(err)
	}
	logging.FromContext(ctx, h.logger).Info("docker resource removed", "kind", kind, "id", id)
	return connect.NewResponse(&heraclesv1.RemoveDockerResourceResponse{}), nil
}

// DownloadDeployLog streams the events of a scenario's last deploy to the client.
func (h *ControlHandler) DownloadDeployLog(ctx context.Context, req *connect.Request[heraclesv1.DownloadDeployLogRequest], stream *connect.ServerStream[heraclesv1.Event]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	log, err := h.control.DownloadDeployLog(ctx, id)
	if err != nil {
		return mapControlError(err)
	}
	for _, e := range log {
		if err := stream.Send(toProtoEvent(e)); err != nil {
			return err
		}
	}
	return nil
}

// ListObservedRuns lists the observer runs of one scenario, or of every
// scenario when none is named, newest first; a run id keeps only that run.
func (h *ControlHandler) ListObservedRuns(ctx context.Context, req *connect.Request[heraclesv1.ListObservedRunsRequest]) (*connect.Response[heraclesv1.ListObservedRunsResponse], error) {
	id, err := optionalScenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	runs, err := h.control.ListObservedRuns(ctx, id, req.Msg.GetRunId())
	if err != nil {
		return nil, mapControlError(err)
	}
	return connect.NewResponse(&heraclesv1.ListObservedRunsResponse{Runs: mapSlice(runs, toProtoObservedRun)}), nil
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
	for _, a := range r.NodeActions {
		msg.NodeActions = append(msg.NodeActions, &heraclesv1.NodeAction{
			Node:   a.Node,
			Action: a.Action,
			Start:  timestamppb.New(a.Start),
			End:    optionalTime(a.End),
			Error:  a.Error,
		})
	}
	for _, p := range r.Pauses {
		msg.Pauses = append(msg.Pauses, &heraclesv1.PauseInterval{Start: timestamppb.New(p.Start), End: optionalTime(p.End), Error: p.Error})
	}
	for _, c := range r.ConditioningChanges {
		msg.ConditioningChanges = append(msg.ConditioningChanges, &heraclesv1.ConditioningChange{
			Node:     c.Node,
			Iface:    c.Iface,
			Outbound: toProtoConditioning(schema.Conditioning(c.Outbound)),
			Inbound:  toProtoConditioning(schema.Conditioning(c.Inbound)),
			At:       timestamppb.New(c.At),
		})
	}
	return msg
}

// optionalTime maps a time to the wire, unset for nil.
func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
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
	return sendChunks(rc, h.chunkBytes, mapControlError, func(chunk []byte) error {
		return stream.Send(&heraclesv1.DownloadObservedFileResponse{Chunk: chunk})
	})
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
	return sendChunks(rc, h.chunkBytes, mapControlError, func(chunk []byte) error {
		return stream.Send(&heraclesv1.DownloadObservedRunResponse{Chunk: chunk})
	})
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
func (h *ControlHandler) GetConfig(context.Context, *connect.Request[heraclesv1.GetConfigRequest]) (*connect.Response[heraclesv1.GetConfigResponse], error) {
	return connect.NewResponse(&heraclesv1.GetConfigResponse{Config: toProtoConfigView(h.control.GetConfig())}), nil
}

// PutConfig edits the backend's configuration. A refused edit (unknown path,
// unparsable value, invalid result) is InvalidArgument; only a failure to
// save the validated file (ErrConfigSaveFailed) is Internal.
func (h *ControlHandler) PutConfig(ctx context.Context, req *connect.Request[heraclesv1.PutConfigRequest]) (*connect.Response[heraclesv1.PutConfigResponse], error) {
	lists := make(map[string][]string, len(req.Msg.GetListUpdates()))
	for path, l := range req.Msg.GetListUpdates() {
		lists[path] = l.GetItems()
	}
	view, err := h.control.PutConfig(ctx, req.Msg.GetUpdates(), lists, req.Msg.GetRemovals())
	if errors.Is(err, orchestration.ErrConfigSaveFailed) {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	logging.FromContext(ctx, h.logger).Info("config updated", "keys", slices.Sorted(maps.Keys(req.Msg.GetUpdates())), "list_keys", slices.Sorted(maps.Keys(lists)), "removals", req.Msg.GetRemovals())
	return connect.NewResponse(&heraclesv1.PutConfigResponse{Config: toProtoConfigView(view)}), nil
}
