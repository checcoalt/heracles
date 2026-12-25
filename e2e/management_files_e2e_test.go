//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// findScenarioFile returns path's entry from a ListScenarioFiles response,
// or nil if absent.
func findScenarioFile(entries []*heraclesv1.ScenarioFileEntry, path string) *heraclesv1.ScenarioFileEntry {
	for _, e := range entries {
		if e.GetPath() == path {
			return e
		}
	}
	return nil
}

// TestManagementScenarioFileRoundTrip checks a file written with
// PutScenarioFile reads back unchanged through GetScenarioFile, and that
// ListScenarioFiles reports it under the same path, which a delete then
// takes.
func TestManagementScenarioFileRoundTrip(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-files"

	createScenario(t, srv, id)

	if _, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/hello.txt", Content: []byte("hello e2e"),
	})); err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}

	got, err := srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/hello.txt"}))
	if err != nil {
		t.Fatalf("GetScenarioFile: %v", err)
	}
	if got.Msg.GetContent() != "hello e2e" {
		t.Errorf("GetScenarioFile: content = %q, want %q", got.Msg.GetContent(), "hello e2e")
	}

	list, err := srv.Management.ListScenarioFiles(ctx, connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("ListScenarioFiles: %v", err)
	}
	entry := findScenarioFile(list.Msg.GetEntries(), "files/hello.txt")
	if entry == nil {
		t.Fatalf("ListScenarioFiles: no entry for %q, got %+v", "files/hello.txt", list.Msg.GetEntries())
	}
	if entry.GetIsDir() || entry.GetSizeBytes() != int64(len("hello e2e")) {
		t.Errorf("ListScenarioFiles: entry = %+v, want a %d-byte file", entry, len("hello e2e"))
	}

	if _, err := srv.Management.DeleteScenarioFile(ctx, connect.NewRequest(&heraclesv1.DeleteScenarioFileRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: entry.GetPath(),
	})); err != nil {
		t.Fatalf("DeleteScenarioFile(%q, the exact path ListScenarioFiles returned): %v", entry.GetPath(), err)
	}

	list, err = srv.Management.ListScenarioFiles(ctx, connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("ListScenarioFiles (after delete): %v", err)
	}
	if e := findScenarioFile(list.Msg.GetEntries(), "files/hello.txt"); e != nil {
		t.Errorf("ListScenarioFiles (after delete): %q still present as %+v", "files/hello.txt", e)
	}
}

// TestManagementMakeScenarioDirectoryThenDelete checks MakeScenarioDirectory
// creates an entry ListScenarioFiles reports as a directory, and that an
// empty directory can be removed through DeleteScenarioFile using the exact
// path ListScenarioFiles returned for it.
func TestManagementMakeScenarioDirectoryThenDelete(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-files-mkdir"

	createScenario(t, srv, id)

	if _, err := srv.Management.MakeScenarioDirectory(ctx, connect.NewRequest(&heraclesv1.MakeScenarioDirectoryRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/subdir",
	})); err != nil {
		t.Fatalf("MakeScenarioDirectory: %v", err)
	}

	list, err := srv.Management.ListScenarioFiles(ctx, connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("ListScenarioFiles: %v", err)
	}
	entry := findScenarioFile(list.Msg.GetEntries(), "files/subdir")
	if entry == nil {
		t.Fatalf("ListScenarioFiles: no entry for %q, got %+v", "files/subdir", list.Msg.GetEntries())
	}
	if !entry.GetIsDir() {
		t.Errorf("ListScenarioFiles: entry for %q is not a directory: %+v", "files/subdir", entry)
	}

	if _, err := srv.Management.DeleteScenarioFile(ctx, connect.NewRequest(&heraclesv1.DeleteScenarioFileRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: entry.GetPath(),
	})); err != nil {
		t.Fatalf("DeleteScenarioFile(%q, the exact path ListScenarioFiles returned): %v", entry.GetPath(), err)
	}
}

// TestManagementMakeScenarioDirectoryRefusesExistingPath checks creating a
// directory at a path that already exists fails with CodeAlreadyExists.
func TestManagementMakeScenarioDirectoryRefusesExistingPath(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-files-mkdir-dup"

	createScenario(t, srv, id)
	if _, err := srv.Management.MakeScenarioDirectory(ctx, connect.NewRequest(&heraclesv1.MakeScenarioDirectoryRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/dup",
	})); err != nil {
		t.Fatalf("MakeScenarioDirectory (first): %v", err)
	}

	_, err := srv.Management.MakeScenarioDirectory(ctx, connect.NewRequest(&heraclesv1.MakeScenarioDirectoryRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/dup",
	}))
	requireCode(t, "MakeScenarioDirectory of an existing path", err, connect.CodeAlreadyExists)
}

// TestManagementPutScenarioFileTakesBinaryContent checks a file that is not
// text is listed at its full size.
func TestManagementPutScenarioFileTakesBinaryContent(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-files-upload"

	createScenario(t, srv, id)

	content := bytes.Repeat([]byte("e2e-\xff\x00payload "), 100)
	if _, err := srv.Management.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/uploaded.bin", Content: content,
	})); err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}

	list, err := srv.Management.ListScenarioFiles(ctx, connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("ListScenarioFiles: %v", err)
	}
	entry := findScenarioFile(list.Msg.GetEntries(), "files/uploaded.bin")
	if entry == nil {
		t.Fatalf("ListScenarioFiles: no entry for %q, got %+v", "files/uploaded.bin", list.Msg.GetEntries())
	}
	if entry.GetSizeBytes() != int64(len(content)) {
		t.Errorf("ListScenarioFiles: entry size = %d, want %d", entry.GetSizeBytes(), len(content))
	}
}

// nodeType returns the listed node type id, or nil.
func nodeType(t *testing.T, srv *harness.Server, id string) *heraclesv1.NodeType {
	t.Helper()
	list, err := srv.Management.ListNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	for _, nt := range list.Msg.GetTypes() {
		if nt.GetId() == id {
			return nt
		}
	}
	return nil
}

// createNodeType creates the custom node type id from node, registers its
// removal at its revision then and returns the revision it was created at.
func createNodeType(t *testing.T, srv *harness.Server, id string, node *heraclesv1.Node) string {
	t.Helper()
	resp, err := srv.Management.CreateNodeType(context.Background(), connect.NewRequest(&heraclesv1.CreateNodeTypeRequest{Id: id, Node: node}))
	if err != nil {
		t.Fatalf("CreateNodeType(%s): %v", id, err)
	}
	t.Cleanup(func() {
		if nt := nodeType(t, srv, id); nt != nil {
			_, _ = srv.Management.DeleteNodeType(context.Background(), connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: id, ExpectedRevision: nt.GetRevision()}))
		}
	})
	return resp.Msg.GetRevision()
}

// TestManagementCustomNodeTypeLifecycle checks a custom node type created
// with CreateNodeType is listed at the revision it answered and its file can be
// read, UpdateNodeType replaces its body at that revision and refuses a stale
// one, and DeleteNodeType removes it at its revision only.
func TestManagementCustomNodeTypeLifecycle(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const typeID = "e2e_custom_type"
	withImage := func(ref string) *heraclesv1.Node {
		return &heraclesv1.Node{
			Runtime: "image",
			Image:   &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Ref{Ref: ref}},
			Cmd:     []string{"sleep", "infinity"},
		}
	}

	revision := createNodeType(t, srv, typeID, withImage("alpine:3.20"))
	created := nodeType(t, srv, typeID)
	if created == nil || created.GetNode().GetImage().GetRef() != "alpine:3.20" || created.GetRevision() != revision {
		t.Fatalf("listed type after CreateNodeType = %+v, want image alpine:3.20 at %q", created, revision)
	}
	file, err := srv.Management.GetNodeTypeFile(ctx, connect.NewRequest(&heraclesv1.GetNodeTypeFileRequest{Id: typeID}))
	if err != nil || !strings.Contains(file.Msg.GetYaml(), "ref: alpine:3.20") || !strings.HasSuffix(file.Msg.GetPath(), "/"+typeID+".yaml") {
		t.Fatalf("GetNodeTypeFile = %v, %v; want the file with image alpine:3.20", file, err)
	}

	if _, err := srv.Management.UpdateNodeType(ctx, connect.NewRequest(&heraclesv1.UpdateNodeTypeRequest{
		Id: typeID, Node: withImage("alpine:3.21"), ExpectedRevision: created.GetRevision(),
	})); err != nil {
		t.Fatalf("UpdateNodeType: %v", err)
	}
	_, err = srv.Management.UpdateNodeType(ctx, connect.NewRequest(&heraclesv1.UpdateNodeTypeRequest{
		Id: typeID, Node: withImage("alpine:3.19"), ExpectedRevision: created.GetRevision(),
	}))
	requireCode(t, "UpdateNodeType at a stale revision", err, connect.CodeAborted)
	updated := nodeType(t, srv, typeID)
	if updated == nil || updated.GetNode().GetImage().GetRef() != "alpine:3.21" {
		t.Fatalf("listed type after UpdateNodeType = %+v, want image alpine:3.21", updated)
	}

	_, err = srv.Management.DeleteNodeType(ctx, connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: typeID, ExpectedRevision: created.GetRevision()}))
	requireCode(t, "DeleteNodeType at a stale revision", err, connect.CodeAborted)
	if _, err := srv.Management.DeleteNodeType(ctx, connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: typeID, ExpectedRevision: updated.GetRevision()})); err != nil {
		t.Fatalf("DeleteNodeType: %v", err)
	}
	if nt := nodeType(t, srv, typeID); nt != nil {
		t.Errorf("listed type after DeleteNodeType = %+v, want none", nt)
	}
}

// TestManagementUpdateNodeTypeRefusesFrameworkType checks UpdateNodeType
// (and DeleteNodeType) refuse to touch a framework-shipped type -- only a
// type of the user's own may be edited or removed -- reporting it as
// not found rather than modifying the shared catalog.
func TestManagementUpdateNodeTypeRefusesFrameworkType(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()

	list, err := srv.Management.ListNodeTypes(ctx, connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	i := slices.IndexFunc(list.Msg.GetTypes(), func(nt *heraclesv1.NodeType) bool { return !nt.GetCustom() })
	if i < 0 {
		t.Fatal("ListNodeTypes: framework catalog is empty, cannot pick a framework type to test against")
	}
	framework := list.Msg.GetTypes()[i]
	frameworkID := framework.GetId()

	_, err = srv.Management.UpdateNodeType(ctx, connect.NewRequest(&heraclesv1.UpdateNodeTypeRequest{
		Id:               frameworkID,
		ExpectedRevision: framework.GetRevision(),
		Node: &heraclesv1.Node{
			Runtime: "image",
			Image:   &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Ref{Ref: "alpine:3.20"}},
		},
	}))
	requireCode(t, "UpdateNodeType of framework type "+frameworkID, err, connect.CodeNotFound)
	_, err = srv.Management.DeleteNodeType(ctx, connect.NewRequest(&heraclesv1.DeleteNodeTypeRequest{Id: frameworkID, ExpectedRevision: framework.GetRevision()}))
	requireCode(t, "DeleteNodeType of framework type "+frameworkID, err, connect.CodeNotFound)
}

// TestManagementListProtocolTypesReturnsFrameworkCatalog checks the
// protocol library is served from the checkout's protocols/: every
// descriptor has an id, and modbus_tcp is among them.
func TestManagementListProtocolTypesReturnsFrameworkCatalog(t *testing.T) {
	srv := harness.Start(t)
	resp, err := srv.Management.ListProtocolTypes(context.Background(), connect.NewRequest(&heraclesv1.ListProtocolTypesRequest{}))
	if err != nil {
		t.Fatalf("ListProtocolTypes: %v", err)
	}
	var modbus bool
	for _, pt := range resp.Msg.GetTypes() {
		if pt.GetId() == "" {
			t.Errorf("protocol type with an empty id: %+v", pt)
		}
		modbus = modbus || pt.GetId() == "modbus_tcp"
	}
	if !modbus {
		t.Errorf("protocol types = %d, want modbus_tcp among them", len(resp.Msg.GetTypes()))
	}
}

// TestManagementVMImageUploadListDelete checks a disk image sent through a
// vm-image upload session is visible through ListVMImages and removable
// through DeleteVMImage.
func TestManagementVMImageUploadListDelete(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const name = "e2e-disk.qcow2"

	content := bytes.Repeat([]byte("qcow2-fixture-bytes"), 50)
	if err := upload(ctx, srv.Management, vmImageTarget(name), content); err != nil {
		t.Fatalf("vm image upload: %v", err)
	}
	t.Cleanup(func() {
		_, _ = srv.Management.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: name}))
	})

	list, err := srv.Management.ListVMImages(ctx, connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
	if err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	var found *heraclesv1.VMImage
	for _, img := range list.Msg.GetImages() {
		if img.GetName() == name {
			found = img
			break
		}
	}
	if found == nil {
		t.Fatalf("ListVMImages: %q not listed, got %+v", name, list.Msg.GetImages())
	}
	if found.GetSizeBytes() != int64(len(content)) {
		t.Errorf("ListVMImages: %q size = %d, want %d", name, found.GetSizeBytes(), len(content))
	}

	if _, err := srv.Management.DeleteVMImage(ctx, connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: name})); err != nil {
		t.Fatalf("DeleteVMImage: %v", err)
	}
	list, err = srv.Management.ListVMImages(ctx, connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
	if err != nil {
		t.Fatalf("ListVMImages (after delete): %v", err)
	}
	for _, img := range list.Msg.GetImages() {
		if img.GetName() == name {
			t.Errorf("ListVMImages (after delete): %q still present", name)
		}
	}
}

// TestManagementVMImageUploadRefusesOverwrite checks uploading a second
// image under a name already in the shared library fails with
// CodeAlreadyExists -- at BeginUpload, before any byte is sent -- rather than
// silently overwriting it.
func TestManagementVMImageUploadRefusesOverwrite(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const name = "e2e-disk-dup.qcow2"

	if err := upload(ctx, srv.Management, vmImageTarget(name), []byte("x")); err != nil {
		t.Fatalf("vm image upload (first): %v", err)
	}
	t.Cleanup(func() {
		_, _ = srv.Management.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: name}))
	})

	_, err := srv.Management.BeginUpload(ctx, connect.NewRequest(vmImageTarget(name)))
	requireCode(t, "BeginUpload of a taken name", err, connect.CodeAlreadyExists)
}

// TestManagementListNodeSignalsReadsTheCode checks ListNodeSignals reads a
// plant's signals from its script's SENSORS and ACTUATORS, answers a script that
// declares none with that node's error, and an unknown node with NotFound.
func TestManagementListNodeSignalsReadsTheCode(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-node-signals"
	createScenario(t, srv, id)
	putTankScript(t, srv, id, strings.Replace(tankPlantScript, "ACTUATORS = ()", `ACTUATORS = ("inflow",)`, 1))
	putTopology(t, srv, id, tankTopology())
	signals := func(node string) (*heraclesv1.NodeSignals, error) {
		resp, err := srv.Management.ListNodeSignals(ctx, connect.NewRequest(&heraclesv1.ListNodeSignalsRequest{ScenarioId: id, Node: node}))
		if err != nil {
			return nil, err
		}
		if nodes := resp.Msg.GetNodes(); len(nodes) != 1 || nodes[0].GetNode() != node {
			t.Fatalf("ListNodeSignals(%s) = %+v, want that node alone", node, nodes)
		}
		return resp.Msg.GetNodes()[0], nil
	}

	tank, err := signals("tank")
	if err != nil || tank.GetError() != "" {
		t.Fatalf("ListNodeSignals(tank) = %+v, %v", tank, err)
	}
	got := tank.GetSignals()
	want := []struct {
		name      string
		direction heraclesv1.SignalDirection
	}{{"level", heraclesv1.SignalDirection_SIGNAL_DIRECTION_OUTPUT}, {"inflow", heraclesv1.SignalDirection_SIGNAL_DIRECTION_INPUT}}
	if len(got) != len(want) {
		t.Fatalf("signals = %+v, want level then inflow", got)
	}
	for i, w := range want {
		if got[i].GetName() != w.name || got[i].GetDirection() != w.direction {
			t.Errorf("signal %d = %+v, want %s %v", i, got[i], w.name, w.direction)
		}
	}

	putTankScript(t, srv, id, strings.Replace(strings.Replace(tankPlantScript, `SENSORS = ("level",)`, "", 1), "ACTUATORS = ()", "", 1))
	if tank, err = signals("tank"); err != nil || !strings.Contains(tank.GetError(), "does not declare its signals") {
		t.Errorf("ListNodeSignals of a script without signal constants = %+v, %v; want the node's error", tank, err)
	}
	_, err = signals("no-such-node")
	requireCode(t, "ListNodeSignals of an unknown node", err, connect.CodeNotFound)
}
