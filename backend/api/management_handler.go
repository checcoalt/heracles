package api

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"

	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/schema"
	"heracles/backend/schema/render"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ManagementHandler serves the ManagementService contract over an
// orchestration.Management: downloads leave in chunkBytes frames, uploads
// arrive already chunked, one AppendUpload call per slice.
type ManagementHandler struct {
	mgmt       orchestration.Management
	chunkBytes int
	logger     *slog.Logger
}

// NewManagementHandler builds a handler over mgmt whose downloads leave in
// chunkBytes frames (management.export_chunk_bytes); logger is the fallback
// of its success lines.
func NewManagementHandler(mgmt orchestration.Management, chunkBytes int, logger *slog.Logger) *ManagementHandler {
	return &ManagementHandler{mgmt: mgmt, chunkBytes: chunkBytes, logger: logging.WithComponent(logger, "api")}
}

// ManagementHandler implements the generated Connect server interface.
var _ heraclesv1connect.ManagementServiceHandler = (*ManagementHandler)(nil)

// Export packages a scenario's source and streams the archive to the client in
// fixed-size chunks until it is fully sent or the client disconnects. The
// archive carries the stored secrets only when the request sets
// include_secrets.
func (h *ManagementHandler) Export(ctx context.Context, req *connect.Request[heraclesv1.ExportRequest], stream *connect.ServerStream[heraclesv1.ExportResponse]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	rc, err := h.mgmt.Export(ctx, id, req.Msg.GetIncludeSecrets())
	if err != nil {
		return mapManagementReadError(err)
	}
	return downloadError(sendChunks(rc, h.chunkBytes, func(chunk []byte, _ bool) error {
		return stream.Send(&heraclesv1.ExportResponse{Chunk: chunk})
	}), mapManagementReadError)
}

// BeginUpload opens an upload session for a scenario archive to import or a
// disk image for the vm/ library, whichever target the request sets.
func (h *ManagementHandler) BeginUpload(ctx context.Context, req *connect.Request[heraclesv1.BeginUploadRequest]) (*connect.Response[heraclesv1.BeginUploadResponse], error) {
	var (
		kind   orchestration.UploadKind
		target string
	)
	switch t := req.Msg.GetTarget().(type) {
	case *heraclesv1.BeginUploadRequest_ScenarioImport:
		id, err := scenarioID(t.ScenarioImport.GetScenarioId())
		if err != nil {
			return nil, err
		}
		kind, target = orchestration.UploadKindScenarioImport, id
	case *heraclesv1.BeginUploadRequest_VmImage:
		kind, target = orchestration.UploadKindVMImage, t.VmImage.GetName()
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("upload target is required"))
	}
	id, chunkBytes, err := h.mgmt.BeginUpload(ctx, kind, target)
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("upload begun", "upload_id", id, "target", target)
	return connect.NewResponse(&heraclesv1.BeginUploadResponse{UploadId: id, ChunkBytes: int64(chunkBytes)}), nil
}

// AppendUpload adds the next slice of a session's payload.
func (h *ManagementHandler) AppendUpload(ctx context.Context, req *connect.Request[heraclesv1.AppendUploadRequest]) (*connect.Response[heraclesv1.AppendUploadResponse], error) {
	received, err := h.mgmt.AppendUpload(ctx, req.Msg.GetUploadId(), req.Msg.GetOffset(), req.Msg.GetChunk())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	return connect.NewResponse(&heraclesv1.AppendUploadResponse{ReceivedBytes: received}), nil
}

// CommitUpload hands a session's whole payload to its target.
func (h *ManagementHandler) CommitUpload(ctx context.Context, req *connect.Request[heraclesv1.CommitUploadRequest]) (*connect.Response[heraclesv1.CommitUploadResponse], error) {
	if err := h.mgmt.CommitUpload(ctx, req.Msg.GetUploadId()); err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("upload committed", "upload_id", req.Msg.GetUploadId())
	return connect.NewResponse(&heraclesv1.CommitUploadResponse{}), nil
}

// AbortUpload drops a session and deletes the bytes it staged.
func (h *ManagementHandler) AbortUpload(ctx context.Context, req *connect.Request[heraclesv1.AbortUploadRequest]) (*connect.Response[heraclesv1.AbortUploadResponse], error) {
	if err := h.mgmt.AbortUpload(ctx, req.Msg.GetUploadId()); err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("upload aborted", "upload_id", req.Msg.GetUploadId())
	return connect.NewResponse(&heraclesv1.AbortUploadResponse{}), nil
}

// CreateScenario makes a new scenario, empty or from a tutorial template.
func (h *ManagementHandler) CreateScenario(ctx context.Context, req *connect.Request[heraclesv1.CreateScenarioRequest]) (*connect.Response[heraclesv1.CreateScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.CreateScenario(ctx, id, req.Msg.GetName(), req.Msg.GetDescription(), req.Msg.GetIcon(), req.Msg.GetTemplate())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario created", "scenario_id", id, "template", req.Msg.GetTemplate(), "revision", rev)
	return connect.NewResponse(&heraclesv1.CreateScenarioResponse{Revision: rev}), nil
}

// DuplicateScenario copies a scenario's sources, at the request's expected
// revision, as a new unlinked scenario without its stored secrets.
func (h *ManagementHandler) DuplicateScenario(ctx context.Context, req *connect.Request[heraclesv1.DuplicateScenarioRequest]) (*connect.Response[heraclesv1.DuplicateScenarioResponse], error) {
	source, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.DuplicateScenario(ctx, source, req.Msg.GetExpectedRevision(), id, req.Msg.GetName())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario duplicated", "scenario_id", id, "source", source, "revision", rev)
	return connect.NewResponse(&heraclesv1.DuplicateScenarioResponse{Revision: rev}), nil
}

// GetTopology reads a scenario's topology, its secrets included, and its
// revision.
func (h *ManagementHandler) GetTopology(ctx context.Context, req *connect.Request[heraclesv1.GetTopologyRequest]) (*connect.Response[heraclesv1.Topology], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	topo, rev, err := h.mgmt.GetTopology(ctx, id)
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	topology := toProtoTopology(topo)
	topology.Revision = rev
	return connect.NewResponse(topology), nil
}

// PutTopology validates and replaces a scenario's topology, provided the
// request's expected revision is current.
func (h *ManagementHandler) PutTopology(ctx context.Context, req *connect.Request[heraclesv1.PutTopologyRequest]) (*connect.Response[heraclesv1.PutTopologyResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	topo, err := fromProtoTopology(req.Msg.GetTopology())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	rev, err := h.mgmt.PutTopology(ctx, id, req.Msg.GetExpectedRevision(), topo)
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("topology saved", "scenario_id", id, "revision", rev)
	return connect.NewResponse(&heraclesv1.PutTopologyResponse{Revision: rev}), nil
}

// PreviewNetworkScript renders a network_device config into the script a
// deploy would write for it; it touches no scenario or session state.
func (h *ManagementHandler) PreviewNetworkScript(_ context.Context, req *connect.Request[heraclesv1.PreviewNetworkScriptRequest]) (*connect.Response[heraclesv1.PreviewNetworkScriptResponse], error) {
	config := fromProtoNetworkDevice(req.Msg.GetNetworkDevice())
	if config == nil {
		config = &schema.NetworkDeviceConfig{}
	}
	return connect.NewResponse(&heraclesv1.PreviewNetworkScriptResponse{Script: render.NetworkScript(config)}), nil
}

// Delete moves a scenario to the trash; the request names the caller's own
// editing session, if any, and for a linked scenario confirms an
// InspectRemoval token.
func (h *ManagementHandler) Delete(ctx context.Context, req *connect.Request[heraclesv1.DeleteRequest]) (*connect.Response[heraclesv1.DeleteResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.mgmt.Delete(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetRemovalToken(), req.Msg.GetEditingSession()); err != nil {
		return nil, mapManagementReadError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario deleted", "scenario_id", id)
	return connect.NewResponse(&heraclesv1.DeleteResponse{}), nil
}

// ListTrash lists the deleted scenarios, newest first.
func (h *ManagementHandler) ListTrash(ctx context.Context, _ *connect.Request[heraclesv1.ListTrashRequest]) (*connect.Response[heraclesv1.ListTrashResponse], error) {
	list, err := h.mgmt.ListTrash(ctx)
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	out := &heraclesv1.ListTrashResponse{}
	for _, t := range list {
		out.Scenarios = append(out.Scenarios, &heraclesv1.TrashedScenario{Name: t.Name, ScenarioId: t.Scenario, DeletedAt: timestamppb.New(t.DeletedAt)})
	}
	return connect.NewResponse(out), nil
}

// RestoreFromTrash brings a deleted scenario back under a free id.
func (h *ManagementHandler) RestoreFromTrash(ctx context.Context, req *connect.Request[heraclesv1.RestoreFromTrashRequest]) (*connect.Response[heraclesv1.RestoreFromTrashResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	revision, err := h.mgmt.RestoreFromTrash(ctx, req.Msg.GetName(), id)
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario restored", "scenario_id", id, "name", req.Msg.GetName())
	return connect.NewResponse(&heraclesv1.RestoreFromTrashResponse{Revision: revision}), nil
}

// PurgeFromTrash removes a deleted scenario for good.
func (h *ManagementHandler) PurgeFromTrash(ctx context.Context, req *connect.Request[heraclesv1.PurgeFromTrashRequest]) (*connect.Response[heraclesv1.PurgeFromTrashResponse], error) {
	if err := h.mgmt.PurgeFromTrash(ctx, req.Msg.GetName()); err != nil {
		return nil, mapManagementReadError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario purged", "name", req.Msg.GetName())
	return connect.NewResponse(&heraclesv1.PurgeFromTrashResponse{}), nil
}

// UpdateMetadata replaces a scenario's description and icon, provided the
// request's expected revision is current.
func (h *ManagementHandler) UpdateMetadata(ctx context.Context, req *connect.Request[heraclesv1.UpdateMetadataRequest]) (*connect.Response[heraclesv1.UpdateMetadataResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.UpdateMetadata(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetDescription(), req.Msg.GetIcon())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario metadata updated", "scenario_id", id, "revision", rev)
	return connect.NewResponse(&heraclesv1.UpdateMetadataResponse{Revision: rev}), nil
}

// ListNodeTypes returns every node type in the shared library, optionally
// scoped to one scenario.
func (h *ManagementHandler) ListNodeTypes(ctx context.Context, req *connect.Request[heraclesv1.ListNodeTypesRequest]) (*connect.Response[heraclesv1.ListNodeTypesResponse], error) {
	id, err := optionalScenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	types, err := h.mgmt.ListNodeTypes(ctx, id)
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	out := &heraclesv1.ListNodeTypesResponse{Types: make([]*heraclesv1.NodeType, len(types))}
	for i, t := range types {
		out.Types[i] = &heraclesv1.NodeType{
			Id:       t.ID,
			Category: t.Category,
			Node:     toProtoNode(t.Node),
			Catalog:  toProtoPackageCatalog(t.Catalog),
			Revision: t.Revision,
		}
	}
	return connect.NewResponse(out), nil
}

// WatchNodeTypes streams every node-type change relevant to the request's
// scenario until the client disconnects, deployed or not.
func (h *ManagementHandler) WatchNodeTypes(ctx context.Context, req *connect.Request[heraclesv1.WatchNodeTypesRequest], stream *connect.ServerStream[heraclesv1.NodeTypeChangedEvent]) error {
	id, err := optionalScenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	events, err := h.mgmt.WatchNodeTypes(ctx, id)
	if err != nil {
		return mapManagementReadError(err)
	}
	return relay(ctx, events, stream, func(ev orchestration.TypeChangedEvent) *heraclesv1.NodeTypeChangedEvent {
		return &heraclesv1.NodeTypeChangedEvent{TypeId: ev.TypeID, ScenarioId: ev.ScenarioID}
	})
}

// WatchScenario streams a scenario's source revisions, the current one
// first.
func (h *ManagementHandler) WatchScenario(ctx context.Context, req *connect.Request[heraclesv1.WatchScenarioRequest], stream *connect.ServerStream[heraclesv1.ScenarioChangedEvent]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	return h.watchScenario(ctx, id, stream)
}

// watchScenario relays the scenario's source changes onto stream. A send
// failure or the client's own cancellation ends the call unmapped; any other
// failure, a deletion included, is mapped.
func (h *ManagementHandler) watchScenario(ctx context.Context, id string, stream streamSender[heraclesv1.ScenarioChangedEvent]) error {
	var sendErr error
	err := h.mgmt.WatchScenario(ctx, id, func(change orchestration.SourceChange) error {
		sendErr = stream.Send(toProtoScenarioChange(change))
		return sendErr
	})
	switch {
	case err == nil:
		return nil
	case sendErr != nil && errors.Is(err, sendErr):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return mapManagementReadError(err)
}

// sourcePartsToProto lists the source areas in wire enum order.
var sourcePartsToProto = []struct {
	part  orchestration.SourcePart
	proto heraclesv1.ScenarioSourcePart
}{
	{orchestration.SourcePartDescriptor, heraclesv1.ScenarioSourcePart_SCENARIO_SOURCE_PART_DESCRIPTOR},
	{orchestration.SourcePartFiles, heraclesv1.ScenarioSourcePart_SCENARIO_SOURCE_PART_FILES},
	{orchestration.SourcePartNodeTypes, heraclesv1.ScenarioSourcePart_SCENARIO_SOURCE_PART_NODE_TYPES},
	{orchestration.SourcePartOther, heraclesv1.ScenarioSourcePart_SCENARIO_SOURCE_PART_OTHER},
}

// toProtoScenarioChange maps a source change onto its proto event.
func toProtoScenarioChange(change orchestration.SourceChange) *heraclesv1.ScenarioChangedEvent {
	ev := &heraclesv1.ScenarioChangedEvent{Revision: change.Revision}
	for _, p := range sourcePartsToProto {
		if change.Parts&p.part != 0 {
			ev.Parts = append(ev.Parts, p.proto)
		}
	}
	return ev
}

// packageEcosystemToProto maps schema.PackageEcosystem to its wire enum.
var packageEcosystemToProto = map[schema.PackageEcosystem]heraclesv1.PackageEcosystem{
	schema.PackageEcosystemApt: heraclesv1.PackageEcosystem_PACKAGE_ECOSYSTEM_APT,
	schema.PackageEcosystemPip: heraclesv1.PackageEcosystem_PACKAGE_ECOSYSTEM_PIP,
}

// toProtoPackageCatalog maps an orchestration package catalog to its proto form,
// preserving nil (a type with no catalog). Categories carry no packages --
// every apt/pip entry lives flattened in Entries, tagged by category id and
// ecosystem (see orchestration.PackageEntry).
func toProtoPackageCatalog(c *schema.PackageCatalog) *heraclesv1.PackageCatalog {
	if c == nil {
		return nil
	}
	cats := make([]*heraclesv1.PackageCategory, len(c.Categories))
	for i, cat := range c.Categories {
		cats[i] = &heraclesv1.PackageCategory{Id: cat.ID, Label: cat.Label}
	}
	entries := make([]*heraclesv1.PackageEntry, len(c.Entries))
	for i, e := range c.Entries {
		entries[i] = &heraclesv1.PackageEntry{
			Name:        e.Name,
			Category:    e.Category,
			Ecosystem:   packageEcosystemToProto[e.Ecosystem],
			Default:     e.Default,
			RequiresCap: toProtoCapabilities(e.RequiresCap),
		}
	}
	return &heraclesv1.PackageCatalog{Version: clampInt32(c.Version), Categories: cats, Entries: entries}
}

// CreateNodeType adds a user-authored node type to the shared library's
// custom category.
func (h *ManagementHandler) CreateNodeType(ctx context.Context, req *connect.Request[heraclesv1.CreateNodeTypeRequest]) (*connect.Response[heraclesv1.CreateNodeTypeResponse], error) {
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	node, err := fromProtoNode(req.Msg.GetNode())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := h.mgmt.CreateNodeType(ctx, id, node); err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("node type created", "id", id)
	return connect.NewResponse(&heraclesv1.CreateNodeTypeResponse{}), nil
}

// UpdateNodeType replaces a user-authored node type's definition, provided
// the request's expected revision is the type's current one.
func (h *ManagementHandler) UpdateNodeType(ctx context.Context, req *connect.Request[heraclesv1.UpdateNodeTypeRequest]) (*connect.Response[heraclesv1.UpdateNodeTypeResponse], error) {
	id, expected, err := nodeTypeAndRevision(req.Msg.GetId(), req.Msg.GetExpectedRevision())
	if err != nil {
		return nil, err
	}
	node, err := fromProtoNode(req.Msg.GetNode())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	rev, err := h.mgmt.UpdateNodeType(ctx, id, expected, node)
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("node type updated", "id", id, "revision", rev)
	return connect.NewResponse(&heraclesv1.UpdateNodeTypeResponse{Revision: rev}), nil
}

// RenderNodeType returns the YAML a save of the request's node type would
// store; it writes nothing.
func (h *ManagementHandler) RenderNodeType(ctx context.Context, req *connect.Request[heraclesv1.RenderNodeTypeRequest]) (*connect.Response[heraclesv1.RenderNodeTypeResponse], error) {
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	node, err := fromProtoNode(req.Msg.GetNode())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	yaml, err := h.mgmt.RenderNodeType(ctx, id, node)
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	return connect.NewResponse(&heraclesv1.RenderNodeTypeResponse{Yaml: yaml}), nil
}

// DeleteNodeType removes a user-authored node type from the custom category,
// provided the request's expected revision is the type's current one.
func (h *ManagementHandler) DeleteNodeType(ctx context.Context, req *connect.Request[heraclesv1.DeleteNodeTypeRequest]) (*connect.Response[heraclesv1.DeleteNodeTypeResponse], error) {
	id, expected, err := nodeTypeAndRevision(req.Msg.GetId(), req.Msg.GetExpectedRevision())
	if err != nil {
		return nil, err
	}
	if err := h.mgmt.DeleteNodeType(ctx, id, expected); err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("node type deleted", "id", id)
	return connect.NewResponse(&heraclesv1.DeleteNodeTypeResponse{}), nil
}

// ListProtocolTypes returns every protocol descriptor in the shared library.
func (h *ManagementHandler) ListProtocolTypes(ctx context.Context, _ *connect.Request[heraclesv1.ListProtocolTypesRequest]) (*connect.Response[heraclesv1.ListProtocolTypesResponse], error) {
	types, err := h.mgmt.ListProtocolTypes(ctx)
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	out := &heraclesv1.ListProtocolTypesResponse{Types: make([]*heraclesv1.ProtocolType, len(types))}
	for i, t := range types {
		out.Types[i] = toProtoProtocolType(t)
	}
	return connect.NewResponse(out), nil
}

// GetScenarioFile reads one authored script file's content.
func (h *ManagementHandler) GetScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.GetScenarioFileRequest]) (*connect.Response[heraclesv1.GetScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	content, rev, err := h.mgmt.GetScenarioFile(ctx, id, req.Msg.GetPath())
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	return connect.NewResponse(&heraclesv1.GetScenarioFileResponse{Content: content, Revision: rev}), nil
}

// PutScenarioFile writes one authored script file's content.
func (h *ManagementHandler) PutScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.PutScenarioFileRequest]) (*connect.Response[heraclesv1.PutScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.PutScenarioFile(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetPath(), req.Msg.GetContent())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario file saved", "scenario_id", id, "path", req.Msg.GetPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.PutScenarioFileResponse{Revision: rev}), nil
}

// DownloadScenarioFile streams one file's raw bytes back from a scenario's
// src/files/ in fixed-size chunks, the binary counterpart to GetScenarioFile
// -- same chunking loop as Export. The first message carries the source
// revision the file was opened at; an empty file is still one message.
func (h *ManagementHandler) DownloadScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.DownloadScenarioFileRequest], stream *connect.ServerStream[heraclesv1.DownloadScenarioFileResponse]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	rc, rev, err := h.mgmt.DownloadScenarioFile(ctx, id, req.Msg.GetPath())
	if err != nil {
		return mapManagementReadError(err)
	}
	return downloadError(sendChunks(rc, h.chunkBytes, func(chunk []byte, first bool) error {
		msg := &heraclesv1.DownloadScenarioFileResponse{Chunk: chunk}
		if first {
			msg.Revision = rev
		}
		return stream.Send(msg)
	}), mapManagementReadError)
}

// nodeTypeAndRevision reads the id and expected revision a node-type edit
// must carry: a type is only ever changed against the revision the editor
// last read.
func nodeTypeAndRevision(rawID, rawRevision string) (id, revision string, err error) {
	if id, err = requiredField("id", rawID); err != nil {
		return "", "", err
	}
	if revision, err = requiredField("expected_revision", rawRevision); err != nil {
		return "", "", err
	}
	return id, revision, nil
}

// ListScenarioFiles lists every file and directory under a scenario's
// src/files/.
func (h *ManagementHandler) ListScenarioFiles(ctx context.Context, req *connect.Request[heraclesv1.ListScenarioFilesRequest]) (*connect.Response[heraclesv1.ListScenarioFilesResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	entries, rev, err := h.mgmt.ListScenarioFiles(ctx, id)
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	out := &heraclesv1.ListScenarioFilesResponse{Entries: make([]*heraclesv1.ScenarioFileEntry, len(entries)), Revision: rev}
	for i, e := range entries {
		out.Entries[i] = &heraclesv1.ScenarioFileEntry{Path: e.Path, IsDir: e.IsDir, SizeBytes: e.SizeBytes}
	}
	return connect.NewResponse(out), nil
}

// ListOpenPlcVariables lists the located variables of a compiled OpenPLC
// program in a scenario's src/files/; a file that is not one is
// InvalidArgument.
func (h *ManagementHandler) ListOpenPlcVariables(ctx context.Context, req *connect.Request[heraclesv1.ListOpenPlcVariablesRequest]) (*connect.Response[heraclesv1.ListOpenPlcVariablesResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	vars, err := h.mgmt.ListOpenPLCVariables(ctx, id, req.Msg.GetPath())
	if err != nil {
		if errors.Is(err, orchestration.ErrNotOpenPLCProgram) || errors.Is(err, orchestration.ErrOpenPLCCompile) {
			return nil, mapManagementError(err, connect.CodeInvalidArgument)
		}
		return nil, mapManagementReadError(err)
	}
	out := &heraclesv1.ListOpenPlcVariablesResponse{Variables: make([]*heraclesv1.OpenPlcVariable, len(vars))}
	for i, v := range vars {
		out.Variables[i] = &heraclesv1.OpenPlcVariable{Name: v.Name, Address: v.Address, Type: v.Type, Supported: v.Supported(), Reason: v.Reason}
	}
	return connect.NewResponse(out), nil
}

// signalDirectionToProto maps a node signal's direction to the wire.
var signalDirectionToProto = map[orchestration.SignalDirection]heraclesv1.SignalDirection{
	orchestration.SignalDirectionInput:  heraclesv1.SignalDirection_SIGNAL_DIRECTION_INPUT,
	orchestration.SignalDirectionOutput: heraclesv1.SignalDirection_SIGNAL_DIRECTION_OUTPUT,
	orchestration.SignalDirectionMemory: heraclesv1.SignalDirection_SIGNAL_DIRECTION_MEMORY,
}

// ListNodeSignals returns the signals a node declares in its code, or those
// of every node when the request names none. A node the scenario lacks is
// NotFound; code that does not say is FailedPrecondition for one node, and
// that node's error among all.
func (h *ManagementHandler) ListNodeSignals(ctx context.Context, req *connect.Request[heraclesv1.ListNodeSignalsRequest]) (*connect.Response[heraclesv1.ListNodeSignalsResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	out := &heraclesv1.ListNodeSignalsResponse{}
	if req.Msg.GetNode() == "" {
		nodes, err := h.mgmt.ListAllSignals(ctx, id)
		if err != nil {
			return nil, mapManagementReadError(err)
		}
		for _, n := range nodes {
			ns := &heraclesv1.NodeSignals{Node: n.Node, Signals: toProtoNodeSignals(n.Signals)}
			if n.Err != nil {
				ns.Error = n.Err.Error()
			}
			out.Nodes = append(out.Nodes, ns)
		}
		return connect.NewResponse(out), nil
	}
	signals, err := h.mgmt.ListNodeSignals(ctx, id, req.Msg.GetNode())
	switch {
	case errors.Is(err, orchestration.ErrNodeSignals):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, orchestration.ErrNodeNotInScenario):
		return nil, connect.NewError(connect.CodeNotFound, err)
	case err != nil:
		return nil, mapManagementReadError(err)
	}
	out.Signals = toProtoNodeSignals(signals)
	return connect.NewResponse(out), nil
}

// toProtoNodeSignals maps a node's signals onto their proto messages.
func toProtoNodeSignals(signals []orchestration.NodeSignal) []*heraclesv1.NodeSignal {
	out := make([]*heraclesv1.NodeSignal, len(signals))
	for i, s := range signals {
		out[i] = &heraclesv1.NodeSignal{
			Name:      s.Name,
			Direction: signalDirectionToProto[s.Direction],
			Address:   s.Address,
			Type:      s.Type,
			Source:    s.Source,
		}
	}
	return out
}

// UploadScenarioFile stores one file under a scenario's src/files/. A unary
// call, not streamed -- see the proto's own note on why a browser client
// cannot send a streaming request body for this RPC.
func (h *ManagementHandler) UploadScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.UploadScenarioFileRequest]) (*connect.Response[heraclesv1.UploadScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.UploadScenarioFile(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetPath(), bytes.NewReader(req.Msg.GetContent()))
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario file uploaded", "scenario_id", id, "path", req.Msg.GetPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.UploadScenarioFileResponse{Revision: rev}), nil
}

// DeleteScenarioFile removes one file, or one empty directory, from a
// scenario's src/files/.
func (h *ManagementHandler) DeleteScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.DeleteScenarioFileRequest]) (*connect.Response[heraclesv1.DeleteScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.DeleteScenarioFile(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetPath())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario file deleted", "scenario_id", id, "path", req.Msg.GetPath())
	return connect.NewResponse(&heraclesv1.DeleteScenarioFileResponse{Revision: rev}), nil
}

// MakeScenarioDirectory creates one empty directory under a scenario's
// src/files/.
func (h *ManagementHandler) MakeScenarioDirectory(ctx context.Context, req *connect.Request[heraclesv1.MakeScenarioDirectoryRequest]) (*connect.Response[heraclesv1.MakeScenarioDirectoryResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.MakeScenarioDirectory(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetPath())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario directory created", "scenario_id", id, "path", req.Msg.GetPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.MakeScenarioDirectoryResponse{Revision: rev}), nil
}

// RenameScenarioFile moves one file or directory under a scenario's
// src/files/ from its old path to a new one.
func (h *ManagementHandler) RenameScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.RenameScenarioFileRequest]) (*connect.Response[heraclesv1.RenameScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.RenameScenarioFile(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetOldPath(), req.Msg.GetNewPath())
	if err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("scenario file renamed", "scenario_id", id, "from", req.Msg.GetOldPath(), "to", req.Msg.GetNewPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.RenameScenarioFileResponse{Revision: rev}), nil
}

// vmImageUserKindToProto maps what uses a disk image to its wire enum.
var vmImageUserKindToProto = map[orchestration.VMImageUserKind]heraclesv1.VMImageUserKind{
	orchestration.VMImageUserNodeType: heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_NODE_TYPE,
	orchestration.VMImageUserScenario: heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_SCENARIO,
}

// vmImageFormatToProto maps a vm image's format to its wire enum.
var vmImageFormatToProto = map[orchestration.VMImageFormat]heraclesv1.VMImageFormat{
	orchestration.VMImageFormatUnknown: heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_UNKNOWN,
	orchestration.VMImageFormatQcow2:   heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_QCOW2,
	orchestration.VMImageFormatELF:     heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_ELF,
	orchestration.VMImageFormatISO:     heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_ISO,
	orchestration.VMImageFormatRaw:     heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_RAW,
	orchestration.VMImageFormatVMDK:    heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_VMDK,
	orchestration.VMImageFormatVDI:     heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_VDI,
	orchestration.VMImageFormatVHDX:    heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_VHDX,
	orchestration.VMImageFormatGzip:    heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_GZIP,
	orchestration.VMImageFormatXZ:      heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_XZ,
	orchestration.VMImageFormatZstd:    heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_ZSTD,
	orchestration.VMImageFormatLinux:   heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_LINUX_KERNEL,
}

// vmImageRoleToProto maps a use of a vm image to its wire enum.
var vmImageRoleToProto = map[orchestration.VMImageRole]heraclesv1.VMImageRole{
	orchestration.VMImageRoleDisk:   heraclesv1.VMImageRole_VM_IMAGE_ROLE_DISK,
	orchestration.VMImageRoleKernel: heraclesv1.VMImageRole_VM_IMAGE_ROLE_KERNEL,
	orchestration.VMImageRoleUSB:    heraclesv1.VMImageRole_VM_IMAGE_ROLE_USB,
}

// vmImageFixToProto maps a vm image's fix to its wire enum; no fix is the
// unspecified value.
var vmImageFixToProto = map[orchestration.VMImageFix]heraclesv1.VMImageFix{
	orchestration.VMImageFixConvert:    heraclesv1.VMImageFix_VM_IMAGE_FIX_CONVERT,
	orchestration.VMImageFixFlatten:    heraclesv1.VMImageFix_VM_IMAGE_FIX_FLATTEN,
	orchestration.VMImageFixDecompress: heraclesv1.VMImageFix_VM_IMAGE_FIX_DECOMPRESS,
}

// vmImageToProto converts one library image to its wire message.
func vmImageToProto(img orchestration.VMImage) *heraclesv1.VMImage {
	users := make([]*heraclesv1.VMImageUser, len(img.UsedBy))
	for i, u := range img.UsedBy {
		users[i] = &heraclesv1.VMImageUser{Kind: vmImageUserKindToProto[u.Kind], Id: u.ID, Name: u.Name}
	}
	var roles []heraclesv1.VMImageRole
	for _, r := range img.UsableAs {
		roles = append(roles, vmImageRoleToProto[r])
	}
	return &heraclesv1.VMImage{
		Name:             img.Name,
		SizeBytes:        img.SizeBytes,
		ModifiedAt:       timestamppb.New(img.ModifiedAt),
		UsedBy:           users,
		Format:           vmImageFormatToProto[img.Format],
		FormatText:       img.FormatText,
		VirtualSizeBytes: clampToInt64(img.VirtualBytes),
		UsableAs:         roles,
		Problem:          img.Problem,
		Fix:              vmImageFixToProto[img.Fix],
		Unreadable:       img.Unreadable,
	}
}

// InspectVMImage returns the verdict on a file before it is uploaded, from
// its first bytes, and whether the library can take it under its name.
func (h *ManagementHandler) InspectVMImage(ctx context.Context, req *connect.Request[heraclesv1.InspectVMImageRequest]) (*connect.Response[heraclesv1.InspectVMImageResponse], error) {
	name := req.Msg.GetName()
	verdict, err := h.mgmt.InspectVMImage(ctx, name, req.Msg.GetHeader())
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	image := vmImageToProto(orchestration.VMImage{Name: name, Info: verdict.Info})
	// No file is stored yet, so there is no modification time to send
	image.ModifiedAt = nil
	return connect.NewResponse(&heraclesv1.InspectVMImageResponse{
		Image:       image,
		NameProblem: verdict.NameProblem,
		NameTaken:   verdict.NameTaken,
	}), nil
}

// ListVMImages returns every disk image in the shared vm/ library with what
// it is, what it can be used as and its users, then the library's folder,
// disk size and free space, the upload size limit and the host's KVM.
func (h *ManagementHandler) ListVMImages(ctx context.Context, _ *connect.Request[heraclesv1.ListVMImagesRequest]) (*connect.Response[heraclesv1.ListVMImagesResponse], error) {
	listing, err := h.mgmt.ListVMImages(ctx)
	if err != nil {
		return nil, mapManagementReadError(err)
	}
	out := &heraclesv1.ListVMImagesResponse{
		Images:         make([]*heraclesv1.VMImage, len(listing.Images)),
		FreeBytes:      clampToInt64(listing.FreeBytes),
		MaxUploadBytes: listing.MaxUploadBytes,
		TotalBytes:     clampToInt64(listing.TotalBytes),
		Folder:         listing.Folder,
		KvmUsable:      listing.KVMUsable,
	}
	for i, img := range listing.Images {
		out.Images[i] = vmImageToProto(img)
	}
	return connect.NewResponse(out), nil
}

// DeleteVMImage removes a disk image from the shared vm/ library.
func (h *ManagementHandler) DeleteVMImage(ctx context.Context, req *connect.Request[heraclesv1.DeleteVMImageRequest]) (*connect.Response[heraclesv1.DeleteVMImageResponse], error) {
	name, err := requiredField("name", req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	if err := h.mgmt.DeleteVMImage(ctx, name); err != nil {
		return nil, mapManagementError(err, connect.CodeInvalidArgument)
	}
	logging.FromContext(ctx, h.logger).Info("vm image deleted", "name", name)
	return connect.NewResponse(&heraclesv1.DeleteVMImageResponse{}), nil
}

// mapManagementError maps a Management error to its Connect error by
// sentinel, so the mapping survives rewording: a source or version-control
// refusal and an unreachable dependency (an OpenPLC project compiles in a
// container) with their details, an existing item AlreadyExists, a missing one
// NotFound, and def (Internal for a read, InvalidArgument for a write of
// client content) for an error no sentinel names.
func mapManagementError(err error, def connect.Code) *connect.Error {
	if conflict := sourceConflictError(err); conflict != nil {
		return conflict
	}
	if vcsErr := versionControlError(err); vcsErr != nil {
		return vcsErr
	}
	if unavailable := dependencyError(err); unavailable != nil {
		return unavailable
	}
	if cerr := contextError(err); cerr != nil {
		return cerr
	}
	switch {
	case errors.Is(err, orchestration.ErrScenarioExists),
		errors.Is(err, orchestration.ErrNodeTypeExists),
		errors.Is(err, orchestration.ErrVMImageExists),
		errors.Is(err, orchestration.ErrScenarioFileExists):
		return connect.NewError(connect.CodeAlreadyExists, sanitizeError(err))
	case errors.Is(err, orchestration.ErrNodeTypeStale):
		return connect.NewError(connect.CodeAborted, sanitizeError(err))
	case errors.Is(err, orchestration.ErrInvalidScenarioID),
		errors.Is(err, orchestration.ErrScenarioFileUnsafe),
		errors.Is(err, orchestration.ErrVMImageHeaderTooLong):
		return connect.NewError(connect.CodeInvalidArgument, sanitizeError(err))
	case errors.Is(err, orchestration.ErrTooManyWatchers):
		return connect.NewError(connect.CodeResourceExhausted, sanitizeError(err))
	case errors.Is(err, orchestration.ErrScenarioRunning),
		errors.Is(err, orchestration.ErrScenarioFileNotEmpty),
		errors.Is(err, orchestration.ErrScenarioFileNotText),
		errors.Is(err, orchestration.ErrUploadOffset):
		return connect.NewError(connect.CodeFailedPrecondition, sanitizeError(err))
	case errors.Is(err, orchestration.ErrNodeTypeNotFound),
		errors.Is(err, orchestration.ErrVMImageNotFound),
		errors.Is(err, orchestration.ErrScenarioFileNotFound),
		errors.Is(err, orchestration.ErrUploadNotFound),
		errors.Is(err, orchestration.ErrTemplateNotFound),
		errors.Is(err, orchestration.ErrChapterNotFound),
		errors.Is(err, orchestration.ErrNotInTrash),
		errors.Is(err, fs.ErrNotExist):
		return connect.NewError(connect.CodeNotFound, sanitizeError(err))
	default:
		return connect.NewError(def, sanitizeError(err))
	}
}

// mapManagementReadError maps the error of a Management read, Internal for
// an error no sentinel names.
func mapManagementReadError(err error) *connect.Error {
	return mapManagementError(err, connect.CodeInternal)
}

// sourceConflictErrors maps each source-coordination sentinel to its Connect
// code and wire reason (management.proto, "Source revisions").
var sourceConflictErrors = []struct {
	err    error
	code   connect.Code
	reason heraclesv1.SourceConflictReason
}{
	{orchestration.ErrRevisionRequired, connect.CodeInvalidArgument, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_REVISION_REQUIRED},
	{orchestration.ErrStaleRevision, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_STALE_REVISION},
	{orchestration.ErrExternalChange, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_EXTERNAL_CHANGE},
	{orchestration.ErrSourceUnstable, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_SOURCE_UNSTABLE},
}

// sourceConflictError returns the Connect error for a source-coordination
// refusal, carrying a SourceConflict detail, or nil for any other error. It is
// shared with ControlHandler, whose List, Build, and Deploy read sources
// through the same coordinator.
func sourceConflictError(err error) *connect.Error {
	for _, c := range sourceConflictErrors {
		if !errors.Is(err, c.err) {
			continue
		}
		cerr := connect.NewError(c.code, err)
		if detail, detailErr := connect.NewErrorDetail(&heraclesv1.SourceConflict{Reason: c.reason}); detailErr == nil {
			cerr.AddDetail(detail)
		}
		return cerr
	}
	return nil
}
