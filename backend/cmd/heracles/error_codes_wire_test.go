package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// TestErrorCodesOverTheRealStorage checks, over the wire and the real storage,
// whose fault each failure is: a source broken on disk is FailedPrecondition
// for whoever reads it, refused content is InvalidArgument, a failure of the
// host is Internal and an unknown scenario NotFound.
func TestErrorCodesOverTheRealStorage(t *testing.T) {
	cfg := servicesConfig(t)
	for id, descriptor := range map[string]string{
		"demo":     "id: demo\nnodes: []\n",
		"invalid":  "id: invalid\nnodes:\n  - {name: a, runtime: nonsense}\n",
		"garbled":  "id: [garbled\n",
		"readonly": "id: readonly\nnodes: []\n",
	} {
		files := filepath.Join(cfg.Paths.ScenariosDir, id, "src", "files")
		if err := os.MkdirAll(files, 0o750); err != nil {
			t.Fatal(err)
		}
		for path, content := range map[string]string{filepath.Join(files, "..", "scenario.yaml"): descriptor, filepath.Join(files, "a.py"): ""} {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Mkdir(filepath.Join(cfg.Paths.ScenariosDir, "demo", "src", "files", "dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(testServerHandler(t, cfg, disabledGitHub(t), nil))
	t.Cleanup(srv.Close)
	mgmt := heraclesv1connect.NewManagementServiceClient(srv.Client(), srv.URL)
	control := heraclesv1connect.NewControlServiceClient(srv.Client(), srv.URL)
	ctx := t.Context()

	readonly := filepath.Join(cfg.Paths.ScenariosDir, "readonly", "src", "files")
	if err := os.Chmod(readonly, 0o500); err != nil { // #nosec G302 -- a directory needs its execute bit.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readonly, 0o700) }) // #nosec G302 -- as above.

	get := func(id string) error {
		_, err := mgmt.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id}))
		return err
	}
	// A listing of files reads the revision without loading the descriptor.
	revision := func(id string) string {
		t.Helper()
		files, err := mgmt.ListScenarioFiles(ctx, connect.NewRequest(&heraclesv1.ListScenarioFilesRequest{ScenarioId: id}))
		if err != nil {
			t.Fatalf("ListScenarioFiles(%q): %v", id, err)
		}
		return files.Msg.GetRevision()
	}
	putTopology := func(id string, nodes ...*heraclesv1.Node) error {
		_, err := mgmt.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: revision(id), Topology: &heraclesv1.Topology{Nodes: nodes}}))
		return err
	}
	putFile := func(id, path string) error {
		_, err := mgmt.PutScenarioFile(ctx, connect.NewRequest(&heraclesv1.PutScenarioFileRequest{ScenarioId: id, ExpectedRevision: revision(id), Path: path}))
		return err
	}
	unnamed := &heraclesv1.Node{Runtime: "image"}
	for _, c := range []struct {
		name string
		call func() error
		want connect.Code
	}{
		{"read of an unknown scenario", func() error { return get("ghost") }, connect.CodeNotFound},
		{"read of an invalid source", func() error { return get("invalid") }, connect.CodeFailedPrecondition},
		{"read of a source that does not parse", func() error { return get("garbled") }, connect.CodeFailedPrecondition},
		{"check of an invalid source", func() error {
			_, err := control.CheckScenario(ctx, connect.NewRequest(&heraclesv1.CheckScenarioRequest{ScenarioId: "invalid"}))
			return err
		}, connect.CodeFailedPrecondition},
		{"copy of an invalid source", func() error {
			_, err := mgmt.DuplicateScenario(ctx, connect.NewRequest(&heraclesv1.DuplicateScenarioRequest{ScenarioId: "invalid", ExpectedRevision: revision("invalid"), Id: "copy"}))
			return err
		}, connect.CodeFailedPrecondition},
		{"save over a source that does not parse", func() error { return putTopology("garbled") }, connect.CodeFailedPrecondition},
		{"save of an invalid topology", func() error { return putTopology("demo", unnamed) }, connect.CodeInvalidArgument},
		{"creation of an invalid type", func() error {
			_, err := mgmt.CreateNodeType(ctx, connect.NewRequest(&heraclesv1.CreateNodeTypeRequest{Id: "box", Node: unnamed}))
			return err
		}, connect.CodeInvalidArgument},
		{"read of a missing file", func() error {
			_, err := mgmt.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: "demo", Path: "files/gone"}))
			return err
		}, connect.CodeNotFound},
		{"download of a missing file", func() error {
			stream, err := mgmt.DownloadScenarioFile(ctx, connect.NewRequest(&heraclesv1.DownloadScenarioFileRequest{ScenarioId: "demo", Path: "files/gone"}))
			if err != nil {
				return err
			}
			defer func() { _ = stream.Close() }()
			stream.Receive()
			return stream.Err()
		}, connect.CodeNotFound},
		{"deletion of a missing file", func() error {
			_, err := mgmt.DeleteScenarioFile(ctx, connect.NewRequest(&heraclesv1.DeleteScenarioFileRequest{ScenarioId: "demo", ExpectedRevision: revision("demo"), Path: "files/gone"}))
			return err
		}, connect.CodeNotFound},
		{"rename of a missing file", func() error {
			_, err := mgmt.RenameScenarioFile(ctx, connect.NewRequest(&heraclesv1.RenameScenarioFileRequest{ScenarioId: "demo", ExpectedRevision: revision("demo"), OldPath: "files/gone", NewPath: "files/new"}))
			return err
		}, connect.CodeNotFound},
		{"read of a folder as a file", func() error {
			_, err := mgmt.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: "demo", Path: "files/dir"}))
			return err
		}, connect.CodeInvalidArgument},
		{"file under another file", func() error { return putFile("demo", "files/a.py/b.py") }, connect.CodeInvalidArgument},
		{"file the host refuses", func() error { return putFile("readonly", "files/b.py") }, connect.CodeInternal},
	} {
		if err := c.call(); connect.CodeOf(err) != c.want {
			t.Errorf("%s = %v, want %v", c.name, err, c.want)
		}
	}
}
