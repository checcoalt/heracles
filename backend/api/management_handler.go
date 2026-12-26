package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ManagementHandler serves the ManagementService contract over an
// orchestration.Management: downloads leave in chunkBytes frames, uploads
// arrive already chunked, one AppendUpload call per slice.
type ManagementHandler struct {
	mgmt       management.Management
	chunkBytes int
	logger     *slog.Logger
}

// NewManagementHandler builds a handler over mgmt whose downloads leave in
// chunkBytes frames (management.download_chunk_bytes); logger is the fallback
// of its success lines.
func NewManagementHandler(mgmt management.Management, chunkBytes int, logger *slog.Logger) *ManagementHandler {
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
		return mapManagementError(err)
	}
	return sendChunks(rc, h.chunkBytes, false, mapManagementError, func(chunk []byte) error {
		return stream.Send(&heraclesv1.ExportResponse{Chunk: chunk})
	})
}

// BeginUpload opens an upload session for a scenario archive to import or a
// disk image for the vm/ library, whichever target the request sets.
func (h *ManagementHandler) BeginUpload(ctx context.Context, req *connect.Request[heraclesv1.BeginUploadRequest]) (*connect.Response[heraclesv1.BeginUploadResponse], error) {
	var (
		id, target string
		chunkBytes int
		err        error
	)
	switch t := req.Msg.GetTarget().(type) {
	case *heraclesv1.BeginUploadRequest_ScenarioImport:
		if target, err = scenarioID(t.ScenarioImport.GetScenarioId()); err != nil {
			return nil, err
		}
		id, chunkBytes, err = h.mgmt.BeginImport(ctx, target, req.Msg.GetSizeBytes())
	case *heraclesv1.BeginUploadRequest_VmImage:
		target = t.VmImage.GetName()
		id, chunkBytes, err = h.mgmt.BeginVMImageUpload(ctx, target, req.Msg.GetSizeBytes())
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("upload target is required"))
	}
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("upload begun", "upload_id", id, "target", target, "bytes", req.Msg.GetSizeBytes())
	return connect.NewResponse(&heraclesv1.BeginUploadResponse{UploadId: id, ChunkBytes: int64(chunkBytes)}), nil
}

// AppendUpload adds the next slice of a session's payload.
func (h *ManagementHandler) AppendUpload(ctx context.Context, req *connect.Request[heraclesv1.AppendUploadRequest]) (*connect.Response[heraclesv1.AppendUploadResponse], error) {
	if err := h.mgmt.AppendUpload(ctx, req.Msg.GetUploadId(), req.Msg.GetOffset(), req.Msg.GetChunk()); err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.AppendUploadResponse{}), nil
}

// CommitUpload hands a session's whole payload to its target.
func (h *ManagementHandler) CommitUpload(ctx context.Context, req *connect.Request[heraclesv1.CommitUploadRequest]) (*connect.Response[heraclesv1.CommitUploadResponse], error) {
	ignored, err := h.mgmt.CommitUpload(ctx, req.Msg.GetUploadId())
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("upload committed", "upload_id", req.Msg.GetUploadId(), "ignored_files", len(ignored))
	return connect.NewResponse(&heraclesv1.CommitUploadResponse{IgnoredFiles: ignored}), nil
}

// AbortUpload drops a session and deletes the bytes it staged.
func (h *ManagementHandler) AbortUpload(ctx context.Context, req *connect.Request[heraclesv1.AbortUploadRequest]) (*connect.Response[heraclesv1.AbortUploadResponse], error) {
	if err := h.mgmt.AbortUpload(ctx, req.Msg.GetUploadId()); err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("upload aborted", "upload_id", req.Msg.GetUploadId())
	return connect.NewResponse(&heraclesv1.AbortUploadResponse{}), nil
}

// CreateScenario makes a new scenario, empty or from a tutorial template, whose
// description and icon the request may not replace.
func (h *ManagementHandler) CreateScenario(ctx context.Context, req *connect.Request[heraclesv1.CreateScenarioRequest]) (*connect.Response[heraclesv1.CreateScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	name, description, icon, template := req.Msg.GetName(), req.Msg.GetDescription(), req.Msg.GetIcon(), req.Msg.GetTemplate()
	if template != "" && description+icon != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a copy of a template keeps its description and icon: set neither"))
	}
	if err := h.mgmt.CreateScenario(ctx, id, name, description, icon, template); err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario created", "scenario_id", id, "template", template)
	return connect.NewResponse(&heraclesv1.CreateScenarioResponse{}), nil
}

// DuplicateScenario copies a scenario, its stored secrets included, as a new
// unlinked one.
func (h *ManagementHandler) DuplicateScenario(ctx context.Context, req *connect.Request[heraclesv1.DuplicateScenarioRequest]) (*connect.Response[heraclesv1.DuplicateScenarioResponse], error) {
	source, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := h.mgmt.DuplicateScenario(ctx, source, id, req.Msg.GetName()); err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario duplicated", "scenario_id", id, "source", source)
	return connect.NewResponse(&heraclesv1.DuplicateScenarioResponse{}), nil
}

// GetScenario reads a scenario, its secrets included, and its revision.
func (h *ManagementHandler) GetScenario(ctx context.Context, req *connect.Request[heraclesv1.GetScenarioRequest]) (*connect.Response[heraclesv1.GetScenarioResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	sc, rev, err := h.mgmt.GetScenario(ctx, id)
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.GetScenarioResponse{Scenario: toProtoScenario(sc), Revision: rev}), nil
}

// PutTopology replaces a scenario's topology, provided the
// request's expected revision is current.
func (h *ManagementHandler) PutTopology(ctx context.Context, req *connect.Request[heraclesv1.PutTopologyRequest]) (*connect.Response[heraclesv1.PutTopologyResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	// Unset is a malformed request, not the empty topology it would read as
	if req.Msg.GetTopology() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("topology is required"))
	}
	topo, err := fromProtoTopology(req.Msg.GetTopology())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	rev, err := h.mgmt.PutTopology(ctx, id, req.Msg.GetExpectedRevision(), topo)
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("topology saved", "scenario_id", id, "revision", rev)
	return connect.NewResponse(&heraclesv1.PutTopologyResponse{Revision: rev}), nil
}

// Delete moves a scenario to the trash.
func (h *ManagementHandler) Delete(ctx context.Context, req *connect.Request[heraclesv1.DeleteRequest]) (*connect.Response[heraclesv1.DeleteResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	if err := h.mgmt.Delete(ctx, id, req.Msg.GetExpectedRevision()); err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario deleted", "scenario_id", id)
	return connect.NewResponse(&heraclesv1.DeleteResponse{}), nil
}

// ListTrash lists the deleted scenarios, newest first.
func (h *ManagementHandler) ListTrash(ctx context.Context, _ *connect.Request[heraclesv1.ListTrashRequest]) (*connect.Response[heraclesv1.ListTrashResponse], error) {
	list, err := h.mgmt.ListTrash(ctx)
	if err != nil {
		return nil, mapManagementError(err)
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
	if err := h.mgmt.RestoreFromTrash(ctx, req.Msg.GetName(), id); err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario restored", "scenario_id", id, "name", req.Msg.GetName())
	return connect.NewResponse(&heraclesv1.RestoreFromTrashResponse{}), nil
}

// PurgeFromTrash removes a deleted scenario for good.
func (h *ManagementHandler) PurgeFromTrash(ctx context.Context, req *connect.Request[heraclesv1.PurgeFromTrashRequest]) (*connect.Response[heraclesv1.PurgeFromTrashResponse], error) {
	if err := h.mgmt.PurgeFromTrash(ctx, req.Msg.GetName()); err != nil {
		return nil, mapManagementError(err)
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
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario metadata updated", "scenario_id", id, "revision", rev)
	return connect.NewResponse(&heraclesv1.UpdateMetadataResponse{Revision: rev}), nil
}

// ListNodeTypes returns every node type in the shared library.
func (h *ManagementHandler) ListNodeTypes(ctx context.Context, _ *connect.Request[heraclesv1.ListNodeTypesRequest]) (*connect.Response[heraclesv1.ListNodeTypesResponse], error) {
	types, err := h.mgmt.ListNodeTypes(ctx)
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.ListNodeTypesResponse{Types: mapSlice(types, toProtoNodeType)}), nil
}

// WatchScenario streams a scenario's source revisions, the current one
// first.
func (h *ManagementHandler) WatchScenario(ctx context.Context, req *connect.Request[heraclesv1.WatchScenarioRequest], stream *connect.ServerStream[heraclesv1.ScenarioChangedEvent]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	return mapManagementError(h.mgmt.WatchScenario(ctx, id, func(revision string) error {
		return stream.Send(&heraclesv1.ScenarioChangedEvent{Revision: revision})
	}))
}

// CreateNodeType adds a node type of the user's own to the shared library.
func (h *ManagementHandler) CreateNodeType(ctx context.Context, req *connect.Request[heraclesv1.CreateNodeTypeRequest]) (*connect.Response[heraclesv1.CreateNodeTypeResponse], error) {
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	node, err := fromProtoTypeNode(id, req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.CreateNodeType(ctx, id, node)
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("node type created", "id", id, "revision", rev)
	return connect.NewResponse(&heraclesv1.CreateNodeTypeResponse{Revision: rev}), nil
}

// UpdateNodeType replaces a user-authored node type's definition, provided
// the request's expected revision is the type's current one.
func (h *ManagementHandler) UpdateNodeType(ctx context.Context, req *connect.Request[heraclesv1.UpdateNodeTypeRequest]) (*connect.Response[heraclesv1.UpdateNodeTypeResponse], error) {
	id, expected, err := nodeTypeAndRevision(req.Msg.GetId(), req.Msg.GetExpectedRevision())
	if err != nil {
		return nil, err
	}
	node, err := fromProtoTypeNode(id, req.Msg.GetNode())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.UpdateNodeType(ctx, id, expected, node)
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("node type updated", "id", id, "revision", rev)
	return connect.NewResponse(&heraclesv1.UpdateNodeTypeResponse{Revision: rev}), nil
}

// fromProtoTypeNode converts the node of type id; what it cannot hold is
// InvalidArgument naming the type, as the node has no name.
func fromProtoTypeNode(id string, n *heraclesv1.Node) (schema.Node, error) {
	node, err := fromProtoNode(n)
	if err != nil {
		return schema.Node{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("node type %q: %w", id, err))
	}
	return node, nil
}

// GetNodeTypeFile returns the file of a user-authored node type as it is on
// disk.
func (h *ManagementHandler) GetNodeTypeFile(ctx context.Context, req *connect.Request[heraclesv1.GetNodeTypeFileRequest]) (*connect.Response[heraclesv1.GetNodeTypeFileResponse], error) {
	id, err := requiredField("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	path, text, err := h.mgmt.NodeTypeFile(ctx, id)
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.GetNodeTypeFileResponse{Yaml: strings.ToValidUTF8(string(text), "\uFFFD"), Path: path}), nil
}

// DeleteNodeType removes a user-authored node type, provided the request's
// expected revision is the type's current one.
func (h *ManagementHandler) DeleteNodeType(ctx context.Context, req *connect.Request[heraclesv1.DeleteNodeTypeRequest]) (*connect.Response[heraclesv1.DeleteNodeTypeResponse], error) {
	id, expected, err := nodeTypeAndRevision(req.Msg.GetId(), req.Msg.GetExpectedRevision())
	if err != nil {
		return nil, err
	}
	if err := h.mgmt.DeleteNodeType(ctx, id, expected); err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("node type deleted", "id", id)
	return connect.NewResponse(&heraclesv1.DeleteNodeTypeResponse{}), nil
}

// ListProtocolTypes returns every protocol descriptor in the shared library.
func (h *ManagementHandler) ListProtocolTypes(_ context.Context, _ *connect.Request[heraclesv1.ListProtocolTypesRequest]) (*connect.Response[heraclesv1.ListProtocolTypesResponse], error) {
	return connect.NewResponse(&heraclesv1.ListProtocolTypesResponse{Types: mapSlice(h.mgmt.ProtocolTypes(), toProtoProtocolType)}), nil
}

// GetScenarioFile reads one text file of a scenario's src/files/.
func (h *ManagementHandler) GetScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.GetScenarioFileRequest]) (*connect.Response[heraclesv1.GetScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	content, rev, err := h.mgmt.GetScenarioFile(ctx, id, req.Msg.GetPath())
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.GetScenarioFileResponse{Content: content, Revision: rev}), nil
}

// PutScenarioFile writes one file of a scenario's src/files/.
func (h *ManagementHandler) PutScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.PutScenarioFileRequest]) (*connect.Response[heraclesv1.PutScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.PutScenarioFile(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetPath(), req.Msg.GetContent())
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario file saved", "scenario_id", id, "path", req.Msg.GetPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.PutScenarioFileResponse{Revision: rev}), nil
}

// DownloadScenarioFile streams the bytes of one file of a scenario's src/files/
// in fixed-size chunks, none for an empty file.
func (h *ManagementHandler) DownloadScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.DownloadScenarioFileRequest], stream *connect.ServerStream[heraclesv1.DownloadScenarioFileResponse]) error {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return err
	}
	rc, err := h.mgmt.DownloadScenarioFile(ctx, id, req.Msg.GetPath())
	if err != nil {
		return mapManagementError(err)
	}
	return sendChunks(rc, h.chunkBytes, false, mapManagementError, func(chunk []byte) error {
		return stream.Send(&heraclesv1.DownloadScenarioFileResponse{Chunk: chunk})
	})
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
	listing, rev, err := h.mgmt.ListScenarioFiles(ctx, id)
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.ListScenarioFilesResponse{
		Entries: mapSlice(listing.Entries, func(e management.FileEntry) *heraclesv1.ScenarioFileEntry {
			return &heraclesv1.ScenarioFileEntry{Path: e.Path, IsDir: e.Stamp.Mode.IsDir(), SizeBytes: e.Stamp.Size}
		}),
		Revision:     rev,
		MaxFileBytes: listing.MaxFileBytes,
	}), nil
}

// signalDirectionToProto maps a node signal's direction to the wire.
var signalDirectionToProto = map[orchestration.SignalDirection]heraclesv1.SignalDirection{
	orchestration.SignalDirectionInput:  heraclesv1.SignalDirection_SIGNAL_DIRECTION_INPUT,
	orchestration.SignalDirectionOutput: heraclesv1.SignalDirection_SIGNAL_DIRECTION_OUTPUT,
	orchestration.SignalDirectionMemory: heraclesv1.SignalDirection_SIGNAL_DIRECTION_MEMORY,
}

// ListNodeSignals returns the signals each node of a scenario, or the one the
// request names, declares in its code; code that does not say is that node's
// error. A node the scenario lacks is NotFound.
func (h *ManagementHandler) ListNodeSignals(ctx context.Context, req *connect.Request[heraclesv1.ListNodeSignalsRequest]) (*connect.Response[heraclesv1.ListNodeSignalsResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	nodes, err := h.mgmt.ListNodeSignals(ctx, id, req.Msg.GetNode())
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.ListNodeSignalsResponse{Nodes: mapSlice(nodes, toProtoNodeSignals)}), nil
}

// RenderNetworkScript returns the script a deploy would run on a network node
// with the request's device configuration, its secret fields redacted.
func (h *ManagementHandler) RenderNetworkScript(_ context.Context, req *connect.Request[heraclesv1.RenderNetworkScriptRequest]) (*connect.Response[heraclesv1.RenderNetworkScriptResponse], error) {
	device := fromProtoNetworkDevice(req.Msg.GetNetworkDevice())
	if device == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("network_device is required"))
	}
	script, err := h.mgmt.NetworkScript(*device)
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.RenderNetworkScriptResponse{Script: script}), nil
}

// toProtoNodeSignals maps a node's signals onto their proto message.
func toProtoNodeSignals(n management.NodeSignals) *heraclesv1.NodeSignals {
	return &heraclesv1.NodeSignals{Node: n.Node, Error: n.Problem, Signals: mapSlice(n.Signals, func(s orchestration.NodeSignal) *heraclesv1.NodeSignal {
		return &heraclesv1.NodeSignal{
			Name:      s.Name,
			Direction: signalDirectionToProto[s.Direction],
			Address:   s.Address,
			Type:      s.Type,
			Source:    s.Source,
		}
	})}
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
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario file deleted", "scenario_id", id, "path", req.Msg.GetPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.DeleteScenarioFileResponse{Revision: rev}), nil
}

// MakeScenarioDirectory creates one empty directory, and its missing parents,
// under a scenario's src/files/; a path that exists is refused.
func (h *ManagementHandler) MakeScenarioDirectory(ctx context.Context, req *connect.Request[heraclesv1.MakeScenarioDirectoryRequest]) (*connect.Response[heraclesv1.MakeScenarioDirectoryResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.MakeScenarioDirectory(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetPath())
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario directory created", "scenario_id", id, "path", req.Msg.GetPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.MakeScenarioDirectoryResponse{Revision: rev}), nil
}

// RenameScenarioFile moves one file or directory under a scenario's src/files/,
// and the nodes that name it follow.
func (h *ManagementHandler) RenameScenarioFile(ctx context.Context, req *connect.Request[heraclesv1.RenameScenarioFileRequest]) (*connect.Response[heraclesv1.RenameScenarioFileResponse], error) {
	id, err := scenarioID(req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	rev, err := h.mgmt.RenameScenarioFile(ctx, id, req.Msg.GetExpectedRevision(), req.Msg.GetOldPath(), req.Msg.GetNewPath())
	if err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("scenario file renamed", "scenario_id", id, "from", req.Msg.GetOldPath(), "to", req.Msg.GetNewPath(), "revision", rev)
	return connect.NewResponse(&heraclesv1.RenameScenarioFileResponse{Revision: rev}), nil
}

// vmImageUserKindToProto maps what uses disk images to its wire enum.
var vmImageUserKindToProto = map[management.VMImageUserKind]heraclesv1.VMImageUserKind{
	management.VMImageUserNodeType: heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_NODE_TYPE,
	management.VMImageUserScenario: heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_SCENARIO,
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
func vmImageToProto(img management.VMImage) *heraclesv1.VMImage {
	return &heraclesv1.VMImage{
		Name:       img.Name,
		SizeBytes:  img.SizeBytes,
		ModifiedAt: timestamppb.New(img.ModifiedAt),
		Verdict:    vmImageVerdictToProto(img.Info),
		Unreadable: img.Unreadable,
	}
}

// vmImageVerdictToProto converts what a file's first bytes say to its wire
// message.
func vmImageVerdictToProto(i orchestration.VMImageInfo) *heraclesv1.VMImageVerdict {
	return &heraclesv1.VMImageVerdict{
		Format:           vmImageFormatToProto[i.Format],
		FormatText:       i.FormatText,
		VirtualSizeBytes: clampToInt64(i.VirtualBytes),
		UsableAs:         mapSlice(i.UsableAs, func(r orchestration.VMImageRole) heraclesv1.VMImageRole { return vmImageRoleToProto[r] }),
		Problem:          i.Problem,
		Fix:              vmImageFixToProto[i.Fix],
	}
}

// vmImageUserToProto converts one user of the images to its wire message.
func vmImageUserToProto(u management.VMImageUser) *heraclesv1.VMImageUser {
	return &heraclesv1.VMImageUser{Kind: vmImageUserKindToProto[u.Kind], Id: u.ID, Name: u.Name, Images: u.Images, LoadError: u.LoadError}
}

// InspectVMImage returns the verdict on a file before it is uploaded, from
// its first bytes.
func (h *ManagementHandler) InspectVMImage(_ context.Context, req *connect.Request[heraclesv1.InspectVMImageRequest]) (*connect.Response[heraclesv1.InspectVMImageResponse], error) {
	verdict := orchestration.DetectVMImage(req.Msg.GetHeader())
	return connect.NewResponse(&heraclesv1.InspectVMImageResponse{Verdict: vmImageVerdictToProto(verdict)}), nil
}

// ListVMImages returns every disk image in the shared vm/ library with what
// it is and what it can be used as, then the library's folder, disk size and
// free space and the upload size limit.
func (h *ManagementHandler) ListVMImages(ctx context.Context, _ *connect.Request[heraclesv1.ListVMImagesRequest]) (*connect.Response[heraclesv1.ListVMImagesResponse], error) {
	listing, err := h.mgmt.ListVMImages(ctx)
	if err != nil {
		return nil, mapManagementError(err)
	}
	out := &heraclesv1.ListVMImagesResponse{
		Images:         mapSlice(listing.Images, vmImageToProto),
		FreeBytes:      clampToInt64(listing.FreeBytes),
		MaxUploadBytes: listing.MaxUploadBytes,
		TotalBytes:     clampToInt64(listing.TotalBytes),
		Folder:         listing.Folder,
	}
	return connect.NewResponse(out), nil
}

// ListVMImageUsers returns the node types and scenarios that use images of the
// shared vm/ library, and those that could not be read.
func (h *ManagementHandler) ListVMImageUsers(ctx context.Context, _ *connect.Request[heraclesv1.ListVMImageUsersRequest]) (*connect.Response[heraclesv1.ListVMImageUsersResponse], error) {
	users, err := h.mgmt.ListVMImageUsers(ctx)
	if err != nil {
		return nil, mapManagementError(err)
	}
	return connect.NewResponse(&heraclesv1.ListVMImageUsersResponse{Users: mapSlice(users, vmImageUserToProto)}), nil
}

// DeleteVMImage removes a disk image from the shared vm/ library.
func (h *ManagementHandler) DeleteVMImage(ctx context.Context, req *connect.Request[heraclesv1.DeleteVMImageRequest]) (*connect.Response[heraclesv1.DeleteVMImageResponse], error) {
	name := req.Msg.GetName()
	if err := h.mgmt.DeleteVMImage(ctx, name); err != nil {
		return nil, mapManagementError(err)
	}
	logging.FromContext(ctx, h.logger).Info("vm image deleted", "name", name)
	return connect.NewResponse(&heraclesv1.DeleteVMImageResponse{}), nil
}

// managementErrors maps the Management sentinels to their Connect code.
var managementErrors = refusals[struct{}]{
	{err: management.ErrNodeTypeExists, code: connect.CodeAlreadyExists},
	{err: management.ErrVMImageExists, code: connect.CodeAlreadyExists},
	{err: management.ErrScenarioFileExists, code: connect.CodeAlreadyExists},
	{err: management.ErrNodeTypeStale, code: connect.CodeAborted},
	{err: management.ErrInvalidContent, code: connect.CodeInvalidArgument},
	{err: management.ErrInvalidScenarioID, code: connect.CodeInvalidArgument},
	{err: management.ErrScenarioFileUnsafe, code: connect.CodeInvalidArgument},
	{err: management.ErrTooManyUploads, code: connect.CodeResourceExhausted},
	{err: management.ErrNoSpace, code: connect.CodeResourceExhausted},
	{err: management.ErrScenarioFileNotEmpty, code: connect.CodeFailedPrecondition},
	{err: management.ErrScenarioFileNotEditable, code: connect.CodeFailedPrecondition},
	{err: management.ErrUploadOffset, code: connect.CodeFailedPrecondition},
	{err: management.ErrNodeTypeNotFound, code: connect.CodeNotFound},
	{err: management.ErrVMImageNotFound, code: connect.CodeNotFound},
	{err: management.ErrScenarioFileNotFound, code: connect.CodeNotFound},
	{err: management.ErrUploadNotFound, code: connect.CodeNotFound},
	{err: management.ErrTemplateNotFound, code: connect.CodeNotFound},
	{err: management.ErrChapterNotFound, code: connect.CodeNotFound},
	{err: management.ErrNotInTrash, code: connect.CodeNotFound},
	{err: management.ErrNodeNotInScenario, code: connect.CodeNotFound},
}

// mapManagementError maps a Management error to its Connect error.
func mapManagementError(err error) *connect.Error {
	return serviceError(err, managementErrors)
}

// sourceConflictErrors maps each source-coordination sentinel to its Connect
// code and wire reason (management.proto, "Source revisions").
var sourceConflictErrors = refusals[heraclesv1.SourceConflictReason]{
	{sources.ErrRevisionRequired, connect.CodeInvalidArgument, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_REVISION_REQUIRED},
	{sources.ErrStaleRevision, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_STALE_REVISION},
	{sources.ErrExternalChange, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_EXTERNAL_CHANGE},
	{sources.ErrSourceUnstable, connect.CodeAborted, heraclesv1.SourceConflictReason_SOURCE_CONFLICT_REASON_SOURCE_UNSTABLE},
}

// sourceConflictError returns the Connect error for a source-coordination
// refusal, carrying a SourceConflict detail, or nil for any other error.
func sourceConflictError(err error) *connect.Error {
	code, reason, ok := sourceConflictErrors.find(err)
	if !ok {
		return nil
	}
	return detailedError(code, err, &heraclesv1.SourceConflict{Reason: reason})
}
