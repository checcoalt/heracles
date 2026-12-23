package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration"
	"heracles/backend/orchestration/management"
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// fakeManagement is a scriptable orchestration.Management for handler tests.
type fakeManagement struct {
	// inspection and inspectErr script InspectVMImage; gotInspectName and
	// gotInspectHeader are its last arguments.
	inspection       orchestration.VMImageInspection
	inspectErr       error
	gotInspectName   string
	gotInspectHeader []byte

	exportBody     string
	exportErr      error
	gotID          string
	gotWithSecrets bool

	gotBeginKind    orchestration.UploadKind
	gotBeginTarget  string
	beginErr        error
	gotAppendID     string
	gotAppendOffset int64
	gotAppendChunk  []byte
	appendErr       error
	gotCommitID     string
	commitErr       error
	gotAbortID      string
	abortErr        error

	gotCreateName, gotCreateDesc, gotCreateIcon, gotCreateTemplate string
	createErr                                                      error
	gotDuplicateSource                                             string
	duplicateErr                                                   error
	renderYAML                                                     string
	renderErr                                                      error

	tutorials   []orchestration.TutorialSection
	template    *schema.Scenario
	templateErr error
	// chapterImages and chapterImagesErr are TutorialChapterImages's answer.
	chapterImages    []orchestration.TutorialImage
	chapterImagesErr error

	topologySignals     []schema.Signal
	topologyNodes       []schema.Node
	topologyLinks       []schema.Link
	topologyBuses       []schema.Bus
	topologyLayout      map[string]schema.NodeLayout
	topologyBusLayout   map[string]schema.BusLayout
	topologyAnnotations []schema.Annotation
	getTopoErr          error
	putTopoErr          error
	gotPutSignals       []schema.Signal
	gotPutNodes         []schema.Node
	gotPutLinks         []schema.Link
	gotPutBuses         []schema.Bus
	gotPutLayout        map[string]schema.NodeLayout
	gotPutBusLayout     map[string]schema.BusLayout
	gotPutAnnotations   []schema.Annotation

	deleteErr         error
	gotRemovalToken   string
	gotEditingSession string
	trash             []management.TrashedScenario
	gotTrashName      string

	gotUpdateDesc, gotUpdateIcon string
	updateMetadataErr            error

	nodeTypes            []schema.NodeType
	listTypesErr         error
	gotListTypesScenario string

	watchNodeTypesFn func(ctx context.Context, scenarioID string) (<-chan orchestration.TypeChangedEvent, error)
	// watchScenarioFn scripts WatchScenario; nil ends the stream at once.
	watchScenarioFn func(ctx context.Context, scenarioID string, emit func(orchestration.SourceChange) error) error

	gotTypeID                                   string
	gotTypeNode                                 schema.Node
	createTypeErr, updateTypeErr, deleteTypeErr error

	protocolTypes        []schema.ProtocolType
	listProtocolTypesErr error

	gotGetFilePath    string
	getFileContent    string
	getFileErr        error
	gotPutFilePath    string
	gotPutFileContent string
	putFileErr        error

	vmImages        orchestration.VMImageListing
	listVMImagesErr error
	gotDeleteName   string
	deleteVMImgErr  error

	scenarioFiles      []orchestration.FileEntry
	listFilesErr       error
	gotUploadFilePath  string
	gotUploadFileBytes []byte
	readUploadFileSrc  bool // whether UploadScenarioFile drains src before returning
	uploadFileErr      error
	gotDeleteFilePath  string
	deleteFileErr      error
	gotMkdirPath       string
	mkdirErr           error
	gotRenameOldPath   string
	gotRenameNewPath   string
	renameFileErr      error

	gotDownloadPath string
	downloadBody    string
	downloadErr     error
	// openplcVars and openplcErr answer ListOpenPLCVariables.
	openplcVars []orchestration.OpenPLCVariable
	openplcErr  error
	// signals and signalsErr answer ListNodeSignals; gotNode records its node.
	signals    []orchestration.NodeSignal
	allSignals []orchestration.NodeSignals
	signalsErr error
	gotNode    string

	// revision is what every read and successful mutation reports; gotExpected
	// is the expected revision the last mutation received.
	revision    string
	gotExpected string
}

// mutated records a mutation's expected revision and returns the fake's
// revision unless err is set.
func (f *fakeManagement) mutated(expected string, err error) (string, error) {
	f.gotExpected = expected
	if err != nil {
		return "", err
	}
	return f.revision, nil
}

func (f *fakeManagement) DuplicateScenario(_ context.Context, sourceID, expectedRevision, id, name string) (string, error) {
	f.gotDuplicateSource, f.gotID, f.gotCreateName = sourceID, id, name
	return f.mutated(expectedRevision, f.duplicateErr)
}

func (f *fakeManagement) CreateScenario(_ context.Context, id, name, description, icon, template string) (string, error) {
	f.gotID = id
	f.gotCreateName = name
	f.gotCreateDesc = description
	f.gotCreateIcon = icon
	f.gotCreateTemplate = template
	return f.mutated("", f.createErr)
}

func (f *fakeManagement) Template(_ context.Context, id string) (*schema.Scenario, error) {
	f.gotID = id
	return f.template, f.templateErr
}

func (f *fakeManagement) Tutorials() []orchestration.TutorialSection {
	return f.tutorials
}

func (f *fakeManagement) TutorialChapterImages(_ context.Context, slug string) ([]orchestration.TutorialImage, error) {
	f.gotID = slug
	return f.chapterImages, f.chapterImagesErr
}

func (f *fakeManagement) GetTopology(_ context.Context, id string) (schema.Topology, string, error) {
	f.gotID = id
	if f.getTopoErr != nil {
		return schema.Topology{}, "", f.getTopoErr
	}
	return schema.Topology{
		Signals: f.topologySignals, Nodes: f.topologyNodes, Links: f.topologyLinks,
		Buses: f.topologyBuses, Layout: f.topologyLayout, BusLayout: f.topologyBusLayout, Annotations: f.topologyAnnotations,
	}, f.revision, nil
}

// recordPut records the topology a put received.
func (f *fakeManagement) recordPut(id string, t schema.Topology) {
	f.gotID = id
	f.gotPutSignals, f.gotPutNodes, f.gotPutLinks = t.Signals, t.Nodes, t.Links
	f.gotPutBuses, f.gotPutLayout, f.gotPutBusLayout, f.gotPutAnnotations = t.Buses, t.Layout, t.BusLayout, t.Annotations
}

func (f *fakeManagement) PutTopology(_ context.Context, id, expected string, t schema.Topology) (string, error) {
	f.recordPut(id, t)
	return f.mutated(expected, f.putTopoErr)
}

func (f *fakeManagement) Export(_ context.Context, id string, includeSecrets bool) (io.ReadCloser, error) {
	f.gotID, f.gotWithSecrets = id, includeSecrets
	if f.exportErr != nil {
		return nil, f.exportErr
	}
	return io.NopCloser(strings.NewReader(f.exportBody)), nil
}

func (f *fakeManagement) BeginUpload(_ context.Context, kind orchestration.UploadKind, target string) (string, int, error) {
	f.gotBeginKind = kind
	f.gotBeginTarget = target
	if f.beginErr != nil {
		return "", 0, f.beginErr
	}
	return "upload-1", 4096, nil
}

func (f *fakeManagement) AppendUpload(_ context.Context, id string, offset int64, chunk []byte) (int64, error) {
	f.gotAppendID = id
	f.gotAppendOffset = offset
	f.gotAppendChunk = chunk
	if f.appendErr != nil {
		return 0, f.appendErr
	}
	return offset + int64(len(chunk)), nil
}

func (f *fakeManagement) CommitUpload(_ context.Context, id string) error {
	f.gotCommitID = id
	return f.commitErr
}

func (f *fakeManagement) AbortUpload(_ context.Context, id string) error {
	f.gotAbortID = id
	return f.abortErr
}

func (f *fakeManagement) Delete(_ context.Context, id, expected, removalToken, editingSession string) error {
	f.gotID = id
	f.gotRemovalToken, f.gotEditingSession = removalToken, editingSession
	_, err := f.mutated(expected, f.deleteErr)
	return err
}

func (f *fakeManagement) ListTrash(context.Context) ([]management.TrashedScenario, error) {
	return f.trash, f.deleteErr
}

func (f *fakeManagement) RestoreFromTrash(_ context.Context, name, id string) (string, error) {
	f.gotTrashName, f.gotID = name, id
	return "r1", f.deleteErr
}

func (f *fakeManagement) PurgeFromTrash(_ context.Context, name string) error {
	f.gotTrashName = name
	return f.deleteErr
}

func (f *fakeManagement) UpdateMetadata(_ context.Context, id, expected, description, icon string) (string, error) {
	f.gotID = id
	f.gotUpdateDesc = description
	f.gotUpdateIcon = icon
	return f.mutated(expected, f.updateMetadataErr)
}

func (f *fakeManagement) ListNodeTypes(_ context.Context, scenarioID string) ([]schema.NodeType, error) {
	f.gotListTypesScenario = scenarioID
	if f.listTypesErr != nil {
		return nil, f.listTypesErr
	}
	return f.nodeTypes, nil
}

func (f *fakeManagement) WatchNodeTypes(ctx context.Context, scenarioID string) (<-chan orchestration.TypeChangedEvent, error) {
	if f.watchNodeTypesFn != nil {
		return f.watchNodeTypesFn(ctx, scenarioID)
	}
	ch := make(chan orchestration.TypeChangedEvent)
	close(ch)
	return ch, nil
}

func (f *fakeManagement) WatchScenario(ctx context.Context, scenarioID string, emit func(orchestration.SourceChange) error) error {
	if f.watchScenarioFn != nil {
		return f.watchScenarioFn(ctx, scenarioID, emit)
	}
	return nil
}

func (f *fakeManagement) CreateNodeType(_ context.Context, id string, node schema.Node) error {
	f.gotTypeID = id
	f.gotTypeNode = node
	return f.createTypeErr
}

func (f *fakeManagement) RenderNodeType(_ context.Context, id string, node schema.Node) (string, error) {
	f.gotTypeID = id
	f.gotTypeNode = node
	return f.renderYAML, f.renderErr
}

func (f *fakeManagement) UpdateNodeType(_ context.Context, id, expectedRevision string, node schema.Node) (string, error) {
	f.gotTypeID = id
	f.gotTypeNode = node
	f.gotTypeID, f.gotExpected = id, expectedRevision
	if f.updateTypeErr != nil {
		return "", f.updateTypeErr
	}
	return "t2", nil
}

func (f *fakeManagement) DeleteNodeType(_ context.Context, id, expectedRevision string) error {
	f.gotTypeID, f.gotExpected = id, expectedRevision
	return f.deleteTypeErr
}

func (f *fakeManagement) ListProtocolTypes(_ context.Context) ([]schema.ProtocolType, error) {
	if f.listProtocolTypesErr != nil {
		return nil, f.listProtocolTypesErr
	}
	return f.protocolTypes, nil
}

func (f *fakeManagement) GetScenarioFile(_ context.Context, id, path string) (string, string, error) {
	f.gotID = id
	f.gotGetFilePath = path
	if f.getFileErr != nil {
		return "", "", f.getFileErr
	}
	return f.getFileContent, f.revision, nil
}

func (f *fakeManagement) PutScenarioFile(_ context.Context, id, expected, path, content string) (string, error) {
	f.gotID = id
	f.gotPutFilePath = path
	f.gotPutFileContent = content
	return f.mutated(expected, f.putFileErr)
}

func (f *fakeManagement) DownloadScenarioFile(_ context.Context, id, path string) (io.ReadCloser, string, error) {
	f.gotID = id
	f.gotDownloadPath = path
	if f.downloadErr != nil {
		return nil, "", f.downloadErr
	}
	return io.NopCloser(strings.NewReader(f.downloadBody)), f.revision, nil
}

func (f *fakeManagement) ListOpenPLCVariables(_ context.Context, id, path string) ([]orchestration.OpenPLCVariable, error) {
	f.gotID = id
	f.gotDownloadPath = path
	return f.openplcVars, f.openplcErr
}

func (f *fakeManagement) ListNodeSignals(_ context.Context, id, node string) ([]orchestration.NodeSignal, error) {
	f.gotID, f.gotNode = id, node
	return f.signals, f.signalsErr
}

func (f *fakeManagement) ListAllSignals(_ context.Context, id string) ([]orchestration.NodeSignals, error) {
	f.gotID = id
	return f.allSignals, f.signalsErr
}

func (f *fakeManagement) ListVMImages(_ context.Context) (orchestration.VMImageListing, error) {
	if f.listVMImagesErr != nil {
		return orchestration.VMImageListing{}, f.listVMImagesErr
	}
	return f.vmImages, nil
}

func (f *fakeManagement) InspectVMImage(_ context.Context, name string, header []byte) (orchestration.VMImageInspection, error) {
	f.gotInspectName, f.gotInspectHeader = name, header
	return f.inspection, f.inspectErr
}

func (f *fakeManagement) DeleteVMImage(_ context.Context, name string) error {
	f.gotDeleteName = name
	return f.deleteVMImgErr
}

func (f *fakeManagement) ListScenarioFiles(_ context.Context, id string) ([]orchestration.FileEntry, string, error) {
	f.gotID = id
	if f.listFilesErr != nil {
		return nil, "", f.listFilesErr
	}
	return f.scenarioFiles, f.revision, nil
}

func (f *fakeManagement) UploadScenarioFile(_ context.Context, id, expected, path string, src io.Reader) (string, error) {
	f.gotID = id
	f.gotUploadFilePath = path
	if f.readUploadFileSrc {
		f.gotUploadFileBytes, _ = io.ReadAll(src)
	}
	return f.mutated(expected, f.uploadFileErr)
}

func (f *fakeManagement) DeleteScenarioFile(_ context.Context, id, expected, path string) (string, error) {
	f.gotID = id
	f.gotDeleteFilePath = path
	return f.mutated(expected, f.deleteFileErr)
}

func (f *fakeManagement) MakeScenarioDirectory(_ context.Context, id, expected, path string) (string, error) {
	f.gotID = id
	f.gotMkdirPath = path
	return f.mutated(expected, f.mkdirErr)
}

func (f *fakeManagement) RenameScenarioFile(_ context.Context, id, expected, oldPath, newPath string) (string, error) {
	f.gotID = id
	f.gotRenameOldPath = oldPath
	f.gotRenameNewPath = newPath
	return f.mutated(expected, f.renameFileErr)
}

func newMgmtClient(t *testing.T, mgmt orchestration.Management) heraclesv1connect.ManagementServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	path, handler := heraclesv1connect.NewManagementServiceHandler(NewManagementHandler(mgmt, 8, slog.New(slog.DiscardHandler)))
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return heraclesv1connect.NewManagementServiceClient(srv.Client(), srv.URL)
}

// TestExportPassesIncludeSecrets checks the request's include_secrets
// reaches the library: secrets leave only when the client asks.
func TestExportPassesIncludeSecrets(t *testing.T) {
	mgmt := &fakeManagement{exportBody: "archive"}
	stream, err := newMgmtClient(t, mgmt).Export(context.Background(), connect.NewRequest(&heraclesv1.ExportRequest{ScenarioId: "demo", IncludeSecrets: true}))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for stream.Receive() {
	}
	if err := stream.Err(); err != nil || !mgmt.gotWithSecrets {
		t.Fatalf("Export = %v, include secrets = %v; want true", err, mgmt.gotWithSecrets)
	}
}

// TestExportStreamsChunks checks an archive longer than a chunk arrives in
// several frames that reassemble to it, without secrets by default.
func TestExportStreamsChunks(t *testing.T) {
	// Body longer than the 8-byte chunk size, so it must span several frames.
	mgmt := &fakeManagement{exportBody: "abcdefghijklmnopqrstuvwxyz"}
	client := newMgmtClient(t, mgmt)

	stream, err := client.Export(context.Background(), connect.NewRequest(&heraclesv1.ExportRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var got bytes.Buffer
	frames := 0
	for stream.Receive() {
		got.Write(stream.Msg().GetChunk())
		frames++
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if got.String() != mgmt.exportBody {
		t.Fatalf("reassembled %q, want %q", got.String(), mgmt.exportBody)
	}
	if frames < 2 {
		t.Fatalf("expected multiple frames, got %d", frames)
	}
	if mgmt.gotID != "demo" || mgmt.gotWithSecrets {
		t.Fatalf("id = %q, include secrets = %v; want demo without secrets", mgmt.gotID, mgmt.gotWithSecrets)
	}
}

func TestExportMissingScenarioIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{exportErr: fmt.Errorf("read scenario: %w", fs.ErrNotExist)}
	client := newMgmtClient(t, mgmt)
	stream, err := client.Export(context.Background(), connect.NewRequest(&heraclesv1.ExportRequest{ScenarioId: "ghost"}))
	if err == nil {
		// The error may surface on first Receive for a server stream.
		stream.Receive()
		err = stream.Err()
	}
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound (err %v)", connect.CodeOf(err), err)
	}
}

func TestExportEmptyIDIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	stream, err := client.Export(context.Background(), connect.NewRequest(&heraclesv1.ExportRequest{ScenarioId: "  "}))
	if err == nil {
		stream.Receive()
		err = stream.Err()
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestBeginUploadMapsTargets(t *testing.T) {
	cases := []struct {
		name       string
		req        *heraclesv1.BeginUploadRequest
		wantKind   orchestration.UploadKind
		wantTarget string
	}{
		{
			"scenario import",
			&heraclesv1.BeginUploadRequest{Target: &heraclesv1.BeginUploadRequest_ScenarioImport{
				ScenarioImport: &heraclesv1.ScenarioImportTarget{ScenarioId: " copy "},
			}},
			orchestration.UploadKindScenarioImport, "copy",
		},
		{
			"vm image",
			&heraclesv1.BeginUploadRequest{Target: &heraclesv1.BeginUploadRequest_VmImage{
				VmImage: &heraclesv1.VMImageTarget{Name: "debian12.qcow2"},
			}},
			orchestration.UploadKindVMImage, "debian12.qcow2",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mgmt := &fakeManagement{}
			resp, err := newMgmtClient(t, mgmt).BeginUpload(context.Background(), connect.NewRequest(c.req))
			if err != nil {
				t.Fatalf("BeginUpload: %v", err)
			}
			if mgmt.gotBeginKind != c.wantKind || mgmt.gotBeginTarget != c.wantTarget {
				t.Fatalf("got kind %v target %q, want %v %q", mgmt.gotBeginKind, mgmt.gotBeginTarget, c.wantKind, c.wantTarget)
			}
			if resp.Msg.GetUploadId() != "upload-1" || resp.Msg.GetChunkBytes() != 4096 {
				t.Fatalf("response = %+v, want upload-1 / 4096", resp.Msg)
			}
		})
	}
}

func TestBeginUploadRefusals(t *testing.T) {
	importTarget := func(id string) *heraclesv1.BeginUploadRequest {
		return &heraclesv1.BeginUploadRequest{Target: &heraclesv1.BeginUploadRequest_ScenarioImport{
			ScenarioImport: &heraclesv1.ScenarioImportTarget{ScenarioId: id},
		}}
	}
	cases := []struct {
		name string
		mgmt *fakeManagement
		req  *heraclesv1.BeginUploadRequest
		want connect.Code
	}{
		{"no target", &fakeManagement{}, &heraclesv1.BeginUploadRequest{}, connect.CodeInvalidArgument},
		{"empty scenario id", &fakeManagement{}, importTarget("  "), connect.CodeInvalidArgument},
		{"existing scenario", &fakeManagement{beginErr: orchestration.ErrScenarioExists}, importTarget("demo"), connect.CodeAlreadyExists},
		{"existing vm image", &fakeManagement{beginErr: orchestration.ErrVMImageExists}, &heraclesv1.BeginUploadRequest{
			Target: &heraclesv1.BeginUploadRequest_VmImage{VmImage: &heraclesv1.VMImageTarget{Name: "taken.qcow2"}},
		}, connect.CodeAlreadyExists},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := newMgmtClient(t, c.mgmt).BeginUpload(context.Background(), connect.NewRequest(c.req))
			if connect.CodeOf(err) != c.want {
				t.Fatalf("code = %v, want %v (err %v)", connect.CodeOf(err), c.want, err)
			}
		})
	}
}

func TestAppendUploadPassesChunk(t *testing.T) {
	mgmt := &fakeManagement{}
	resp, err := newMgmtClient(t, mgmt).AppendUpload(context.Background(), connect.NewRequest(&heraclesv1.AppendUploadRequest{
		UploadId: "upload-1", Offset: 6, Chunk: []byte("world"),
	}))
	if err != nil {
		t.Fatalf("AppendUpload: %v", err)
	}
	if mgmt.gotAppendID != "upload-1" || mgmt.gotAppendOffset != 6 || string(mgmt.gotAppendChunk) != "world" {
		t.Fatalf("got %q@%d %q, want upload-1@6 \"world\"", mgmt.gotAppendID, mgmt.gotAppendOffset, mgmt.gotAppendChunk)
	}
	if resp.Msg.GetReceivedBytes() != 11 {
		t.Fatalf("received = %d, want 11", resp.Msg.GetReceivedBytes())
	}
}

func TestUploadErrorCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"unknown session", orchestration.ErrUploadNotFound, connect.CodeNotFound},
		{"offset mismatch", orchestration.ErrUploadOffset, connect.CodeFailedPrecondition},
		{"other", errors.New("too large"), connect.CodeInvalidArgument},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := newMgmtClient(t, &fakeManagement{appendErr: c.err, commitErr: c.err, abortErr: c.err})
			ctx := context.Background()
			_, err := client.AppendUpload(ctx, connect.NewRequest(&heraclesv1.AppendUploadRequest{UploadId: "u"}))
			if connect.CodeOf(err) != c.want {
				t.Fatalf("AppendUpload code = %v, want %v", connect.CodeOf(err), c.want)
			}
			_, err = client.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: "u"}))
			if connect.CodeOf(err) != c.want {
				t.Fatalf("CommitUpload code = %v, want %v", connect.CodeOf(err), c.want)
			}
			_, err = client.AbortUpload(ctx, connect.NewRequest(&heraclesv1.AbortUploadRequest{UploadId: "u"}))
			if connect.CodeOf(err) != c.want {
				t.Fatalf("AbortUpload code = %v, want %v", connect.CodeOf(err), c.want)
			}
		})
	}
}

func TestCommitAndAbortUploadPassID(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	ctx := context.Background()
	if _, err := client.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: "c"})); err != nil {
		t.Fatalf("CommitUpload: %v", err)
	}
	if _, err := client.AbortUpload(ctx, connect.NewRequest(&heraclesv1.AbortUploadRequest{UploadId: "a"})); err != nil {
		t.Fatalf("AbortUpload: %v", err)
	}
	if mgmt.gotCommitID != "c" || mgmt.gotAbortID != "a" {
		t.Fatalf("commit/abort ids = %q/%q, want c/a", mgmt.gotCommitID, mgmt.gotAbortID)
	}
}

func TestCreateScenario(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateScenarioRequest{
		ScenarioId:  "demo",
		Name:        "Demo Scenario",
		Description: "A demo plant.",
		Icon:        "Gauge",
		Template:    "first-process",
	}
	if _, err := client.CreateScenario(context.Background(), connect.NewRequest(req)); err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}
	if mgmt.gotCreateTemplate != "first-process" {
		t.Fatalf("template = %q, want first-process", mgmt.gotCreateTemplate)
	}
	if mgmt.gotID != "demo" || mgmt.gotCreateName != "Demo Scenario" {
		t.Fatalf("got = %q/%q, want demo/Demo Scenario", mgmt.gotID, mgmt.gotCreateName)
	}
	if mgmt.gotCreateDesc != "A demo plant." || mgmt.gotCreateIcon != "Gauge" {
		t.Fatalf("got = %q/%q, want the authored description and icon", mgmt.gotCreateDesc, mgmt.gotCreateIcon)
	}
}

func TestCreateScenarioExistingIsConflict(t *testing.T) {
	mgmt := &fakeManagement{createErr: fmt.Errorf("scenario %q: %w", "demo", orchestration.ErrScenarioExists)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateScenarioRequest{ScenarioId: "demo"}
	_, err := client.CreateScenario(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}

func TestCreateScenarioUnknownTemplateIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{createErr: fmt.Errorf("%w: %q", orchestration.ErrTemplateNotFound, "absent")}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateScenarioRequest{ScenarioId: "demo", Template: "absent"}
	_, err := client.CreateScenario(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestCreateScenarioBlankIDIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	req := &heraclesv1.CreateScenarioRequest{ScenarioId: "  "}
	_, err := client.CreateScenario(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestGetTopology(t *testing.T) {
	mgmt := &fakeManagement{
		topologySignals:   []schema.Signal{{ID: "level"}},
		topologyNodes:     []schema.Node{{Name: "plc1", Runtime: schema.RuntimeImage}},
		topologyLinks:     []schema.Link{{A: schema.Endpoint{Node: "plc1", Iface: "eth0"}, B: schema.Endpoint{Node: "plc2", Iface: "eth0"}}},
		topologyLayout:    map[string]schema.NodeLayout{"plc1": {X: 10, Y: 20}},
		topologyBusLayout: map[string]schema.BusLayout{"can0": {X: 30, Y: 40}},
	}
	client := newMgmtClient(t, mgmt)
	resp, err := client.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	if mgmt.gotID != "demo" {
		t.Fatalf("gotID = %q, want demo", mgmt.gotID)
	}
	if len(resp.Msg.GetSignals()) != 1 || resp.Msg.GetSignals()[0].GetId() != "level" {
		t.Fatalf("signals = %+v", resp.Msg.GetSignals())
	}
	if len(resp.Msg.GetNodes()) != 1 || resp.Msg.GetNodes()[0].GetName() != "plc1" {
		t.Fatalf("nodes = %+v", resp.Msg.GetNodes())
	}
	if len(resp.Msg.GetLinks()) != 1 {
		t.Fatalf("links = %+v", resp.Msg.GetLinks())
	}
	if layout := resp.Msg.GetLayout(); len(layout) != 1 || layout["plc1"].GetX() != 10 || layout["plc1"].GetY() != 20 {
		t.Fatalf("layout = %+v", layout)
	}
	if bl := resp.Msg.GetBusLayout(); len(bl) != 1 || bl["can0"].GetX() != 30 || bl["can0"].GetY() != 40 {
		t.Fatalf("bus layout = %+v", bl)
	}
}

func TestGetTopologyNotFound(t *testing.T) {
	mgmt := &fakeManagement{getTopoErr: fmt.Errorf("read scenario: %w", fs.ErrNotExist)}
	client := newMgmtClient(t, mgmt)
	_, err := client.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

// TestPreviewNetworkScript checks the RPC renders a router's config into the
// deploy's script (no bridge, no ip_forward) and touches no scenario state.
func TestPreviewNetworkScript(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	req := &heraclesv1.PreviewNetworkScriptRequest{
		NetworkDevice: &heraclesv1.NetworkDeviceConfig{Router: true},
	}
	resp, err := client.PreviewNetworkScript(context.Background(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("PreviewNetworkScript: %v", err)
	}
	if strings.Contains(resp.Msg.GetScript(), "ip link add br0 type bridge") {
		t.Fatalf("script = %q, want a router to skip bridging", resp.Msg.GetScript())
	}
}

// TestPreviewNetworkScriptRendersRouting checks a routing block sent over the
// wire reaches the compiled script: the preview shows the FRR daemons enabled
// and the OSPF and BGP sections a deploy would write.
func TestPreviewNetworkScriptRendersRouting(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	req := &heraclesv1.PreviewNetworkScriptRequest{
		NetworkDevice: &heraclesv1.NetworkDeviceConfig{Routing: &heraclesv1.RoutingConfig{
			Ospf: &heraclesv1.OspfConfig{Interfaces: []*heraclesv1.OspfInterface{{Iface: "eth1", Area: "0"}}},
			Bgp: &heraclesv1.BgpConfig{Asn: 65001, Neighbors: []*heraclesv1.BgpNeighbor{
				{Address: "10.0.0.2", RemoteAsn: 65002},
			}},
		}},
	}
	resp, err := client.PreviewNetworkScript(context.Background(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("PreviewNetworkScript: %v", err)
	}
	script := resp.Msg.GetScript()
	for _, want := range []string{"ospfd=yes", "bgpd=yes", "interface eth1\n ip ospf area 0", "router bgp 65001", "neighbor 10.0.0.2 activate"} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "ip link add br0 type bridge") {
		t.Errorf("a routing node must not bridge:\n%s", script)
	}
}

// TestPreviewNetworkScriptNilConfig checks an absent network_device (a
// caller that sent no config at all) previews the same script an
// otherwise-empty *orchestration.NetworkDeviceConfig would -- the bridging
// default -- rather than erroring.
func TestPreviewNetworkScriptNilConfig(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	resp, err := client.PreviewNetworkScript(context.Background(), connect.NewRequest(&heraclesv1.PreviewNetworkScriptRequest{}))
	if err != nil {
		t.Fatalf("PreviewNetworkScript: %v", err)
	}
	if !strings.Contains(resp.Msg.GetScript(), "ip link add br0 type bridge") {
		t.Fatalf("script = %q, want the default bridging preset", resp.Msg.GetScript())
	}
}

func TestPutTopology(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.PutTopologyRequest{
		ScenarioId: "demo",
		Topology: &heraclesv1.Topology{
			Signals:   []*heraclesv1.Signal{{Id: "level"}},
			Nodes:     []*heraclesv1.Node{{Name: "plc1", Runtime: heraclesv1.Runtime_RUNTIME_IMAGE}},
			Layout:    map[string]*heraclesv1.NodeLayout{"plc1": {X: 10, Y: 20}},
			BusLayout: map[string]*heraclesv1.BusLayout{"can0": {X: 30, Y: 40}},
		},
	}
	if _, err := client.PutTopology(context.Background(), connect.NewRequest(req)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	if mgmt.gotID != "demo" {
		t.Fatalf("gotID = %q, want demo", mgmt.gotID)
	}
	if len(mgmt.gotPutSignals) != 1 || mgmt.gotPutSignals[0].ID != "level" {
		t.Fatalf("gotPutSignals = %+v", mgmt.gotPutSignals)
	}
	if len(mgmt.gotPutNodes) != 1 || mgmt.gotPutNodes[0].Name != "plc1" {
		t.Fatalf("gotPutNodes = %+v", mgmt.gotPutNodes)
	}
	if len(mgmt.gotPutLayout) != 1 || mgmt.gotPutLayout["plc1"].X != 10 || mgmt.gotPutLayout["plc1"].Y != 20 {
		t.Fatalf("gotPutLayout = %+v", mgmt.gotPutLayout)
	}
	if bl := mgmt.gotPutBusLayout; len(bl) != 1 || bl["can0"].X != 30 || bl["can0"].Y != 40 {
		t.Fatalf("gotPutBusLayout = %+v", bl)
	}
}

func TestPutTopologyUnknownRuntimeIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	req := &heraclesv1.PutTopologyRequest{
		ScenarioId: "demo",
		Topology:   &heraclesv1.Topology{Nodes: []*heraclesv1.Node{{Name: "plc1", Runtime: heraclesv1.Runtime(99)}}},
	}
	_, err := client.PutTopology(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestPutTopologyRefusesAnUnknownSecurityMode checks a radio whose security
// mode is unspecified or unknown is InvalidArgument, never an open network.
func TestPutTopologyRefusesAnUnknownSecurityMode(t *testing.T) {
	for name, mode := range map[string]heraclesv1.SecurityMode{
		"unspecified": heraclesv1.SecurityMode_SECURITY_MODE_UNSPECIFIED,
		"unknown":     heraclesv1.SecurityMode(99),
	} {
		t.Run(name, func(t *testing.T) {
			mgmt := &fakeManagement{}
			client := newMgmtClient(t, mgmt)
			radio := &heraclesv1.Radio{Role: heraclesv1.RadioRole_RADIO_ROLE_AP, Ssid: "plant", Security: &heraclesv1.RadioSecurity{Mode: mode, Passphrase: "labpass1"}}
			req := &heraclesv1.PutTopologyRequest{
				ScenarioId: "demo",
				Topology:   &heraclesv1.Topology{Nodes: []*heraclesv1.Node{{Name: "ap1", Runtime: heraclesv1.Runtime_RUNTIME_IMAGE, Interfaces: []*heraclesv1.Interface{{Name: "wlan0", Radio: radio}}}}},
			}
			_, err := client.PutTopology(context.Background(), connect.NewRequest(req))
			if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "security mode") {
				t.Fatalf("err = %v, want InvalidArgument naming the security mode", err)
			}
			if mgmt.gotPutNodes != nil {
				t.Fatalf("topology reached the service: %+v", mgmt.gotPutNodes)
			}
		})
	}
}

// TestRadioWithoutSecurityRoundTrips checks a radio that declares no
// security (open) reads with no block and is accepted when sent back so,
// while a declared block keeps its mode.
func TestRadioWithoutSecurityRoundTrips(t *testing.T) {
	open := schema.Radio{Role: schema.RadioRoleStation, SSID: "plant"}
	wire := toProtoRadio(open)
	if wire.GetSecurity() != nil {
		t.Fatalf("open radio reads with a security block: %+v", wire.GetSecurity())
	}
	back, err := fromProtoRadio(wire)
	if err != nil || back.Security != (schema.RadioSecurity{}) {
		t.Fatalf("open radio sent back = %+v, %v", back, err)
	}
	psk := schema.Radio{Role: schema.RadioRoleAP, SSID: "plant", Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1"}}
	if back, err := fromProtoRadio(toProtoRadio(psk)); err != nil || back.Security.Mode != schema.SecurityWPA2PSK {
		t.Fatalf("wpa2 radio sent back = %+v, %v", back, err)
	}
}

func TestDelete(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	if _, err := client.Delete(context.Background(), connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: "demo"})); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if mgmt.gotID != "demo" {
		t.Fatalf("gotID = %q, want demo", mgmt.gotID)
	}
}

func TestDeleteRunningIsFailedPrecondition(t *testing.T) {
	mgmt := &fakeManagement{deleteErr: fmt.Errorf("scenario %q: %w", "demo", orchestration.ErrScenarioRunning)}
	client := newMgmtClient(t, mgmt)
	_, err := client.Delete(context.Background(), connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: "demo"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", connect.CodeOf(err))
	}
}

func TestDeleteBlankIDIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	_, err := client.Delete(context.Background(), connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: "  "}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestUpdateMetadata(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.UpdateMetadataRequest{
		ScenarioId:  "demo",
		Description: "a two-PLC plant",
		Icon:        "flask-conical",
	}
	if _, err := client.UpdateMetadata(context.Background(), connect.NewRequest(req)); err != nil {
		t.Fatalf("UpdateMetadata: %v", err)
	}
	if mgmt.gotID != "demo" {
		t.Fatalf("gotID = %q, want demo", mgmt.gotID)
	}
	if mgmt.gotUpdateDesc != "a two-PLC plant" || mgmt.gotUpdateIcon != "flask-conical" {
		t.Fatalf("got = %q/%q", mgmt.gotUpdateDesc, mgmt.gotUpdateIcon)
	}
}

func TestUpdateMetadataBlankIDIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	req := &heraclesv1.UpdateMetadataRequest{ScenarioId: "  "}
	_, err := client.UpdateMetadata(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestUpdateMetadataMissingScenarioIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{updateMetadataErr: fmt.Errorf("read scenario: %w", fs.ErrNotExist)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.UpdateMetadataRequest{ScenarioId: "ghost"}
	_, err := client.UpdateMetadata(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestListNodeTypes(t *testing.T) {
	mgmt := &fakeManagement{
		nodeTypes: []schema.NodeType{
			{
				ID:       "kali",
				Category: "attack",
				Node: schema.Node{
					Runtime: schema.RuntimeImage,
					Image:   &schema.ImageSource{Ref: "kalilinux/kali-rolling:latest"},
					UI:      &schema.NodeUI{Icon: "Terminal", Label: "Kali Attacker"},
				},
			},
			{ID: "linux", Category: "", Node: schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "debian:12-slim"}}},
		},
	}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.ListNodeTypesRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	if mgmt.gotListTypesScenario != "demo" {
		t.Fatalf("scenario_id = %q, want it passed through to Management.ListNodeTypes", mgmt.gotListTypesScenario)
	}
	types := resp.Msg.GetTypes()
	if len(types) != 2 {
		t.Fatalf("types = %+v, want 2 entries", types)
	}
	if types[0].GetId() != "kali" || types[0].GetCategory() != "attack" {
		t.Fatalf("types[0] = %+v, want id kali category attack", types[0])
	}
	if ui := types[0].GetNode().GetUi(); ui == nil || ui.GetIcon() != "Terminal" || ui.GetLabel() != "Kali Attacker" {
		t.Fatalf("types[0].Node.Ui = %+v, want {Terminal, Kali Attacker}", ui)
	}
	if types[1].GetId() != "linux" || types[1].GetCategory() != "" {
		t.Fatalf("types[1] = %+v, want id linux category \"\"", types[1])
	}
}

func TestListNodeTypesError(t *testing.T) {
	mgmt := &fakeManagement{listTypesErr: fmt.Errorf("read node types dir: %w", fs.ErrNotExist)}
	client := newMgmtClient(t, mgmt)
	_, err := client.ListNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestWatchNodeTypesStreamsEvents(t *testing.T) {
	ch := make(chan orchestration.TypeChangedEvent, 2)
	ch <- orchestration.TypeChangedEvent{TypeID: "linux", ScenarioID: ""}
	ch <- orchestration.TypeChangedEvent{TypeID: "router", ScenarioID: "demo"}
	close(ch)
	var gotScenario string
	mgmt := &fakeManagement{watchNodeTypesFn: func(_ context.Context, scenarioID string) (<-chan orchestration.TypeChangedEvent, error) {
		gotScenario = scenarioID
		return ch, nil
	}}
	client := newMgmtClient(t, mgmt)
	stream, err := client.WatchNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.WatchNodeTypesRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("WatchNodeTypes() = %v", err)
	}
	var msgs []*heraclesv1.NodeTypeChangedEvent
	for stream.Receive() {
		msgs = append(msgs, stream.Msg())
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if gotScenario != "demo" {
		t.Fatalf("scenario_id = %q, want it passed through to Management.WatchNodeTypes", gotScenario)
	}
	if len(msgs) != 2 {
		t.Fatalf("msgs = %+v, want 2 entries", msgs)
	}
	if msgs[0].GetTypeId() != "linux" || msgs[0].GetScenarioId() != "" {
		t.Fatalf("msgs[0] = %+v, want {linux, \"\"}", msgs[0])
	}
	if msgs[1].GetTypeId() != "router" || msgs[1].GetScenarioId() != "demo" {
		t.Fatalf("msgs[1] = %+v, want {router, demo}", msgs[1])
	}
}

func TestWatchNodeTypesError(t *testing.T) {
	mgmt := &fakeManagement{watchNodeTypesFn: func(context.Context, string) (<-chan orchestration.TypeChangedEvent, error) {
		return nil, fmt.Errorf("start node-type watcher: %w", errors.New("boom"))
	}}
	client := newMgmtClient(t, mgmt)
	stream, err := client.WatchNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.WatchNodeTypesRequest{}))
	if err != nil {
		t.Fatalf("WatchNodeTypes() = %v", err)
	}
	for stream.Receive() { //nolint:revive // draining to reach the terminal error
	}
	if connect.CodeOf(stream.Err()) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(stream.Err()))
	}
}

// TestWatchScenarioStreamsChanges checks the scenario id reaches the
// service and each change goes out with its revision and its parts in enum
// order, the first with none.
func TestWatchScenarioStreamsChanges(t *testing.T) {
	var gotScenario string
	mgmt := &fakeManagement{watchScenarioFn: func(_ context.Context, scenarioID string, emit func(orchestration.SourceChange) error) error {
		gotScenario = scenarioID
		for _, c := range []orchestration.SourceChange{
			{Revision: "r1"},
			{Revision: "r2", Parts: orchestration.SourcePartOther | orchestration.SourcePartDescriptor},
			{Revision: "r3", Parts: orchestration.SourcePartFiles | orchestration.SourcePartNodeTypes},
		} {
			if err := emit(c); err != nil {
				return err
			}
		}
		return nil
	}}
	stream, err := newMgmtClient(t, mgmt).WatchScenario(context.Background(), connect.NewRequest(&heraclesv1.WatchScenarioRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("WatchScenario() = %v", err)
	}
	var got []string
	for stream.Receive() {
		got = append(got, fmt.Sprintf("%s %v", stream.Msg().GetRevision(), stream.Msg().GetParts()))
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	want := []string{
		"r1 []",
		"r2 [SCENARIO_SOURCE_PART_DESCRIPTOR SCENARIO_SOURCE_PART_OTHER]",
		"r3 [SCENARIO_SOURCE_PART_FILES SCENARIO_SOURCE_PART_NODE_TYPES]",
	}
	if gotScenario != "demo" || !slices.Equal(got, want) {
		t.Fatalf("scenario %q, events %q; want demo and %q", gotScenario, got, want)
	}
}

// TestWatchScenarioErrors checks how a watch ends: a missing id, a
// deletion, an unknown scenario, too many watchers and an unexpected
// failure each get their code.
func TestWatchScenarioErrors(t *testing.T) {
	cases := []struct {
		name string
		id   string
		err  error
		want connect.Code
	}{
		{"missing id", "", nil, connect.CodeInvalidArgument},
		{"deleted", "demo", fmt.Errorf("scenario %q: %w", "demo", orchestration.ErrScenarioRemoved), connect.CodeNotFound},
		{"unknown scenario", "demo", fmt.Errorf("read: %w", fs.ErrNotExist), connect.CodeNotFound},
		{"too many watchers", "demo", fmt.Errorf("scenario %q: %w", "demo", orchestration.ErrTooManyWatchers), connect.CodeResourceExhausted},
		{"unexpected", "demo", errors.New("boom"), connect.CodeInternal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mgmt := &fakeManagement{watchScenarioFn: func(_ context.Context, _ string, emit func(orchestration.SourceChange) error) error {
				if err := emit(orchestration.SourceChange{Revision: "r1"}); err != nil {
					return err
				}
				return c.err
			}}
			stream, err := newMgmtClient(t, mgmt).WatchScenario(context.Background(), connect.NewRequest(&heraclesv1.WatchScenarioRequest{ScenarioId: c.id}))
			if err != nil {
				t.Fatalf("WatchScenario() = %v", err)
			}
			for stream.Receive() { //nolint:revive // draining to reach the terminal error
			}
			if connect.CodeOf(stream.Err()) != c.want {
				t.Fatalf("code = %v (%v), want %v", connect.CodeOf(stream.Err()), stream.Err(), c.want)
			}
		})
	}
}

// failingChangeSender is a stream whose every send fails with err.
type failingChangeSender struct{ err error }

// Send fails with s.err.
func (s failingChangeSender) Send(*heraclesv1.ScenarioChangedEvent) error { return s.err }

// TestWatchScenarioUnmappedEnds checks a failed send and the client's own
// cancellation end the watch with their own error, not a mapped one.
func TestWatchScenarioUnmappedEnds(t *testing.T) {
	sendErr := errors.New("client gone")
	relay := func(ctx context.Context, emit func(orchestration.SourceChange) error) error {
		if err := emit(orchestration.SourceChange{Revision: "r1"}); err != nil {
			return fmt.Errorf("watch: %w", err)
		}
		<-ctx.Done()
		return ctx.Err()
	}
	h := NewManagementHandler(&fakeManagement{watchScenarioFn: func(ctx context.Context, _ string, emit func(orchestration.SourceChange) error) error {
		return relay(ctx, emit)
	}}, 1024, slog.New(slog.DiscardHandler))
	if err := h.watchScenario(context.Background(), "demo", failingChangeSender{err: sendErr}); !errors.Is(err, sendErr) {
		t.Fatalf("watch with a failing send = %v, want the send error", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.watchScenario(ctx, "demo", failingChangeSender{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("watch with a cancelled context = %v, want Canceled", err)
	}
}

func TestListProtocolTypes(t *testing.T) {
	minVal, maxVal := 1.0, 247.0
	mgmt := &fakeManagement{
		protocolTypes: []schema.ProtocolType{
			{
				ID:      "modbus_tcp",
				UI:      schema.NodeUI{Icon: "Network", Label: "Modbus TCP"},
				Runtime: schema.ProtocolRuntime{Module: "runner.protocols.modbus", Class: "ModbusStack"},
				Roles: []schema.ProtocolRole{
					{ID: "server", Label: "Server"},
					{ID: "client", Label: "Client"},
				},
				Config: []schema.FieldSpec{
					{Key: "device_id", Kind: "integer", Default: "1", Roles: []string{"client"}, Min: &minVal, Max: &maxVal},
				},
				Signals: schema.SignalSchema{
					Label:   "Registers",
					Address: schema.AddressSchema{Template: "{space}:{offset}"},
					Fields: []schema.FieldSpec{
						{Key: "space", Kind: "enum", Options: []schema.FieldOption{{Value: "hr", Label: "Holding register"}}},
					},
				},
			},
		},
	}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListProtocolTypes(context.Background(), connect.NewRequest(&heraclesv1.ListProtocolTypesRequest{}))
	if err != nil {
		t.Fatalf("ListProtocolTypes: %v", err)
	}
	types := resp.Msg.GetTypes()
	if len(types) != 1 {
		t.Fatalf("types = %+v, want 1 entry", types)
	}
	pt := types[0]
	if pt.GetId() != "modbus_tcp" || pt.GetUi().GetIcon() != "Network" {
		t.Fatalf("types[0] = %+v, want id modbus_tcp with UI icon Network", pt)
	}
	if pt.GetRuntime().GetModule() != "runner.protocols.modbus" || pt.GetRuntime().GetClassName() != "ModbusStack" {
		t.Fatalf("types[0].Runtime = %+v", pt.GetRuntime())
	}
	if len(pt.GetRoles()) != 2 || pt.GetRoles()[0].GetId() != "server" {
		t.Fatalf("types[0].Roles = %+v", pt.GetRoles())
	}
	if len(pt.GetConfig()) != 1 || pt.GetConfig()[0].GetMin() != 1 || pt.GetConfig()[0].GetMax() != 247 {
		t.Fatalf("types[0].Config = %+v", pt.GetConfig())
	}
	if pt.GetSignals().GetAddress().GetTemplate() != "{space}:{offset}" {
		t.Fatalf("types[0].Signals.Address = %+v", pt.GetSignals().GetAddress())
	}
	if len(pt.GetSignals().GetFields()) != 1 || pt.GetSignals().GetFields()[0].GetOptions()[0].GetValue() != "hr" {
		t.Fatalf("types[0].Signals.Fields = %+v", pt.GetSignals().GetFields())
	}
}

func TestListProtocolTypesError(t *testing.T) {
	mgmt := &fakeManagement{listProtocolTypesErr: fmt.Errorf("read protocol types dir: %w", fs.ErrNotExist)}
	client := newMgmtClient(t, mgmt)
	_, err := client.ListProtocolTypes(context.Background(), connect.NewRequest(&heraclesv1.ListProtocolTypesRequest{}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestGetScenarioFile(t *testing.T) {
	mgmt := &fakeManagement{getFileContent: "print('hi')"}
	client := newMgmtClient(t, mgmt)
	resp, err := client.GetScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioFileRequest{
		ScenarioId: "demo",
		Path:       "files/a.py",
	}))
	if err != nil {
		t.Fatalf("GetScenarioFile: %v", err)
	}
	if resp.Msg.GetContent() != "print('hi')" {
		t.Fatalf("content = %q", resp.Msg.GetContent())
	}
	if mgmt.gotGetFilePath != "files/a.py" {
		t.Fatalf("path = %q", mgmt.gotGetFilePath)
	}
}

func TestGetScenarioFileNotFound(t *testing.T) {
	mgmt := &fakeManagement{getFileErr: fmt.Errorf("read script: %w", fs.ErrNotExist)}
	client := newMgmtClient(t, mgmt)
	_, err := client.GetScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: "demo", Path: "files/a.py"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestDownloadScenarioFileStreamsChunks(t *testing.T) {
	// Body longer than the 8-byte chunk size, so it must span several frames.
	mgmt := &fakeManagement{downloadBody: "abcdefghijklmnopqrstuvwxyz"}
	client := newMgmtClient(t, mgmt)

	stream, err := client.DownloadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{
		ScenarioId: "demo",
		Path:       "images/a.png",
	}))
	if err != nil {
		t.Fatalf("DownloadScenarioFile: %v", err)
	}
	var got bytes.Buffer
	frames := 0
	for stream.Receive() {
		got.Write(stream.Msg().GetChunk())
		frames++
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream error: %v", err)
	}
	if got.String() != mgmt.downloadBody {
		t.Fatalf("reassembled %q, want %q", got.String(), mgmt.downloadBody)
	}
	if frames < 2 {
		t.Fatalf("expected multiple frames, got %d", frames)
	}
	if mgmt.gotDownloadPath != "images/a.png" {
		t.Fatalf("path = %q", mgmt.gotDownloadPath)
	}
}

// TestListOpenPlcVariablesOverWire checks a program's variables reach the
// client with every field, and a file that is not a program is
// InvalidArgument.
func TestListOpenPlcVariablesOverWire(t *testing.T) {
	mgmt := &fakeManagement{openplcVars: []orchestration.OpenPLCVariable{
		{Name: "LEVEL", Address: "%ID0", Type: "REAL"},
		{Name: "COUNT", Address: "%MD1", Type: "DINT", Reason: "not a REAL"},
	}}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListOpenPlcVariables(context.Background(), connect.NewRequest(&heraclesv1.ListOpenPlcVariablesRequest{ScenarioId: "demo", Path: "tank.zip"}))
	if err != nil {
		t.Fatalf("ListOpenPlcVariables: %v", err)
	}
	vars := resp.Msg.GetVariables()
	if len(vars) != 2 || vars[0].GetName() != "LEVEL" || vars[0].GetAddress() != "%ID0" || vars[0].GetType() != "REAL" ||
		!vars[0].GetSupported() || vars[1].GetSupported() || vars[1].GetReason() != "not a REAL" || mgmt.gotDownloadPath != "tank.zip" {
		t.Fatalf("variables = %+v", vars)
	}

	mgmt.openplcErr = fmt.Errorf("x: %w", orchestration.ErrNotOpenPLCProgram)
	_, err = client.ListOpenPlcVariables(context.Background(), connect.NewRequest(&heraclesv1.ListOpenPlcVariablesRequest{ScenarioId: "demo", Path: "notes.txt"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("not a program: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	mgmt.openplcErr = fmt.Errorf("x: %w", orchestration.ErrOpenPLCCompile)
	_, err = client.ListOpenPlcVariables(context.Background(), connect.NewRequest(&heraclesv1.ListOpenPlcVariablesRequest{ScenarioId: "demo", Path: "project.zip"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("does not compile: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestListEveryNodesSignalsOverWire checks a request without a node answers
// with every node's signals, and with why a node's code does not say.
func TestListEveryNodesSignalsOverWire(t *testing.T) {
	mgmt := &fakeManagement{allSignals: []orchestration.NodeSignals{
		{Node: "tank", Signals: []orchestration.NodeSignal{{Name: "level", Direction: orchestration.SignalDirectionOutput}}},
		{Node: "ctl", Err: errors.New("files/ctl.py: no INPUTS")},
	}}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListNodeSignals(context.Background(), connect.NewRequest(&heraclesv1.ListNodeSignalsRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("ListNodeSignals: %v", err)
	}
	nodes := resp.Msg.GetNodes()
	if len(nodes) != 2 || nodes[0].GetNode() != "tank" || nodes[0].GetSignals()[0].GetName() != "level" || nodes[0].GetError() != "" {
		t.Fatalf("nodes = %+v", nodes)
	}
	if nodes[1].GetNode() != "ctl" || nodes[1].GetError() != "files/ctl.py: no INPUTS" {
		t.Fatalf("ctl = %+v", nodes[1])
	}
}

// TestListNodeSignalsOverWire checks a node's signals reach the client with
// every field and direction, and each error its code.
func TestListNodeSignalsOverWire(t *testing.T) {
	mgmt := &fakeManagement{signals: []orchestration.NodeSignal{
		{Name: "level", Direction: orchestration.SignalDirectionInput, Address: "%ID0", Type: "REAL", Source: "files/p.zip"},
		{Name: "inflow", Direction: orchestration.SignalDirectionOutput, Source: "files/tank.py"},
		{Name: "count", Direction: orchestration.SignalDirectionMemory, Address: "%MD1", Type: "DINT", Source: "files/p.zip"},
	}}
	client := newMgmtClient(t, mgmt)
	req := connect.NewRequest(&heraclesv1.ListNodeSignalsRequest{ScenarioId: "demo", Node: "plc"})
	resp, err := client.ListNodeSignals(context.Background(), req)
	if err != nil {
		t.Fatalf("ListNodeSignals: %v", err)
	}
	got := resp.Msg.GetSignals()
	if len(got) != 3 || mgmt.gotID != "demo" || mgmt.gotNode != "plc" {
		t.Fatalf("signals = %+v for %s/%s", got, mgmt.gotID, mgmt.gotNode)
	}
	first := got[0]
	if first.GetName() != "level" || first.GetDirection() != heraclesv1.SignalDirection_SIGNAL_DIRECTION_INPUT ||
		first.GetAddress() != "%ID0" || first.GetType() != "REAL" || first.GetSource() != "files/p.zip" {
		t.Errorf("first signal = %+v", first)
	}
	if got[1].GetDirection() != heraclesv1.SignalDirection_SIGNAL_DIRECTION_OUTPUT || got[2].GetDirection() != heraclesv1.SignalDirection_SIGNAL_DIRECTION_MEMORY {
		t.Errorf("directions = %v, %v", got[1].GetDirection(), got[2].GetDirection())
	}
	cases := []struct {
		err  error
		code connect.Code
	}{
		{fmt.Errorf("x: %w: %w", orchestration.ErrNodeSignals, fs.ErrNotExist), connect.CodeFailedPrecondition},
		{fmt.Errorf("x: %w", orchestration.ErrNodeNotInScenario), connect.CodeNotFound},
		{fmt.Errorf("x: %w", fs.ErrNotExist), connect.CodeNotFound},
		{errors.New("disk on fire"), connect.CodeInternal},
	}
	for _, tc := range cases {
		mgmt.signalsErr = tc.err
		if _, err := client.ListNodeSignals(context.Background(), req); connect.CodeOf(err) != tc.code {
			t.Errorf("%v: code = %v, want %v", tc.err, connect.CodeOf(err), tc.code)
		}
	}
	if _, err := client.ListNodeSignals(context.Background(), connect.NewRequest(&heraclesv1.ListNodeSignalsRequest{Node: "plc"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no scenario id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestDownloadScenarioFileNotFound(t *testing.T) {
	mgmt := &fakeManagement{downloadErr: fmt.Errorf("scenario file %q: %w", "images/a.png", orchestration.ErrScenarioFileNotFound)}
	client := newMgmtClient(t, mgmt)
	stream, err := client.DownloadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{ScenarioId: "demo", Path: "images/a.png"}))
	if err == nil {
		// The error may surface on first Receive for a server stream.
		stream.Receive()
		err = stream.Err()
	}
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound (err %v)", connect.CodeOf(err), err)
	}
}

func TestDownloadScenarioFileEmptyIDIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	stream, err := client.DownloadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{ScenarioId: "  ", Path: "images/a.png"}))
	if err == nil {
		stream.Receive()
		err = stream.Err()
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestPutScenarioFile(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	_, err := client.PutScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.PutScenarioFileRequest{
		ScenarioId: "demo",
		Path:       "files/a.py",
		Content:    "print('hi')",
	}))
	if err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}
	if mgmt.gotPutFilePath != "files/a.py" || mgmt.gotPutFileContent != "print('hi')" {
		t.Fatalf("path/content = %q/%q", mgmt.gotPutFilePath, mgmt.gotPutFileContent)
	}
}

func TestPutScenarioFileInvalid(t *testing.T) {
	mgmt := &fakeManagement{putFileErr: fmt.Errorf("unsafe script path %q", "../etc/passwd")}
	client := newMgmtClient(t, mgmt)
	_, err := client.PutScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.PutScenarioFileRequest{
		ScenarioId: "demo",
		Path:       "../etc/passwd",
		Content:    "x",
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// refImageNode is the smallest valid type body as the wire carries it: an
// image runtime pulling a prebuilt ref.
func refImageNode(ref string) *heraclesv1.Node {
	return &heraclesv1.Node{
		Runtime: heraclesv1.Runtime_RUNTIME_IMAGE,
		Image:   &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Ref{Ref: ref}},
	}
}

func TestCreateNodeType(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateNodeTypeRequest{Id: "my_box", Node: refImageNode("debian:12-slim")}
	if _, err := client.CreateNodeType(context.Background(), connect.NewRequest(req)); err != nil {
		t.Fatalf("CreateNodeType: %v", err)
	}
	if mgmt.gotTypeID != "my_box" || mgmt.gotTypeNode.Image == nil ||
		mgmt.gotTypeNode.Image.Ref != "debian:12-slim" {
		t.Fatalf("got = %q/%+v, want the authored id and node", mgmt.gotTypeID, mgmt.gotTypeNode)
	}
}

func TestCreateNodeTypeExistingIsConflict(t *testing.T) {
	mgmt := &fakeManagement{createTypeErr: fmt.Errorf("node type %q: %w", "kali", orchestration.ErrNodeTypeExists)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateNodeTypeRequest{Id: "kali", Node: refImageNode("x")}
	_, err := client.CreateNodeType(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}

func TestCreateNodeTypeBadBodyIsInvalid(t *testing.T) {
	mgmt := &fakeManagement{createTypeErr: fmt.Errorf("node type %q: invalid", "my_box")}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateNodeTypeRequest{Id: "my_box", Node: refImageNode("x")}
	_, err := client.CreateNodeType(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestUpdateNodeType(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.UpdateNodeTypeRequest{Id: "my_box", Node: refImageNode("alpine:3.20"), ExpectedRevision: "t1"}
	resp, err := client.UpdateNodeType(context.Background(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("UpdateNodeType: %v", err)
	}
	if mgmt.gotTypeID != "my_box" || mgmt.gotTypeNode.Image == nil ||
		mgmt.gotTypeNode.Image.Ref != "alpine:3.20" {
		t.Fatalf("got = %q/%+v, want the authored id and node", mgmt.gotTypeID, mgmt.gotTypeNode)
	}
	if mgmt.gotExpected != "t1" || resp.Msg.GetRevision() != "t2" {
		t.Fatalf("revisions = %q/%q, want t1 forwarded and t2 returned", mgmt.gotExpected, resp.Msg.GetRevision())
	}
}

// TestUpdateNodeTypeStaleIsAborted checks a stale expected revision surfaces
// as ABORTED, the code the frontend reads as a conflict.
func TestUpdateNodeTypeStaleIsAborted(t *testing.T) {
	mgmt := &fakeManagement{updateTypeErr: fmt.Errorf("node type %q: %w", "my_box", orchestration.ErrNodeTypeStale)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.UpdateNodeTypeRequest{Id: "my_box", Node: refImageNode("x"), ExpectedRevision: "old"}
	_, err := client.UpdateNodeType(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("code = %v, want Aborted", connect.CodeOf(err))
	}
}

func TestUpdateNodeTypeMissingIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{updateTypeErr: fmt.Errorf("node type %q: %w", "absent", orchestration.ErrNodeTypeNotFound)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.UpdateNodeTypeRequest{Id: "absent", Node: refImageNode("x"), ExpectedRevision: "t1"}
	_, err := client.UpdateNodeType(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestDeleteNodeType(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	if _, err := client.DeleteNodeType(context.Background(), connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: "my_box", ExpectedRevision: "t1"})); err != nil {
		t.Fatalf("DeleteNodeType: %v", err)
	}
	if mgmt.gotTypeID != "my_box" || mgmt.gotExpected != "t1" {
		t.Fatalf("got (%q, %q), want (my_box, t1)", mgmt.gotTypeID, mgmt.gotExpected)
	}
}

func TestDeleteNodeTypeMissingIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{deleteTypeErr: fmt.Errorf("node type %q: %w", "kali", orchestration.ErrNodeTypeNotFound)}
	client := newMgmtClient(t, mgmt)
	_, err := client.DeleteNodeType(context.Background(), connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: "kali", ExpectedRevision: "t1"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestListVMImages(t *testing.T) {
	modified := time.Unix(1700000000, 0)
	mgmt := &fakeManagement{vmImages: orchestration.VMImageListing{
		Images: []orchestration.VMImage{{Name: "debian12.qcow2", SizeBytes: 1024, ModifiedAt: modified, UsedBy: []orchestration.VMImageUser{
			{Kind: orchestration.VMImageUserNodeType, ID: "debian_vm", Name: "Debian VM"},
			{Kind: orchestration.VMImageUserScenario, ID: "demo", Name: "Demo"},
		}}},
		FreeBytes:      math.MaxUint64,
		MaxUploadBytes: 4096,
	}}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListVMImages(context.Background(), connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
	if err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	if len(resp.Msg.GetImages()) != 1 || resp.Msg.GetImages()[0].GetName() != "debian12.qcow2" {
		t.Fatalf("images = %v", resp.Msg.GetImages())
	}
	img := resp.Msg.GetImages()[0]
	if img.GetSizeBytes() != 1024 || !img.GetModifiedAt().AsTime().Equal(modified) {
		t.Fatalf("image = %v, want 1024 bytes modified at %v", img, modified)
	}
	users := img.GetUsedBy()
	if len(users) != 2 ||
		users[0].GetKind() != heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_NODE_TYPE || users[0].GetId() != "debian_vm" || users[0].GetName() != "Debian VM" ||
		users[1].GetKind() != heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_SCENARIO || users[1].GetId() != "demo" || users[1].GetName() != "Demo" {
		t.Fatalf("used_by = %v, want the node type then the scenario", users)
	}
	// A free space past int64 is clamped, never wrapped negative.
	if resp.Msg.GetFreeBytes() != math.MaxInt64 || resp.Msg.GetMaxUploadBytes() != 4096 {
		t.Fatalf("free = %d, max upload = %d; want MaxInt64 and 4096", resp.Msg.GetFreeBytes(), resp.Msg.GetMaxUploadBytes())
	}
}

// TestListVMImagesDetection checks each image's format, roles, problem, fix
// and unreadable flag reach the wire, with the library's folder, disk size
// and KVM answer, and that every format, role and fix has a wire value.
func TestListVMImagesDetection(t *testing.T) {
	mgmt := &fakeManagement{vmImages: orchestration.VMImageListing{
		Images: []orchestration.VMImage{
			{Name: "a.qcow2", Info: orchestration.VMImageInfo{
				Format: orchestration.VMImageFormatQcow2, FormatText: "qcow2 v3", VirtualBytes: math.MaxUint64,
				UsableAs: []orchestration.VMImageRole{orchestration.VMImageRoleDisk, orchestration.VMImageRoleKernel, orchestration.VMImageRoleUSB},
			}},
			{Name: "b.vmdk", Info: orchestration.VMImageInfo{
				Format: orchestration.VMImageFormatVMDK, FormatText: "VMware disk (vmdk)", Problem: "Convert it.", Fix: orchestration.VMImageFixConvert,
			}},
			{Name: "c.img", Unreadable: true, Info: orchestration.VMImageInfo{Format: orchestration.VMImageFormatUnknown, FormatText: "Unreadable", Problem: "Cannot read."}},
		},
		TotalBytes: 8192,
		Folder:     "/srv/heracles/vm",
		KVMUsable:  true,
	}}
	resp, err := newMgmtClient(t, mgmt).ListVMImages(context.Background(), connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
	if err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	if resp.Msg.GetTotalBytes() != 8192 || resp.Msg.GetFolder() != "/srv/heracles/vm" || !resp.Msg.GetKvmUsable() {
		t.Fatalf("response = %v, want 8192 total bytes, the folder and a usable KVM", resp.Msg)
	}
	images := resp.Msg.GetImages()
	wantRoles := []heraclesv1.VMImageRole{heraclesv1.VMImageRole_VM_IMAGE_ROLE_DISK, heraclesv1.VMImageRole_VM_IMAGE_ROLE_KERNEL, heraclesv1.VMImageRole_VM_IMAGE_ROLE_USB}
	// A virtual size past int64 is clamped, never wrapped negative.
	if a := images[0]; a.GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_QCOW2 || a.GetFormatText() != "qcow2 v3" ||
		a.GetVirtualSizeBytes() != math.MaxInt64 || !slices.Equal(a.GetUsableAs(), wantRoles) ||
		a.GetProblem() != "" || a.GetFix() != heraclesv1.VMImageFix_VM_IMAGE_FIX_UNSPECIFIED || a.GetUnreadable() {
		t.Fatalf("a.qcow2 = %v, want a qcow2 usable in every role with no problem", a)
	}
	if b := images[1]; b.GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_VMDK || len(b.GetUsableAs()) != 0 ||
		b.GetProblem() != "Convert it." || b.GetFix() != heraclesv1.VMImageFix_VM_IMAGE_FIX_CONVERT {
		t.Fatalf("b.vmdk = %v, want a vmdk to convert", b)
	}
	if c := images[2]; c.GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_UNKNOWN || !c.GetUnreadable() || c.GetProblem() != "Cannot read." {
		t.Fatalf("c.img = %v, want an unreadable image of unknown format", c)
	}
	if len(vmImageFormatToProto) != len(heraclesv1.VMImageFormat_name)-1 || len(vmImageRoleToProto) != len(heraclesv1.VMImageRole_name)-1 ||
		len(vmImageFixToProto) != len(heraclesv1.VMImageFix_name)-1 {
		t.Fatal("a wire format, role or fix has no backend value mapped to it")
	}
}

// TestInspectVMImage checks the name and the header reach Management and
// the verdict comes back as a listed image's would, without the facts only
// a stored file has, next to the name's problem.
func TestInspectVMImage(t *testing.T) {
	mgmt := &fakeManagement{inspection: orchestration.VMImageInspection{
		Info: orchestration.VMImageInfo{
			Format: orchestration.VMImageFormatLinux, FormatText: "Linux kernel (bzImage, boot protocol 2.15)",
			UsableAs: []orchestration.VMImageRole{orchestration.VMImageRoleKernel}, Problem: "It needs its own initramfs.",
		},
		NameProblem: `vm image "vmlinuz": vm image already exists`,
		NameTaken:   true,
	}}
	resp, err := newMgmtClient(t, mgmt).InspectVMImage(context.Background(), connect.NewRequest(&heraclesv1.InspectVMImageRequest{Name: "vmlinuz", Header: []byte("first bytes")}))
	if err != nil {
		t.Fatalf("InspectVMImage: %v", err)
	}
	if mgmt.gotInspectName != "vmlinuz" || string(mgmt.gotInspectHeader) != "first bytes" {
		t.Fatalf("Management got %q and %q, want the request's name and header", mgmt.gotInspectName, mgmt.gotInspectHeader)
	}
	img := resp.Msg.GetImage()
	if img.GetName() != "vmlinuz" || img.GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_LINUX_KERNEL ||
		img.GetFormatText() != "Linux kernel (bzImage, boot protocol 2.15)" || img.GetProblem() != "It needs its own initramfs." ||
		!slices.Equal(img.GetUsableAs(), []heraclesv1.VMImageRole{heraclesv1.VMImageRole_VM_IMAGE_ROLE_KERNEL}) {
		t.Fatalf("image = %v, want the Linux kernel verdict under the request's name", img)
	}
	if img.GetModifiedAt() != nil || img.GetSizeBytes() != 0 || len(img.GetUsedBy()) != 0 || img.GetUnreadable() {
		t.Fatalf("image = %v, want no fact of a stored file", img)
	}
	if resp.Msg.GetNameProblem() != `vm image "vmlinuz": vm image already exists` || !resp.Msg.GetNameTaken() {
		t.Fatalf("name = %q taken %v, want the taken name's problem", resp.Msg.GetNameProblem(), resp.Msg.GetNameTaken())
	}
}

// TestInspectVMImageErrors checks a header longer than a verdict reads is
// InvalidArgument and any other failure Internal.
func TestInspectVMImageErrors(t *testing.T) {
	cases := []struct {
		err  error
		want connect.Code
	}{
		{fmt.Errorf("%w: got 70000 bytes", orchestration.ErrVMImageHeaderTooLong), connect.CodeInvalidArgument},
		{errors.New("stat failed"), connect.CodeInternal},
		{context.Canceled, connect.CodeCanceled},
	}
	for _, c := range cases {
		client := newMgmtClient(t, &fakeManagement{inspectErr: c.err})
		_, err := client.InspectVMImage(context.Background(), connect.NewRequest(&heraclesv1.InspectVMImageRequest{Name: "a.img"}))
		if connect.CodeOf(err) != c.want {
			t.Errorf("InspectVMImage failing with %v: code = %v, want %v", c.err, connect.CodeOf(err), c.want)
		}
	}
}

// TestDuplicateScenario checks the source, its expected revision, the new
// id and the name reach Management and the copy's revision comes back.
func TestDuplicateScenario(t *testing.T) {
	mgmt := &fakeManagement{revision: "rev-copy"}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.DuplicateScenarioRequest{ScenarioId: "demo", ExpectedRevision: "rev-1", Id: "copy", Name: "The Copy"}
	resp, err := client.DuplicateScenario(context.Background(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("DuplicateScenario: %v", err)
	}
	if mgmt.gotDuplicateSource != "demo" || mgmt.gotExpected != "rev-1" || mgmt.gotID != "copy" || mgmt.gotCreateName != "The Copy" {
		t.Fatalf("got = %q at %q as %q/%q", mgmt.gotDuplicateSource, mgmt.gotExpected, mgmt.gotID, mgmt.gotCreateName)
	}
	if resp.Msg.GetRevision() != "rev-copy" {
		t.Fatalf("revision = %q, want rev-copy", resp.Msg.GetRevision())
	}
}

// TestDuplicateScenarioErrors checks each refusal's code: a blank id, a
// taken id, an unknown source, a stale revision (with its SourceConflict
// detail) and an invalid new id.
func TestDuplicateScenarioErrors(t *testing.T) {
	cases := []struct {
		name string
		req  *heraclesv1.DuplicateScenarioRequest
		err  error
		want connect.Code
	}{
		{"blank source", &heraclesv1.DuplicateScenarioRequest{Id: "copy"}, nil, connect.CodeInvalidArgument},
		{"blank id", &heraclesv1.DuplicateScenarioRequest{ScenarioId: "demo", Id: " "}, nil, connect.CodeInvalidArgument},
		{"taken id", nil, fmt.Errorf("scenario %q: %w", "copy", orchestration.ErrScenarioExists), connect.CodeAlreadyExists},
		{"unknown source", nil, fmt.Errorf("scenario %q: %w", "demo", fs.ErrNotExist), connect.CodeNotFound},
		{"stale revision", nil, fmt.Errorf("scenario %q: %w", "demo", orchestration.ErrStaleRevision), connect.CodeAborted},
		{"missing revision", nil, orchestration.ErrRevisionRequired, connect.CodeInvalidArgument},
		{"invalid id", nil, errors.New(`invalid scenario id "a/b"`), connect.CodeInvalidArgument},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := newMgmtClient(t, &fakeManagement{duplicateErr: c.err})
			req := c.req
			if req == nil {
				req = &heraclesv1.DuplicateScenarioRequest{ScenarioId: "demo", ExpectedRevision: "rev-1", Id: "copy"}
			}
			_, err := client.DuplicateScenario(context.Background(), connect.NewRequest(req))
			if connect.CodeOf(err) != c.want {
				t.Fatalf("code = %v, want %v (%v)", connect.CodeOf(err), c.want, err)
			}
		})
	}
}

// TestRenderNodeType checks the id and node reach Management and its YAML
// comes back verbatim.
func TestRenderNodeType(t *testing.T) {
	mgmt := &fakeManagement{renderYAML: "runtime: image\n"}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.RenderNodeTypeRequest{Id: "my_box", Node: refImageNode("alpine:3.20")}
	resp, err := client.RenderNodeType(context.Background(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("RenderNodeType: %v", err)
	}
	if mgmt.gotTypeID != "my_box" || mgmt.gotTypeNode.Image == nil || mgmt.gotTypeNode.Image.Ref != "alpine:3.20" {
		t.Fatalf("got = %q/%+v, want the authored id and node", mgmt.gotTypeID, mgmt.gotTypeNode)
	}
	if resp.Msg.GetYaml() != "runtime: image\n" {
		t.Fatalf("yaml = %q", resp.Msg.GetYaml())
	}
}

// TestRenderNodeTypeInvalid checks a blank id and a definition a save would
// refuse are both INVALID_ARGUMENT, the second with the save's message.
func TestRenderNodeTypeInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	if _, err := client.RenderNodeType(context.Background(), connect.NewRequest(&heraclesv1.RenderNodeTypeRequest{Node: refImageNode("x")})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank id: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	client = newMgmtClient(t, &fakeManagement{renderErr: errors.New(`invalid node type id "Bad"`)})
	_, err := client.RenderNodeType(context.Background(), connect.NewRequest(&heraclesv1.RenderNodeTypeRequest{Id: "Bad", Node: refImageNode("x")}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), `invalid node type id "Bad"`) {
		t.Fatalf("invalid type = %v, want InvalidArgument with the save's message", err)
	}
}

func TestListVMImagesError(t *testing.T) {
	mgmt := &fakeManagement{listVMImagesErr: errors.New("read failed")}
	client := newMgmtClient(t, mgmt)
	_, err := client.ListVMImages(context.Background(), connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

func TestDeleteVMImage(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	if _, err := client.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: "debian12.qcow2"})); err != nil {
		t.Fatalf("DeleteVMImage: %v", err)
	}
	if mgmt.gotDeleteName != "debian12.qcow2" {
		t.Fatalf("gotDeleteName = %q, want debian12.qcow2", mgmt.gotDeleteName)
	}
}

func TestDeleteVMImageMissingIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{deleteVMImgErr: fmt.Errorf("vm image %q: %w", "ghost.qcow2", orchestration.ErrVMImageNotFound)}
	client := newMgmtClient(t, mgmt)
	_, err := client.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: "ghost.qcow2"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestListScenarioFiles(t *testing.T) {
	mgmt := &fakeManagement{scenarioFiles: []orchestration.FileEntry{{Path: "plc", IsDir: true}, {Path: "plc/a.bin", SizeBytes: 3}}}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListScenarioFiles(context.Background(), connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("ListScenarioFiles: %v", err)
	}
	if mgmt.gotID != "demo" {
		t.Fatalf("gotID = %q, want demo", mgmt.gotID)
	}
	if len(resp.Msg.GetEntries()) != 2 {
		t.Fatalf("entries = %v", resp.Msg.GetEntries())
	}
	if !resp.Msg.GetEntries()[0].GetIsDir() || resp.Msg.GetEntries()[1].GetSizeBytes() != 3 {
		t.Fatalf("entries = %v", resp.Msg.GetEntries())
	}
}

func TestUploadScenarioFile(t *testing.T) {
	mgmt := &fakeManagement{readUploadFileSrc: true}
	client := newMgmtClient(t, mgmt)

	_, err := client.UploadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.UploadScenarioFileRequest{
		ScenarioId: "demo",
		Path:       "files/a.bin",
		Content:    []byte("hello world"),
	}))
	if err != nil {
		t.Fatalf("UploadScenarioFile: %v", err)
	}
	if mgmt.gotID != "demo" || mgmt.gotUploadFilePath != "files/a.bin" {
		t.Fatalf("gotID = %q, gotUploadFilePath = %q", mgmt.gotID, mgmt.gotUploadFilePath)
	}
	if string(mgmt.gotUploadFileBytes) != "hello world" {
		t.Fatalf("content = %q, want %q", mgmt.gotUploadFileBytes, "hello world")
	}
}

func TestUploadScenarioFileEmptyIDIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	_, err := client.UploadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.UploadScenarioFileRequest{
		ScenarioId: "  ",
		Path:       "files/a.bin",
		Content:    []byte("x"),
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestUploadScenarioFileRejectsOversized(t *testing.T) {
	mgmt := &fakeManagement{uploadFileErr: fmt.Errorf("file %q exceeds the byte limit", "files/a.bin")}
	client := newMgmtClient(t, mgmt)
	_, err := client.UploadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.UploadScenarioFileRequest{
		ScenarioId: "demo",
		Path:       "files/a.bin",
		Content:    []byte("x"),
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestDeleteScenarioFile(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	if _, err := client.DeleteScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DeleteScenarioFileRequest{ScenarioId: "demo", Path: "files/a.bin"})); err != nil {
		t.Fatalf("DeleteScenarioFile: %v", err)
	}
	if mgmt.gotDeleteFilePath != "files/a.bin" {
		t.Fatalf("gotDeleteFilePath = %q", mgmt.gotDeleteFilePath)
	}
}

func TestDeleteScenarioFileNotEmptyIsFailedPrecondition(t *testing.T) {
	mgmt := &fakeManagement{deleteFileErr: fmt.Errorf("scenario directory %q: %w", "files/dir", orchestration.ErrScenarioFileNotEmpty)}
	client := newMgmtClient(t, mgmt)
	_, err := client.DeleteScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DeleteScenarioFileRequest{ScenarioId: "demo", Path: "files/dir"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", connect.CodeOf(err))
	}
}

func TestMakeScenarioDirectory(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	if _, err := client.MakeScenarioDirectory(context.Background(), connect.NewRequest(&heraclesv1.MakeScenarioDirectoryRequest{ScenarioId: "demo", Path: "files/plc"})); err != nil {
		t.Fatalf("MakeScenarioDirectory: %v", err)
	}
	if mgmt.gotMkdirPath != "files/plc" {
		t.Fatalf("gotMkdirPath = %q", mgmt.gotMkdirPath)
	}
}

func TestMakeScenarioDirectoryExistingIsConflict(t *testing.T) {
	mgmt := &fakeManagement{mkdirErr: fmt.Errorf("scenario path %q: %w", "files/plc", orchestration.ErrScenarioFileExists)}
	client := newMgmtClient(t, mgmt)
	_, err := client.MakeScenarioDirectory(context.Background(), connect.NewRequest(&heraclesv1.MakeScenarioDirectoryRequest{ScenarioId: "demo", Path: "files/plc"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}

func TestRenameScenarioFile(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	if _, err := client.RenameScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.RenameScenarioFileRequest{ScenarioId: "demo", OldPath: "files/a.bin", NewPath: "files/plc/a.bin"})); err != nil {
		t.Fatalf("RenameScenarioFile: %v", err)
	}
	if mgmt.gotRenameOldPath != "files/a.bin" || mgmt.gotRenameNewPath != "files/plc/a.bin" {
		t.Fatalf("gotRenameOldPath = %q, gotRenameNewPath = %q", mgmt.gotRenameOldPath, mgmt.gotRenameNewPath)
	}
}

func TestRenameScenarioFileNotFoundIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{renameFileErr: fmt.Errorf("scenario file %q: %w", "files/absent.bin", orchestration.ErrScenarioFileNotFound)}
	client := newMgmtClient(t, mgmt)
	_, err := client.RenameScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.RenameScenarioFileRequest{ScenarioId: "demo", OldPath: "files/absent.bin", NewPath: "files/b.bin"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestRenameScenarioFileExistingIsConflict(t *testing.T) {
	mgmt := &fakeManagement{renameFileErr: fmt.Errorf("scenario path %q: %w", "files/b.bin", orchestration.ErrScenarioFileExists)}
	client := newMgmtClient(t, mgmt)
	_, err := client.RenameScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.RenameScenarioFileRequest{ScenarioId: "demo", OldPath: "files/a.bin", NewPath: "files/b.bin"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}

// TestGetPutTopologyBuses checks a scenario's buses cross the wire both
// ways: GetTopology encodes them, and a PutTopology hands the decoded buses,
// line settings included, to the management layer.
func TestGetPutTopologyBuses(t *testing.T) {
	buses := []schema.Bus{
		{Name: "canbus-01", Kind: schema.BusKindCAN, Members: []string{"a", "b"}, CAN: &schema.CANBus{Bitrate: 250000}},
		{Name: "canbus-02", Kind: schema.BusKindCAN, Members: []string{"a", "b"}},
	}
	mgmt := &fakeManagement{topologyBuses: buses}
	client := newMgmtClient(t, mgmt)

	resp, err := client.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	if got := resp.Msg.GetBuses(); len(got) != 2 || got[0].GetCan().GetBitrate() != 250000 || got[1].GetName() != "canbus-02" || got[1].GetCan() != nil {
		t.Fatalf("buses = %+v", got)
	}

	put := &heraclesv1.PutTopologyRequest{ScenarioId: "demo", Topology: resp.Msg}
	if _, err := client.PutTopology(context.Background(), connect.NewRequest(put)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	if !reflect.DeepEqual(mgmt.gotPutBuses, buses) {
		t.Fatalf("gotPutBuses = %+v, want %+v", mgmt.gotPutBuses, buses)
	}
}

// TestGetPutTopologyAnnotations checks the canvas drawing layer crosses the
// wire both ways, one case per annotation kind: GetTopology encodes them
// into the right oneof variant, and a PutTopology hands the decoded
// annotations to the management layer unchanged.
func TestGetPutTopologyAnnotations(t *testing.T) {
	bendX, bendY := 1.5, -2.5
	annotations := []schema.Annotation{
		{ID: "a1", Kind: schema.AnnotationKindArrow, X1: 1, Y1: 2, X2: 3, Y2: 4, Color: "red", Dashed: true, DoubleHeaded: true, Protocol: "Modbus", BendX: &bendX, BendY: &bendY},
		{ID: "a2", Kind: schema.AnnotationKindBoundary, X1: 5, Y1: 6, X2: 7, Y2: 8, Color: "blue", Label: "IT/OT"},
		{ID: "a3", Kind: schema.AnnotationKindZone, X: 10, Y: 20, W: 100, H: 50, Color: "green", Label: "DMZ"},
		{ID: "a4", Kind: schema.AnnotationKindSubnetLabel, X: 30, Y: 40, W: 80, H: 30, Color: "yellow", Label: "10.0.0.0/24", Sublabel: "plant floor"},
		{ID: "a5", Kind: schema.AnnotationKindText, X: 50, Y: 60, W: 200, H: 80, Color: "white", Text: "note"},
		{ID: "a6", Kind: schema.AnnotationKindImage, X: 70, Y: 80, W: 120, H: 90, Path: "files/photo.png", AspectRatio: 1.333},
		{ID: "a7", Kind: schema.AnnotationKindShape, X: 90, Y: 100, W: 60, H: 40, Color: "orange", Geometry: schema.ShapeGeometryEllipse, Filled: true, Dashed: true, Label: "cell"},
	}
	mgmt := &fakeManagement{topologyAnnotations: annotations}
	client := newMgmtClient(t, mgmt)

	resp, err := client.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	got := resp.Msg.GetAnnotations()
	if len(got) != 7 {
		t.Fatalf("annotations = %+v, want 7 entries", got)
	}
	if got[0].GetArrow().GetId() != "a1" || !got[0].GetArrow().GetDoubleHeaded() || got[0].GetArrow().GetBend().GetX() != 1.5 {
		t.Fatalf("arrow = %+v", got[0].GetArrow())
	}
	if got[1].GetBoundary().GetLabel() != "IT/OT" {
		t.Fatalf("boundary = %+v", got[1].GetBoundary())
	}
	if got[2].GetZone().GetLabel() != "DMZ" {
		t.Fatalf("zone = %+v", got[2].GetZone())
	}
	if got[3].GetSubnetLabel().GetSublabel() != "plant floor" {
		t.Fatalf("subnetLabel = %+v", got[3].GetSubnetLabel())
	}
	if got[4].GetText().GetText() != "note" {
		t.Fatalf("text = %+v", got[4].GetText())
	}
	if got[5].GetImage().GetPath() != "files/photo.png" {
		t.Fatalf("image = %+v", got[5].GetImage())
	}
	if s := got[6].GetBasicShape(); s.GetGeometry() != heraclesv1.ShapeGeometry_SHAPE_GEOMETRY_ELLIPSE || !s.GetFilled() || !s.GetDashed() || s.GetLabel() != "cell" {
		t.Fatalf("shape = %+v", s)
	}

	put := &heraclesv1.PutTopologyRequest{ScenarioId: "demo", Topology: resp.Msg}
	if _, err := client.PutTopology(context.Background(), connect.NewRequest(put)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	if len(mgmt.gotPutAnnotations) != 7 || mgmt.gotPutAnnotations[0].ID != "a1" || mgmt.gotPutAnnotations[4].Text != "note" {
		t.Fatalf("gotPutAnnotations = %+v", mgmt.gotPutAnnotations)
	}
	if mgmt.gotPutAnnotations[6] != annotations[6] {
		t.Fatalf("shape = %+v, want %+v", mgmt.gotPutAnnotations[6], annotations[6])
	}
}

// TestPutTopologyUnspecifiedShapeGeometryIsInvalid checks a shape annotation
// without a geometry is refused as a client mistake.
func TestPutTopologyUnspecifiedShapeGeometryIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	req := &heraclesv1.PutTopologyRequest{
		ScenarioId: "demo",
		Topology: &heraclesv1.Topology{Annotations: []*heraclesv1.Annotation{{
			Shape: &heraclesv1.Annotation_BasicShape{BasicShape: &heraclesv1.ShapeAnnotation{Id: "s1"}},
		}}},
	}
	_, err := client.PutTopology(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestPutTopologyCarriesLinkRouteOffset checks a link's canvas route offset
// survives the wire in both directions.
func TestPutTopologyCarriesLinkRouteOffset(t *testing.T) {
	link := schema.Link{
		A:           schema.Endpoint{Node: "plc1", Iface: "eth0"},
		B:           schema.Endpoint{Node: "plc2", Iface: "eth0"},
		RouteOffset: 42,
	}
	mgmt := &fakeManagement{topologyLinks: []schema.Link{link}}
	client := newMgmtClient(t, mgmt)

	resp, err := client.GetTopology(context.Background(), connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	if got := resp.Msg.GetLinks()[0].GetRouteOffset(); got != 42 {
		t.Fatalf("route_offset = %v, want 42", got)
	}
	put := &heraclesv1.PutTopologyRequest{ScenarioId: "demo", Topology: resp.Msg}
	if _, err := client.PutTopology(context.Background(), connect.NewRequest(put)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	if len(mgmt.gotPutLinks) != 1 || mgmt.gotPutLinks[0] != link {
		t.Fatalf("gotPutLinks = %+v, want %+v", mgmt.gotPutLinks, link)
	}
}

// TestPutTopologyUnknownBusKindIsInvalid checks a bus with an unknown kind
// is refused as a client mistake before reaching the management layer.
func TestPutTopologyUnknownBusKindIsInvalid(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	req := &heraclesv1.PutTopologyRequest{
		ScenarioId: "demo",
		Topology:   &heraclesv1.Topology{Buses: []*heraclesv1.Bus{{Name: "b", Kind: heraclesv1.BusKind(99)}}},
	}
	_, err := client.PutTopology(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestNodeTypeEditsRequireIDAndRevision checks an update or delete without
// an id or an expected revision is refused before reaching the library.
func TestNodeTypeEditsRequireIDAndRevision(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"update without revision": func() error {
			_, err := client.UpdateNodeType(ctx, connect.NewRequest(&heraclesv1.UpdateNodeTypeRequest{Id: "box", Node: refImageNode("x")}))
			return err
		},
		"delete without revision": func() error {
			_, err := client.DeleteNodeType(ctx, connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: "box"}))
			return err
		},
		"delete without id": func() error {
			_, err := client.DeleteNodeType(ctx, connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{ExpectedRevision: "t1"}))
			return err
		},
		"create without id": func() error {
			_, err := client.CreateNodeType(ctx, connect.NewRequest(&heraclesv1.CreateNodeTypeRequest{Node: refImageNode("x")}))
			return err
		},
		"vm image without name": func() error {
			_, err := client.DeleteVMImage(ctx, connect.NewRequest(&heraclesv1.DeleteVMImageRequest{}))
			return err
		},
	} {
		if err := call(); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: code = %v, want InvalidArgument", name, connect.CodeOf(err))
		}
	}
	if mgmt.gotTypeID != "" || mgmt.gotDeleteName != "" {
		t.Fatalf("the library was reached: type %q, image %q", mgmt.gotTypeID, mgmt.gotDeleteName)
	}
}

// TestTrashOverTheWire checks the deleted scenarios are listed, restored and
// purged by name, and a name the trash does not hold is NotFound.
func TestTrashOverTheWire(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 11, 10, 15, 0, 0, time.UTC)
	mgmt := &fakeManagement{trash: []management.TrashedScenario{{Name: "lab.v2-x", Scenario: "lab.v2", DeletedAt: at}}}
	client := newMgmtClient(t, mgmt)
	list, err := client.ListTrash(ctx, connect.NewRequest(&heraclesv1.ListTrashRequest{}))
	if err != nil || len(list.Msg.GetScenarios()) != 1 {
		t.Fatalf("ListTrash = %+v, %v", list, err)
	}
	if s := list.Msg.GetScenarios()[0]; s.GetName() != "lab.v2-x" || s.GetScenarioId() != "lab.v2" || !s.GetDeletedAt().AsTime().Equal(at) {
		t.Fatalf("trashed scenario = %+v", s)
	}
	restore := connect.NewRequest(&heraclesv1.RestoreFromTrashRequest{Name: "lab.v2-x", ScenarioId: "back"})
	if resp, err := client.RestoreFromTrash(ctx, restore); err != nil || resp.Msg.GetRevision() != "r1" || mgmt.gotTrashName != "lab.v2-x" || mgmt.gotID != "back" {
		t.Fatalf("RestoreFromTrash = %+v, %v", resp, err)
	}
	mgmt.deleteErr = fmt.Errorf("%q: %w", "gone", orchestration.ErrNotInTrash)
	if _, err := client.PurgeFromTrash(ctx, connect.NewRequest(&heraclesv1.PurgeFromTrashRequest{Name: "gone"})); connect.CodeOf(err) != connect.CodeNotFound || mgmt.gotTrashName != "gone" {
		t.Fatalf("PurgeFromTrash of an unknown name = %v", err)
	}
	if _, err := client.RestoreFromTrash(ctx, connect.NewRequest(&heraclesv1.RestoreFromTrashRequest{Name: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("RestoreFromTrash without an id = %v", err)
	}
}

// TestGetScenarioFileNotText checks a file that is not text is a refusal that
// says what to do, not an internal error.
func TestGetScenarioFileNotText(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{getFileErr: fmt.Errorf("file %q: %w", "files/a.txt", orchestration.ErrScenarioFileNotText)})
	_, err := client.GetScenarioFile(t.Context(), connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: "demo", Path: "files/a.txt"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "download the file instead") {
		t.Fatalf("GetScenarioFile = %v", err)
	}
}
