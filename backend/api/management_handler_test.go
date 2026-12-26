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
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/session"
	"heracles/backend/orchestration/sources"

	"heracles/backend/orchestration"
	"heracles/backend/orchestration/management"
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// fakeManagement is a scriptable orchestration.Management for handler tests.
type fakeManagement struct {
	exportBody     string
	exportErr      error
	gotID          string
	gotWithSecrets bool

	gotBeginKind    string
	gotBeginSize    int64
	ignoredFiles    []string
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

	tutorials   []management.TutorialSection
	template    *schema.Scenario
	templateErr error
	// chapter and chapterErr are TutorialChapter's answer.
	chapter    management.TutorialChapter
	chapterErr error

	scenario          schema.Scenario
	getScenarioErr    error
	putTopoErr        error
	gotPutSignals     []schema.Signal
	gotPutNodes       []schema.Node
	gotPutLinks       []schema.Link
	gotPutBuses       []schema.Bus
	gotPutLayout      map[string]schema.NodeLayout
	gotPutBusLayout   map[string]schema.BusLayout
	gotPutAnnotations []schema.Annotation

	deleteErr    error
	trash        []management.TrashedScenario
	gotTrashName string

	gotUpdateDesc, gotUpdateIcon string
	updateMetadataErr            error

	nodeTypes    []schema.NodeType
	listTypesErr error

	// watchScenarioFn scripts WatchScenario; nil ends the stream at once.
	watchScenarioFn func(ctx context.Context, scenarioID string, emit func(revision string) error) error

	gotTypeID                                   string
	gotTypeNode                                 schema.Node
	createTypeErr, updateTypeErr, deleteTypeErr error
	typeFile                                    []byte
	typeFileErr                                 error
	imageUsers                                  []management.VMImageUser
	imageUsersErr                               error

	protocolTypes []schema.ProtocolType

	gotGetFilePath    string
	getFileContent    string
	getFileErr        error
	gotPutFilePath    string
	gotPutFileContent string
	putFileErr        error

	vmImages        management.VMImageListing
	listVMImagesErr error
	gotDeleteName   string
	deleteVMImgErr  error

	scenarioFiles     management.FileListing
	listFilesErr      error
	gotDeleteFilePath string
	deleteFileErr     error
	gotMkdirPath      string
	mkdirErr          error
	gotRenameOldPath  string
	gotRenameNewPath  string
	renameFileErr     error

	gotDownloadPath string
	downloadBody    string
	downloadErr     error
	// signals and signalsErr answer ListNodeSignals; gotNode records its node.
	signals    []management.NodeSignals
	signalsErr error
	gotNode    string
	// script and scriptErr answer NetworkScript; gotDevice records its device.
	script    string
	scriptErr error
	gotDevice schema.NetworkDeviceConfig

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

func (f *fakeManagement) DuplicateScenario(_ context.Context, sourceID, id, name string) error {
	f.gotDuplicateSource, f.gotID, f.gotCreateName = sourceID, id, name
	return f.duplicateErr
}

func (f *fakeManagement) CreateScenario(_ context.Context, id, name, description, icon, template string) error {
	f.gotID = id
	f.gotCreateName = name
	f.gotCreateDesc = description
	f.gotCreateIcon = icon
	f.gotCreateTemplate = template
	return f.createErr
}

func (f *fakeManagement) Template(_ context.Context, id string) (*schema.Scenario, error) {
	f.gotID = id
	return f.template, f.templateErr
}

func (f *fakeManagement) Tutorials() []management.TutorialSection {
	return f.tutorials
}

func (f *fakeManagement) TutorialChapter(slug string) (management.TutorialChapter, error) {
	f.gotID = slug
	return f.chapter, f.chapterErr
}

func (f *fakeManagement) GetScenario(_ context.Context, id string) (*schema.Scenario, string, error) {
	f.gotID = id
	if f.getScenarioErr != nil {
		return nil, "", f.getScenarioErr
	}
	return &f.scenario, f.revision, nil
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

func (f *fakeManagement) BeginImport(_ context.Context, id string, size int64) (string, int, error) {
	return f.begin("import", id, size)
}

func (f *fakeManagement) BeginVMImageUpload(_ context.Context, name string, size int64) (string, int, error) {
	return f.begin("vm image", name, size)
}

// begin records which upload a client opened and answers it.
func (f *fakeManagement) begin(kind, target string, size int64) (string, int, error) {
	f.gotBeginKind, f.gotBeginTarget, f.gotBeginSize = kind, target, size
	if f.beginErr != nil {
		return "", 0, f.beginErr
	}
	return "upload-1", 4096, nil
}

func (f *fakeManagement) AppendUpload(_ context.Context, id string, offset int64, chunk []byte) error {
	f.gotAppendID = id
	f.gotAppendOffset = offset
	f.gotAppendChunk = chunk
	return f.appendErr
}

func (f *fakeManagement) CommitUpload(_ context.Context, id string) ([]string, error) {
	f.gotCommitID = id
	return f.ignoredFiles, f.commitErr
}

func (f *fakeManagement) AbortUpload(_ context.Context, id string) error {
	f.gotAbortID = id
	return f.abortErr
}

func (f *fakeManagement) Delete(_ context.Context, id, expected string) error {
	f.gotID = id
	_, err := f.mutated(expected, f.deleteErr)
	return err
}

func (f *fakeManagement) ListTrash(context.Context) ([]management.TrashedScenario, error) {
	return f.trash, f.deleteErr
}

func (f *fakeManagement) RestoreFromTrash(_ context.Context, name, id string) error {
	f.gotTrashName, f.gotID = name, id
	return f.deleteErr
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

func (f *fakeManagement) ListNodeTypes(_ context.Context) ([]schema.NodeType, error) {
	if f.listTypesErr != nil {
		return nil, f.listTypesErr
	}
	return f.nodeTypes, nil
}

func (f *fakeManagement) WatchScenario(ctx context.Context, scenarioID string, emit func(revision string) error) error {
	if f.watchScenarioFn != nil {
		return f.watchScenarioFn(ctx, scenarioID, emit)
	}
	return nil
}

func (f *fakeManagement) CreateNodeType(_ context.Context, id string, node schema.Node) (string, error) {
	f.gotTypeID = id
	f.gotTypeNode = node
	return "t1", f.createTypeErr
}

func (f *fakeManagement) NodeTypeFile(_ context.Context, id string) (path string, text []byte, err error) {
	f.gotTypeID = id
	return "/custom/" + id + ".yaml", f.typeFile, f.typeFileErr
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

func (f *fakeManagement) ProtocolTypes() []schema.ProtocolType {
	return f.protocolTypes
}

func (f *fakeManagement) GetScenarioFile(_ context.Context, id, path string) (string, string, error) {
	f.gotID = id
	f.gotGetFilePath = path
	if f.getFileErr != nil {
		return "", "", f.getFileErr
	}
	return f.getFileContent, f.revision, nil
}

func (f *fakeManagement) PutScenarioFile(_ context.Context, id, expected, path string, content []byte) (string, error) {
	f.gotID = id
	f.gotPutFilePath = path
	f.gotPutFileContent = string(content)
	return f.mutated(expected, f.putFileErr)
}

func (f *fakeManagement) DownloadScenarioFile(_ context.Context, id, path string) (io.ReadCloser, error) {
	f.gotID = id
	f.gotDownloadPath = path
	if f.downloadErr != nil {
		return nil, f.downloadErr
	}
	return io.NopCloser(strings.NewReader(f.downloadBody)), nil
}

func (f *fakeManagement) ListNodeSignals(_ context.Context, id, node string) ([]management.NodeSignals, error) {
	f.gotID, f.gotNode = id, node
	return f.signals, f.signalsErr
}

func (f *fakeManagement) NetworkScript(device schema.NetworkDeviceConfig) (string, error) {
	f.gotDevice = device
	return f.script, f.scriptErr
}

func (f *fakeManagement) ListVMImages(_ context.Context) (management.VMImageListing, error) {
	if f.listVMImagesErr != nil {
		return management.VMImageListing{}, f.listVMImagesErr
	}
	return f.vmImages, nil
}

func (f *fakeManagement) ListVMImageUsers(_ context.Context) ([]management.VMImageUser, error) {
	return f.imageUsers, f.imageUsersErr
}

func (f *fakeManagement) DeleteVMImage(_ context.Context, name string) error {
	f.gotDeleteName = name
	return f.deleteVMImgErr
}

func (f *fakeManagement) ListScenarioFiles(_ context.Context, id string) (management.FileListing, string, error) {
	f.gotID = id
	if f.listFilesErr != nil {
		return management.FileListing{}, "", f.listFilesErr
	}
	return f.scenarioFiles, f.revision, nil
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

func newMgmtClient(t *testing.T, mgmt management.Management) heraclesv1connect.ManagementServiceClient {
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
		wantKind   string
		wantTarget string
	}{
		{
			"scenario import",
			&heraclesv1.BeginUploadRequest{SizeBytes: 7, Target: &heraclesv1.BeginUploadRequest_ScenarioImport{
				ScenarioImport: &heraclesv1.ScenarioImportTarget{ScenarioId: " copy "},
			}},
			"import", "copy",
		},
		{
			"vm image",
			&heraclesv1.BeginUploadRequest{SizeBytes: 7, Target: &heraclesv1.BeginUploadRequest_VmImage{
				VmImage: &heraclesv1.VMImageTarget{Name: "debian12.qcow2"},
			}},
			"vm image", "debian12.qcow2",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mgmt := &fakeManagement{}
			resp, err := newMgmtClient(t, mgmt).BeginUpload(context.Background(), connect.NewRequest(c.req))
			if err != nil {
				t.Fatalf("BeginUpload: %v", err)
			}
			if mgmt.gotBeginKind != c.wantKind || mgmt.gotBeginTarget != c.wantTarget || mgmt.gotBeginSize != 7 {
				t.Fatalf("got a %s of %q, %d bytes; want a %s of %q, 7 bytes", mgmt.gotBeginKind, mgmt.gotBeginTarget, mgmt.gotBeginSize, c.wantKind, c.wantTarget)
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
		{"too many sessions", &fakeManagement{beginErr: management.ErrTooManyUploads}, importTarget("demo"), connect.CodeResourceExhausted},
		{"full disk", &fakeManagement{beginErr: management.ErrNoSpace}, importTarget("demo"), connect.CodeResourceExhausted},
		{"existing scenario", &fakeManagement{beginErr: management.ErrScenarioExists}, importTarget("demo"), connect.CodeAlreadyExists},
		{"existing vm image", &fakeManagement{beginErr: management.ErrVMImageExists}, &heraclesv1.BeginUploadRequest{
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
	_, err := newMgmtClient(t, mgmt).AppendUpload(context.Background(), connect.NewRequest(&heraclesv1.AppendUploadRequest{
		UploadId: "upload-1", Offset: 6, Chunk: []byte("world"),
	}))
	if err != nil {
		t.Fatalf("AppendUpload: %v", err)
	}
	if mgmt.gotAppendID != "upload-1" || mgmt.gotAppendOffset != 6 || string(mgmt.gotAppendChunk) != "world" {
		t.Fatalf("got %q@%d %q, want upload-1@6 \"world\"", mgmt.gotAppendID, mgmt.gotAppendOffset, mgmt.gotAppendChunk)
	}
}

func TestUploadErrorCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"unknown session", management.ErrUploadNotFound, connect.CodeNotFound},
		{"offset mismatch", management.ErrUploadOffset, connect.CodeFailedPrecondition},
		{"over a limit", fmt.Errorf("%w: too large", management.ErrInvalidContent), connect.CodeInvalidArgument},
		{"full disk", errors.New("no space left on device"), connect.CodeInternal},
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
	mgmt := &fakeManagement{ignoredFiles: []string{"src/._a"}}
	client := newMgmtClient(t, mgmt)
	ctx := context.Background()
	committed, err := client.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: "c"}))
	if err != nil || !slices.Equal(committed.Msg.GetIgnoredFiles(), mgmt.ignoredFiles) {
		t.Fatalf("CommitUpload = %v, %v; want the files left out", committed, err)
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
	}
	if _, err := client.CreateScenario(context.Background(), connect.NewRequest(req)); err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}
	if mgmt.gotID != "demo" || mgmt.gotCreateName != "Demo Scenario" {
		t.Fatalf("got = %q/%q, want demo/Demo Scenario", mgmt.gotID, mgmt.gotCreateName)
	}
	if mgmt.gotCreateDesc != "A demo plant." || mgmt.gotCreateIcon != "Gauge" {
		t.Fatalf("got = %q/%q, want the authored description and icon", mgmt.gotCreateDesc, mgmt.gotCreateIcon)
	}
}

// TestCreateScenarioFromATemplate checks a template reaches Management, and one
// sent with a description or an icon of its own is refused before.
func TestCreateScenarioFromATemplate(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	for _, req := range []*heraclesv1.CreateScenarioRequest{
		{ScenarioId: "demo", Template: "first-process", Description: "Mine."},
		{ScenarioId: "demo", Template: "first-process", Icon: "Gauge"},
	} {
		if _, err := client.CreateScenario(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument || mgmt.gotID != "" {
			t.Errorf("CreateScenario(%v) = %v, want InvalidArgument", req, err)
		}
	}
	req := &heraclesv1.CreateScenarioRequest{ScenarioId: "demo", Name: "Demo", Template: "first-process"}
	if _, err := client.CreateScenario(t.Context(), connect.NewRequest(req)); err != nil || mgmt.gotCreateTemplate != "first-process" {
		t.Fatalf("CreateScenario = %v, template %q", err, mgmt.gotCreateTemplate)
	}
}

func TestCreateScenarioExistingIsConflict(t *testing.T) {
	mgmt := &fakeManagement{createErr: fmt.Errorf("scenario %q: %w", "demo", management.ErrScenarioExists)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateScenarioRequest{ScenarioId: "demo"}
	_, err := client.CreateScenario(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}

func TestCreateScenarioUnknownTemplateIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{createErr: fmt.Errorf("%w: %q", management.ErrTemplateNotFound, "absent")}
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

func TestGetScenario(t *testing.T) {
	mgmt := &fakeManagement{revision: "r1", scenario: schema.Scenario{
		Name: "Demo", Description: "A plant.", Icon: "Gauge",
		Topology: schema.Topology{
			Signals:   []schema.Signal{{ID: "level"}},
			Nodes:     []schema.Node{{Name: "plc1", Runtime: schema.RuntimeImage}},
			Links:     []schema.Link{{A: schema.Endpoint{Node: "plc1", Iface: "eth0"}, B: schema.Endpoint{Node: "plc2", Iface: "eth0"}}},
			Layout:    map[string]schema.NodeLayout{"plc1": {X: 10, Y: 20, Interfaces: []schema.InterfaceLayout{{Name: "eth0", Placement: "left", Bus: "can0"}}}},
			BusLayout: map[string]schema.BusLayout{"can0": {X: 30, Y: 40}},
		},
	}}
	client := newMgmtClient(t, mgmt)
	resp, err := client.GetScenario(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	if mgmt.gotID != "demo" {
		t.Fatalf("gotID = %q, want demo", mgmt.gotID)
	}
	sc := resp.Msg.GetScenario()
	if resp.Msg.GetRevision() != "r1" || sc.GetName() != "Demo" || sc.GetDescription() != "A plant." || sc.GetIcon() != "Gauge" {
		t.Fatalf("scenario = %+v at %q", sc, resp.Msg.GetRevision())
	}
	topology := sc.GetTopology()
	if len(topology.GetSignals()) != 1 || topology.GetSignals()[0].GetId() != "level" {
		t.Fatalf("signals = %+v", topology.GetSignals())
	}
	if len(topology.GetNodes()) != 1 || topology.GetNodes()[0].GetName() != "plc1" {
		t.Fatalf("nodes = %+v", topology.GetNodes())
	}
	if len(topology.GetLinks()) != 1 {
		t.Fatalf("links = %+v", topology.GetLinks())
	}
	layouts, err := fromProtoTopology(topology)
	if err != nil || !reflect.DeepEqual(layouts.Layout, mgmt.scenario.Layout) || !reflect.DeepEqual(layouts.BusLayout, mgmt.scenario.BusLayout) {
		t.Fatalf("layouts = %+v, %+v, %v", layouts.Layout, layouts.BusLayout, err)
	}
}

func TestGetScenarioNotFound(t *testing.T) {
	mgmt := &fakeManagement{getScenarioErr: fmt.Errorf("read scenario: %w", fs.ErrNotExist)}
	client := newMgmtClient(t, mgmt)
	_, err := client.GetScenario(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: "demo"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestPutTopology(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.PutTopologyRequest{
		ScenarioId: "demo",
		Topology: &heraclesv1.Topology{
			Signals:   []*heraclesv1.Signal{{Id: "level"}},
			Nodes:     []*heraclesv1.Node{{Name: "plc1", Runtime: "image"}},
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

// TestPutTopologyRequiresATopology checks a request without a topology is
// refused before it reaches the service, and an empty one is saved.
func TestPutTopologyRequiresATopology(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	_, err := client.PutTopology(t.Context(), connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: "demo", ExpectedRevision: "r"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || mgmt.gotID != "" {
		t.Fatalf("PutTopology without a topology = %v (service got %q), want InvalidArgument", err, mgmt.gotID)
	}
	if _, err := client.PutTopology(t.Context(), connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: "demo", ExpectedRevision: "r", Topology: &heraclesv1.Topology{}})); err != nil || mgmt.gotID != "demo" {
		t.Fatalf("PutTopology of an empty topology = %v", err)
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
	back := fromProtoRadio(wire)
	if back.Security != (schema.RadioSecurity{}) {
		t.Fatalf("open radio sent back = %+v", back)
	}
	psk := schema.Radio{Role: schema.RadioRoleAP, SSID: "plant", Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1"}}
	if back := fromProtoRadio(toProtoRadio(psk)); back.Security.Mode != schema.SecurityWPA2PSK {
		t.Fatalf("wpa2 radio sent back = %+v", back)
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
				ID: "kali",
				Node: schema.Node{
					Runtime:  schema.RuntimeImage,
					Category: "attack",
					Image:    &schema.ImageSource{Ref: "kalilinux/kali-rolling:latest"},
					UI:       &schema.NodeUI{Icon: "Terminal", Label: "Kali Attacker"},
				},
			},
			{ID: "mine", Custom: true, Revision: "r1", LoadError: "unknown runtime"},
		},
	}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	types := resp.Msg.GetTypes()
	if len(types) != 2 {
		t.Fatalf("types = %+v, want 2 entries", types)
	}
	if types[0].GetId() != "kali" || types[0].GetCustom() || types[0].GetNode().GetCategory() != "attack" {
		t.Fatalf("types[0] = %+v, want the built-in kali of category attack", types[0])
	}
	if ui := types[0].GetNode().GetUi(); ui == nil || ui.GetIcon() != "Terminal" || ui.GetLabel() != "Kali Attacker" {
		t.Fatalf("types[0].Node.Ui = %+v, want {Terminal, Kali Attacker}", ui)
	}
	if mine := types[1]; mine.GetId() != "mine" || !mine.GetCustom() || mine.GetRevision() != "r1" || mine.GetLoadError() != "unknown runtime" || mine.Node != nil {
		t.Fatalf("types[1] = %+v, want the user's mine with its reason and no node", mine)
	}
}

func TestListNodeTypesError(t *testing.T) {
	mgmt := &fakeManagement{listTypesErr: errors.New("read the node type catalog: gone")}
	client := newMgmtClient(t, mgmt)
	_, err := client.ListNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

// TestWatchScenarioStreamsRevisions checks the scenario id reaches the service
// and each revision goes out in order.
func TestWatchScenarioStreamsRevisions(t *testing.T) {
	var gotScenario string
	mgmt := &fakeManagement{watchScenarioFn: func(_ context.Context, scenarioID string, emit func(revision string) error) error {
		gotScenario = scenarioID
		return errors.Join(emit("r1"), emit("r2"), sources.ErrScenarioRemoved)
	}}
	stream, err := newMgmtClient(t, mgmt).WatchScenario(context.Background(), connect.NewRequest(&heraclesv1.WatchScenarioRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("WatchScenario() = %v", err)
	}
	var got []string
	for stream.Receive() {
		got = append(got, stream.Msg().GetRevision())
	}
	if want := []string{"r1", "r2"}; gotScenario != "demo" || !slices.Equal(got, want) {
		t.Fatalf("scenario %q, revisions %q; want demo and %q", gotScenario, got, want)
	}
}

// TestWatchScenarioErrors checks how a watch ends: a missing id, a
// deletion, an unknown scenario, a cancelled request and an unexpected
// failure each get their code.
func TestWatchScenarioErrors(t *testing.T) {
	cases := []struct {
		name string
		id   string
		err  error
		want connect.Code
	}{
		{"missing id", "", nil, connect.CodeInvalidArgument},
		{"deleted", "demo", fmt.Errorf("scenario %q: %w", "demo", sources.ErrScenarioRemoved), connect.CodeNotFound},
		{"unknown scenario", "demo", fmt.Errorf("read: %w", fs.ErrNotExist), connect.CodeNotFound},
		{"cancelled", "demo", context.Canceled, connect.CodeCanceled},
		{"unexpected", "demo", errors.New("boom"), connect.CodeInternal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mgmt := &fakeManagement{watchScenarioFn: func(_ context.Context, _ string, emit func(revision string) error) error {
				if err := emit("r1"); err != nil {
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

func TestListProtocolTypes(t *testing.T) {
	minVal, maxVal := 1.0, 247.0
	mgmt := &fakeManagement{
		protocolTypes: []schema.ProtocolType{
			{
				ID:    "modbus_tcp",
				Label: "Modbus TCP",
				Roles: []schema.ProtocolRole{
					{ID: "server", Label: "Server"},
					{ID: "client", Label: "Client"},
				},
				Config: []schema.FieldSpec{
					{Key: "device_id", Kind: "integer", Default: "1", Roles: []string{"client"}, Min: &minVal, Max: &maxVal, Secret: true},
					{Key: "path", Kind: "string", Pattern: regexp.MustCompile("^/")},
					{Key: "order", Kind: "enum", Options: []schema.FieldOption{{Value: "ABCD", Label: "Big-endian"}}},
				},
				AddressFormat: "{space}:{offset}",
			},
		},
	}
	client := newMgmtClient(t, mgmt)
	resp, err := client.ListProtocolTypes(context.Background(), connect.NewRequest(&heraclesv1.ListProtocolTypesRequest{}))
	if err != nil {
		t.Fatalf("ListProtocolTypes: %v", err)
	}
	want := &heraclesv1.ListProtocolTypesResponse{Types: []*heraclesv1.ProtocolType{{
		Id:    "modbus_tcp",
		Label: "Modbus TCP",
		Roles: []*heraclesv1.ProtocolRole{{Id: "server", Label: "Server"}, {Id: "client", Label: "Client"}},
		Config: []*heraclesv1.FieldSpec{
			{Key: "device_id", Kind: "integer", Default: "1", Roles: []string{"client"}, Min: &minVal, Max: &maxVal, Secret: true},
			{Key: "path", Kind: "string", Pattern: "^/"},
			{Key: "order", Kind: "enum", Options: []*heraclesv1.FieldOption{{Value: "ABCD", Label: "Big-endian"}}},
		},
		AddressFormat: "{space}:{offset}",
	}}}
	if !proto.Equal(resp.Msg, want) {
		t.Fatalf("ListProtocolTypes = %+v, want %+v", resp.Msg, want)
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
		Path:       "files/a.png",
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
	if mgmt.gotDownloadPath != "files/a.png" {
		t.Fatalf("path = %q", mgmt.gotDownloadPath)
	}
}

// TestListNodeSignalsOverWire checks each node's signals reach the client with
// every field and direction, a node whose code does not say with its error, the
// request's node the service, and each failure its code.
func TestListNodeSignalsOverWire(t *testing.T) {
	mgmt := &fakeManagement{signals: []management.NodeSignals{
		{Node: "plc", Signals: []orchestration.NodeSignal{
			{Name: "level", Direction: orchestration.SignalDirectionInput, Address: "%ID0", Type: "REAL", Source: "files/p.zip"},
			{Name: "inflow", Direction: orchestration.SignalDirectionOutput, Source: "files/tank.py"},
			{Name: "count", Direction: orchestration.SignalDirectionMemory, Address: "%MD1", Type: "DINT", Source: "files/p.zip"},
		}},
		{Node: "ctl", Problem: "files/ctl.py does not declare its signals."},
	}}
	client := newMgmtClient(t, mgmt)
	req := connect.NewRequest(&heraclesv1.ListNodeSignalsRequest{ScenarioId: "demo", Node: "plc"})
	resp, err := client.ListNodeSignals(context.Background(), req)
	if err != nil {
		t.Fatalf("ListNodeSignals: %v", err)
	}
	want := &heraclesv1.ListNodeSignalsResponse{Nodes: []*heraclesv1.NodeSignals{
		{Node: "plc", Signals: []*heraclesv1.NodeSignal{
			{Name: "level", Direction: heraclesv1.SignalDirection_SIGNAL_DIRECTION_INPUT, Address: "%ID0", Type: "REAL", Source: "files/p.zip"},
			{Name: "inflow", Direction: heraclesv1.SignalDirection_SIGNAL_DIRECTION_OUTPUT, Source: "files/tank.py"},
			{Name: "count", Direction: heraclesv1.SignalDirection_SIGNAL_DIRECTION_MEMORY, Address: "%MD1", Type: "DINT", Source: "files/p.zip"},
		}},
		{Node: "ctl", Error: "files/ctl.py does not declare its signals."},
	}}
	if mgmt.gotID != "demo" || mgmt.gotNode != "plc" || !proto.Equal(resp.Msg, want) {
		t.Fatalf("ListNodeSignals of %s/%s = %v, want %v", mgmt.gotID, mgmt.gotNode, resp.Msg, want)
	}
	cases := []struct {
		err  error
		code connect.Code
	}{
		{fmt.Errorf("x: %w", session.ErrDockerUnreachable), connect.CodeUnavailable},
		{fmt.Errorf("x: %w", context.Canceled), connect.CodeCanceled},
		{fmt.Errorf("x: %w", management.ErrNodeNotInScenario), connect.CodeNotFound},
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

// TestRenderNetworkScriptOverWire checks the request's device reaches the service
// and its script the client, and that a missing or refused device is INVALID_ARGUMENT.
func TestRenderNetworkScriptOverWire(t *testing.T) {
	mgmt := &fakeManagement{script: "set -e\n"}
	client := newMgmtClient(t, mgmt)
	req := connect.NewRequest(&heraclesv1.RenderNetworkScriptRequest{NetworkDevice: &heraclesv1.NetworkDeviceConfig{Router: true, Nat: "eth0"}})
	resp, err := client.RenderNetworkScript(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderNetworkScript: %v", err)
	}
	if resp.Msg.GetScript() != "set -e\n" || !mgmt.gotDevice.Router || mgmt.gotDevice.NAT != "eth0" {
		t.Fatalf("RenderNetworkScript of %+v = %q", mgmt.gotDevice, resp.Msg.GetScript())
	}

	mgmt.scriptErr = fmt.Errorf("%w: bad rate", management.ErrInvalidContent)
	if _, err := client.RenderNetworkScript(context.Background(), req); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("refused device: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	mgmt.scriptErr = nil
	if _, err := client.RenderNetworkScript(context.Background(), connect.NewRequest(&heraclesv1.RenderNetworkScriptRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no device: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestDownloadScenarioFileNotFound(t *testing.T) {
	mgmt := &fakeManagement{downloadErr: fmt.Errorf("scenario file %q: %w", "files/a.png", management.ErrScenarioFileNotFound)}
	client := newMgmtClient(t, mgmt)
	stream, err := client.DownloadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{ScenarioId: "demo", Path: "files/a.png"}))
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
	stream, err := client.DownloadScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{ScenarioId: "  ", Path: "files/a.png"}))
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
		Content:    []byte("print('hi')"),
	}))
	if err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}
	if mgmt.gotPutFilePath != "files/a.py" || mgmt.gotPutFileContent != "print('hi')" {
		t.Fatalf("path/content = %q/%q", mgmt.gotPutFilePath, mgmt.gotPutFileContent)
	}
}

func TestPutScenarioFileInvalid(t *testing.T) {
	mgmt := &fakeManagement{putFileErr: fmt.Errorf("unsafe path %q: %w", "../etc/passwd", management.ErrScenarioFileUnsafe)}
	client := newMgmtClient(t, mgmt)
	_, err := client.PutScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.PutScenarioFileRequest{
		ScenarioId: "demo",
		Path:       "../etc/passwd",
		Content:    []byte("x"),
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// refImageNode is the smallest valid type body as the wire carries it: an
// image runtime pulling a prebuilt ref.
func refImageNode(ref string) *heraclesv1.Node {
	return &heraclesv1.Node{
		Runtime: "image",
		Image:   &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Ref{Ref: ref}},
	}
}

func TestCreateNodeType(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateNodeTypeRequest{Id: "my_box", Node: refImageNode("debian:12-slim")}
	resp, err := client.CreateNodeType(context.Background(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("CreateNodeType: %v", err)
	}
	if resp.Msg.GetRevision() != "t1" {
		t.Fatalf("revision = %q, want the new type's", resp.Msg.GetRevision())
	}
	if mgmt.gotTypeID != "my_box" || mgmt.gotTypeNode.Image == nil ||
		mgmt.gotTypeNode.Image.Ref != "debian:12-slim" {
		t.Fatalf("got = %q/%+v, want the authored id and node", mgmt.gotTypeID, mgmt.gotTypeNode)
	}
}

func TestCreateNodeTypeExistingIsConflict(t *testing.T) {
	mgmt := &fakeManagement{createTypeErr: fmt.Errorf("node type %q: %w", "kali", management.ErrNodeTypeExists)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateNodeTypeRequest{Id: "kali", Node: refImageNode("x")}
	_, err := client.CreateNodeType(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}

func TestCreateNodeTypeBadBodyIsInvalid(t *testing.T) {
	mgmt := &fakeManagement{createTypeErr: fmt.Errorf("%w: node type %q", management.ErrInvalidContent, "my_box")}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.CreateNodeTypeRequest{Id: "my_box", Node: refImageNode("x")}
	_, err := client.CreateNodeType(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

// TestNodeTypeOfABadNodeNamesTheType checks a create and an update whose node
// does not convert are refused naming the type, which is all such a node has.
func TestNodeTypeOfABadNodeNamesTheType(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{})
	node := refImageNode("x")
	node.PublishedPorts = []string{"not a port"}
	_, createErr := client.CreateNodeType(t.Context(), connect.NewRequest(&heraclesv1.CreateNodeTypeRequest{Id: "my_box", Node: node}))
	_, updateErr := client.UpdateNodeType(t.Context(), connect.NewRequest(&heraclesv1.UpdateNodeTypeRequest{Id: "my_box", Node: node, ExpectedRevision: "t1"}))
	for _, err := range []error{createErr, updateErr} {
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), `node type "my_box": `) {
			t.Errorf("err = %v, want InvalidArgument naming the type", err)
		}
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
	mgmt := &fakeManagement{updateTypeErr: fmt.Errorf("node type %q: %w", "my_box", management.ErrNodeTypeStale)}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.UpdateNodeTypeRequest{Id: "my_box", Node: refImageNode("x"), ExpectedRevision: "old"}
	_, err := client.UpdateNodeType(context.Background(), connect.NewRequest(req))
	if connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("code = %v, want Aborted", connect.CodeOf(err))
	}
}

func TestUpdateNodeTypeMissingIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{updateTypeErr: fmt.Errorf("node type %q: %w", "absent", management.ErrNodeTypeNotFound)}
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
	mgmt := &fakeManagement{deleteTypeErr: fmt.Errorf("node type %q: %w", "kali", management.ErrNodeTypeNotFound)}
	client := newMgmtClient(t, mgmt)
	_, err := client.DeleteNodeType(context.Background(), connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: "kali", ExpectedRevision: "t1"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestListVMImages(t *testing.T) {
	modified := time.Unix(1700000000, 0)
	mgmt := &fakeManagement{vmImages: management.VMImageListing{
		Images:         []management.VMImage{{Name: "debian12.qcow2", File: orchestration.VMImageFile{SizeBytes: 1024, ModifiedAt: modified}}},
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
	// A free space past int64 is clamped, never wrapped negative.
	if resp.Msg.GetFreeBytes() != math.MaxInt64 || resp.Msg.GetMaxUploadBytes() != 4096 {
		t.Fatalf("free = %d, max upload = %d; want MaxInt64 and 4096", resp.Msg.GetFreeBytes(), resp.Msg.GetMaxUploadBytes())
	}
}

// TestListVMImageUsers checks who uses the images reaches the wire in
// Management's order, with the images or the reason they are not known, and that
// a failure is Internal.
func TestListVMImageUsers(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{imageUsers: []management.VMImageUser{
		{Kind: management.VMImageUserNodeType, ID: "debian_vm", Name: "Debian VM", Images: []string{"a.qcow2", "b.img"}},
		{Kind: management.VMImageUserScenario, ID: "demo", LoadError: "does not parse"},
	}})
	resp, err := client.ListVMImageUsers(t.Context(), connect.NewRequest(&heraclesv1.ListVMImageUsersRequest{}))
	if err != nil {
		t.Fatalf("ListVMImageUsers: %v", err)
	}
	want := &heraclesv1.ListVMImageUsersResponse{Users: []*heraclesv1.VMImageUser{
		{Kind: heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_NODE_TYPE, Id: "debian_vm", Name: "Debian VM", Images: []string{"a.qcow2", "b.img"}},
		{Kind: heraclesv1.VMImageUserKind_VM_IMAGE_USER_KIND_SCENARIO, Id: "demo", LoadError: "does not parse"},
	}}
	if !proto.Equal(resp.Msg, want) {
		t.Fatalf("users = %v, want %v", resp.Msg, want)
	}
	client = newMgmtClient(t, &fakeManagement{imageUsersErr: errors.New("read failed")})
	if _, err := client.ListVMImageUsers(t.Context(), connect.NewRequest(&heraclesv1.ListVMImageUsersRequest{})); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

// TestListVMImagesDetection checks each image's format, roles, problem, fix
// and unreadable flag reach the wire, with the library's folder and disk size,
// and that every format, role and fix has a wire value.
func TestListVMImagesDetection(t *testing.T) {
	mgmt := &fakeManagement{vmImages: management.VMImageListing{
		Images: []management.VMImage{
			{Name: "a.qcow2", File: orchestration.VMImageFile{Info: orchestration.VMImageInfo{
				Format: orchestration.VMImageFormatQcow2, FormatText: "qcow2 v3", VirtualBytes: math.MaxUint64,
				UsableAs: []orchestration.VMImageRole{orchestration.VMImageRoleDisk, orchestration.VMImageRoleKernel, orchestration.VMImageRoleUSB},
			}}},
			{Name: "b.vmdk", File: orchestration.VMImageFile{Info: orchestration.VMImageInfo{
				Format: orchestration.VMImageFormatVMDK, FormatText: "VMware disk (vmdk)", Problem: "Convert it.", Fix: orchestration.VMImageFixConvert,
			}}},
			{Name: "c.img", File: orchestration.VMImageFile{Unreadable: true, Info: orchestration.VMImageInfo{Format: orchestration.VMImageFormatUnknown, FormatText: "Unreadable", Problem: "Cannot read."}}},
		},
		TotalBytes: 8192,
		Folder:     "/srv/heracles/vm",
	}}
	resp, err := newMgmtClient(t, mgmt).ListVMImages(context.Background(), connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
	if err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	if resp.Msg.GetTotalBytes() != 8192 || resp.Msg.GetFolder() != "/srv/heracles/vm" {
		t.Fatalf("response = %v, want 8192 total bytes and the folder", resp.Msg)
	}
	images := resp.Msg.GetImages()
	wantRoles := []heraclesv1.VMImageRole{heraclesv1.VMImageRole_VM_IMAGE_ROLE_DISK, heraclesv1.VMImageRole_VM_IMAGE_ROLE_KERNEL, heraclesv1.VMImageRole_VM_IMAGE_ROLE_USB}
	// A virtual size past int64 is clamped, never wrapped negative.
	if a := images[0].GetVerdict(); a.GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_QCOW2 || a.GetFormatText() != "qcow2 v3" ||
		a.GetVirtualSizeBytes() != math.MaxInt64 || !slices.Equal(a.GetUsableAs(), wantRoles) ||
		a.GetProblem() != "" || a.GetFix() != heraclesv1.VMImageFix_VM_IMAGE_FIX_UNSPECIFIED || images[0].GetUnreadable() {
		t.Fatalf("a.qcow2 = %v, want a qcow2 usable in every role with no problem", a)
	}
	if b := images[1].GetVerdict(); b.GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_VMDK || len(b.GetUsableAs()) != 0 ||
		b.GetProblem() != "Convert it." || b.GetFix() != heraclesv1.VMImageFix_VM_IMAGE_FIX_CONVERT {
		t.Fatalf("b.vmdk = %v, want a vmdk to convert", b)
	}
	if c := images[2]; c.GetVerdict().GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_UNKNOWN || !c.GetUnreadable() || c.GetVerdict().GetProblem() != "Cannot read." {
		t.Fatalf("c.img = %v, want an unreadable image of unknown format", c)
	}
	if len(vmImageFormatToProto) != len(heraclesv1.VMImageFormat_name)-1 || len(vmImageRoleToProto) != len(heraclesv1.VMImageRole_name)-1 ||
		len(vmImageFixToProto) != len(heraclesv1.VMImageFix_name)-1 {
		t.Fatal("a wire format, role or fix has no backend value mapped to it")
	}
}

// TestInspectVMImage checks the header's verdict comes back.
func TestInspectVMImage(t *testing.T) {
	resp, err := newMgmtClient(t, &fakeManagement{}).InspectVMImage(t.Context(), connect.NewRequest(&heraclesv1.InspectVMImageRequest{Header: []byte("KDMV and more")}))
	if err != nil {
		t.Fatalf("InspectVMImage: %v", err)
	}
	if v := resp.Msg.GetVerdict(); v.GetFormat() != heraclesv1.VMImageFormat_VM_IMAGE_FORMAT_VMDK || v.GetFix() != heraclesv1.VMImageFix_VM_IMAGE_FIX_CONVERT || v.GetProblem() == "" {
		t.Fatalf("verdict = %v, want a vmdk to convert", v)
	}
}

// TestDuplicateScenario checks the source, the new id and the name reach
// Management.
func TestDuplicateScenario(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	req := &heraclesv1.DuplicateScenarioRequest{ScenarioId: "demo", Id: "copy", Name: "The Copy"}
	if _, err := client.DuplicateScenario(context.Background(), connect.NewRequest(req)); err != nil {
		t.Fatalf("DuplicateScenario: %v", err)
	}
	if mgmt.gotDuplicateSource != "demo" || mgmt.gotID != "copy" || mgmt.gotCreateName != "The Copy" {
		t.Fatalf("got = %q as %q/%q", mgmt.gotDuplicateSource, mgmt.gotID, mgmt.gotCreateName)
	}
}

// TestDuplicateScenarioErrors checks each refusal's code: a blank id, a
// taken id, an unknown source and an invalid new id.
func TestDuplicateScenarioErrors(t *testing.T) {
	cases := []struct {
		name string
		req  *heraclesv1.DuplicateScenarioRequest
		err  error
		want connect.Code
	}{
		{"blank source", &heraclesv1.DuplicateScenarioRequest{Id: "copy"}, nil, connect.CodeInvalidArgument},
		{"blank id", &heraclesv1.DuplicateScenarioRequest{ScenarioId: "demo", Id: " "}, nil, connect.CodeInvalidArgument},
		{"taken id", nil, fmt.Errorf("scenario %q: %w", "copy", management.ErrScenarioExists), connect.CodeAlreadyExists},
		{"unknown source", nil, fmt.Errorf("scenario %q: %w", "demo", fs.ErrNotExist), connect.CodeNotFound},
		{"invalid id", nil, fmt.Errorf("%w %q", management.ErrInvalidScenarioID, "a/b"), connect.CodeInvalidArgument},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := newMgmtClient(t, &fakeManagement{duplicateErr: c.err})
			req := c.req
			if req == nil {
				req = &heraclesv1.DuplicateScenarioRequest{ScenarioId: "demo", Id: "copy"}
			}
			_, err := client.DuplicateScenario(context.Background(), connect.NewRequest(req))
			if connect.CodeOf(err) != c.want {
				t.Fatalf("code = %v, want %v (%v)", connect.CodeOf(err), c.want, err)
			}
		})
	}
}

// TestGetNodeTypeFile checks a type's file comes back with its path, what is no
// UTF-8 in it replaced, and that an unknown type is NotFound.
func TestGetNodeTypeFile(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{typeFile: []byte("# by hand \xff\nruntime: image\n")})
	req := connect.NewRequest(&heraclesv1.GetNodeTypeFileRequest{Id: "my_box"})
	resp, err := client.GetNodeTypeFile(t.Context(), req)
	if err != nil {
		t.Fatalf("GetNodeTypeFile: %v", err)
	}
	if resp.Msg.GetYaml() != "# by hand \uFFFD\nruntime: image\n" || resp.Msg.GetPath() != "/custom/my_box.yaml" {
		t.Fatalf("file = %q at %q", resp.Msg.GetYaml(), resp.Msg.GetPath())
	}
	client = newMgmtClient(t, &fakeManagement{typeFileErr: fmt.Errorf("node type %q: %w", "my_box", management.ErrNodeTypeNotFound)})
	if _, err := client.GetNodeTypeFile(t.Context(), req); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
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

// TestDeleteVMImage checks the name reaches Management untouched: a space is part
// of a file's name.
func TestDeleteVMImage(t *testing.T) {
	mgmt := &fakeManagement{}
	client := newMgmtClient(t, mgmt)
	if _, err := client.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: " debian12.qcow2"})); err != nil {
		t.Fatalf("DeleteVMImage: %v", err)
	}
	if mgmt.gotDeleteName != " debian12.qcow2" {
		t.Fatalf("gotDeleteName = %q, want the name as it was asked", mgmt.gotDeleteName)
	}
}

func TestDeleteVMImageMissingIsNotFound(t *testing.T) {
	mgmt := &fakeManagement{deleteVMImgErr: fmt.Errorf("vm image %q: %w", "ghost.qcow2", management.ErrVMImageNotFound)}
	client := newMgmtClient(t, mgmt)
	_, err := client.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: "ghost.qcow2"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestListScenarioFiles(t *testing.T) {
	entries := []management.FileEntry{{Path: "files/plc"}, {Path: "files/plc/a.bin"}}
	entries[0].Stamp.Mode, entries[1].Stamp.Size = fs.ModeDir, 3
	mgmt := &fakeManagement{scenarioFiles: management.FileListing{Entries: entries, MaxFileBytes: 9}}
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
	if !resp.Msg.GetEntries()[0].GetIsDir() || resp.Msg.GetEntries()[1].GetSizeBytes() != 3 || resp.Msg.GetMaxFileBytes() != 9 {
		t.Fatalf("entries = %v", resp.Msg.GetEntries())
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
	mgmt := &fakeManagement{deleteFileErr: fmt.Errorf("scenario directory %q: %w", "files/dir", management.ErrScenarioFileNotEmpty)}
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
	mgmt := &fakeManagement{mkdirErr: fmt.Errorf("scenario path %q: %w", "files/plc", management.ErrScenarioFileExists)}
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
	mgmt := &fakeManagement{renameFileErr: fmt.Errorf("scenario file %q: %w", "files/absent.bin", management.ErrScenarioFileNotFound)}
	client := newMgmtClient(t, mgmt)
	_, err := client.RenameScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.RenameScenarioFileRequest{ScenarioId: "demo", OldPath: "files/absent.bin", NewPath: "files/b.bin"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestRenameScenarioFileExistingIsConflict(t *testing.T) {
	mgmt := &fakeManagement{renameFileErr: fmt.Errorf("scenario path %q: %w", "files/b.bin", management.ErrScenarioFileExists)}
	client := newMgmtClient(t, mgmt)
	_, err := client.RenameScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.RenameScenarioFileRequest{ScenarioId: "demo", OldPath: "files/a.bin", NewPath: "files/b.bin"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}

// TestGetPutTopologyBuses checks a scenario's buses cross the wire both
// ways: GetScenario encodes them, and a PutTopology hands the decoded buses,
// line settings included, to the management layer.
func TestGetPutTopologyBuses(t *testing.T) {
	buses := []schema.Bus{
		{Name: "canbus-01", Kind: schema.BusKindCAN, Members: []string{"a", "b"}, CAN: &schema.CANBus{Bitrate: 250000}},
		{Name: "canbus-02", Kind: schema.BusKindCAN, Members: []string{"a", "b"}},
	}
	mgmt := &fakeManagement{scenario: schema.Scenario{Topology: schema.Topology{Buses: buses}}}
	client := newMgmtClient(t, mgmt)

	resp, err := client.GetScenario(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	if got := resp.Msg.GetScenario().GetTopology().GetBuses(); len(got) != 2 || got[0].GetCan().GetBitrate() != 250000 || got[1].GetName() != "canbus-02" || got[1].GetCan() != nil {
		t.Fatalf("buses = %+v", got)
	}

	put := &heraclesv1.PutTopologyRequest{ScenarioId: "demo", Topology: resp.Msg.GetScenario().GetTopology()}
	if _, err := client.PutTopology(context.Background(), connect.NewRequest(put)); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	if !reflect.DeepEqual(mgmt.gotPutBuses, buses) {
		t.Fatalf("gotPutBuses = %+v, want %+v", mgmt.gotPutBuses, buses)
	}
}

// TestGetPutTopologyAnnotations checks the canvas drawing layer crosses the
// wire both ways, one case per annotation kind: GetScenario encodes them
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
		{ID: "a6", Kind: schema.AnnotationKindImage, X: 70, Y: 80, W: 120, H: 90, Path: "files/photo.png"},
		{ID: "a7", Kind: schema.AnnotationKindShape, X: 90, Y: 100, W: 60, H: 40, Color: "orange", Geometry: schema.ShapeGeometryEllipse, Filled: true, Dashed: true, Label: "cell"},
	}
	mgmt := &fakeManagement{scenario: schema.Scenario{Topology: schema.Topology{Annotations: annotations}}}
	client := newMgmtClient(t, mgmt)

	resp, err := client.GetScenario(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	got := resp.Msg.GetScenario().GetTopology().GetAnnotations()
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
	if s := got[6].GetBasicShape(); s.GetGeometry() != "ellipse" || !s.GetFilled() || !s.GetDashed() || s.GetLabel() != "cell" {
		t.Fatalf("shape = %+v", s)
	}

	put := &heraclesv1.PutTopologyRequest{ScenarioId: "demo", Topology: resp.Msg.GetScenario().GetTopology()}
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
		"file without id": func() error {
			_, err := client.GetNodeTypeFile(ctx, connect.NewRequest(&heraclesv1.GetNodeTypeFileRequest{}))
			return err
		},
	} {
		if err := call(); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: code = %v, want InvalidArgument", name, connect.CodeOf(err))
		}
	}
	if mgmt.gotTypeID != "" {
		t.Fatalf("the library was reached: type %q", mgmt.gotTypeID)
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
	if resp, err := client.RestoreFromTrash(ctx, restore); err != nil || mgmt.gotTrashName != "lab.v2-x" || mgmt.gotID != "back" {
		t.Fatalf("RestoreFromTrash = %+v, %v", resp, err)
	}
	mgmt.deleteErr = fmt.Errorf("%q: %w", "gone", management.ErrNotInTrash)
	if _, err := client.PurgeFromTrash(ctx, connect.NewRequest(&heraclesv1.PurgeFromTrashRequest{Name: "gone"})); connect.CodeOf(err) != connect.CodeNotFound || mgmt.gotTrashName != "gone" {
		t.Fatalf("PurgeFromTrash of an unknown name = %v", err)
	}
	if _, err := client.RestoreFromTrash(ctx, connect.NewRequest(&heraclesv1.RestoreFromTrashRequest{Name: "x"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("RestoreFromTrash without an id = %v", err)
	}
}

// TestGetScenarioFileNotEditable checks a file that is not text is a refusal that
// says what to do, not an internal error.
func TestGetScenarioFileNotEditable(t *testing.T) {
	client := newMgmtClient(t, &fakeManagement{getFileErr: fmt.Errorf("file %q: %w", "files/a.txt", management.ErrScenarioFileNotEditable)})
	_, err := client.GetScenarioFile(t.Context(), connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: "demo", Path: "files/a.txt"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "download the file instead") {
		t.Fatalf("GetScenarioFile = %v", err)
	}
}
