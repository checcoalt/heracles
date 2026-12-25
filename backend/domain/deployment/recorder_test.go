package deployment

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// copyingNode returns an image node with a copy of each "source:path" entry.
func copyingNode(entries ...string) schema.Node {
	for i := range entries {
		entries[i] += ":copy"
	}
	return schema.Node{Name: "agent", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Binds: binds(entries...)}
}

// writeSrcFile writes content at rel under src.
func writeSrcFile(t *testing.T, src, rel, content string) {
	t.Helper()
	p := filepath.Join(src, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestRedeployCopiesTheFileAgain checks a redeploy reads the file again, so
// the new container starts from the scenario's file as it is now.
func TestRedeployCopiesTheFileAgain(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "notebook.md", "v1")
	dep := &fakeDeployer{}
	m := testManager(dep)
	nodes := []schema.Node{copyingNode("notebook.md:/notebook.md")}
	layout := Layout{SrcDir: src, SpecDir: t.TempDir()}
	if err := m.Deploy(context.Background(), nodes, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	writeSrcFile(t, src, "notebook.md", "v2")
	if _, err := m.RedeployNode(context.Background(), nodes[0], nodes, nil, nil, layout); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	if got := string(dep.deployed[1].Files[0].Content); got != "v2" {
		t.Fatalf("redeployed content = %q, want the current author file", got)
	}
}

// TestBindOfAScenarioFileErrors checks a scenario file that is missing, a folder or
// outside src/ fails the node's spec, whether it is mounted or copied.
func TestBindOfAScenarioFileErrors(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "dir/inner", "x")
	outside := filepath.Join(t.TempDir(), "secret")
	writeSrcFile(t, filepath.Dir(outside), "secret", "x")
	if err := os.Symlink(outside, filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ source, want string }{
		"missing":     {"nope.md", `bind "nope.md": no such file`},
		"folder":      {"dir", `bind "dir" is a folder: name one of its files`},
		"dot-dot":     {"../secret", "escapes the scenario source directory"},
		"symlink out": {"link", "via a symlink"},
	}
	for name, tc := range cases {
		for _, mode := range []schema.BindMode{schema.BindReadOnly, schema.BindCopy} {
			node := schema.Node{Name: "agent", Image: &schema.ImageSource{Ref: "img"}, Binds: []schema.Bind{{Source: tc.source, Path: "/x", Mode: mode}}}
			err := testManager(&fakeDeployer{}).applyBinds(t.Context(), &docker.ContainerSpec{}, node, src, t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s, %s: %v, want %q", name, mode, err, tc.want)
			}
		}
	}
}

// copyCall is one file a Recorder was told was copied.
type copyCall struct {
	node, path, content string
}

// fakeRecorder records every copied and spec file it is told about.
type fakeRecorder struct {
	// mu guards calls: nodes start together.
	mu    sync.Mutex
	calls []copyCall
	// specs maps a spec file's name to its content.
	specs map[string]string
}

// CopiedFile records the call.
func (f *fakeRecorder) CopiedFile(_ context.Context, node, containerPath string, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, copyCall{node, containerPath, string(content)})
}

// SpecFile records the spec file.
func (f *fakeRecorder) SpecFile(_ context.Context, name string, content []byte) {
	if f.specs == nil {
		f.specs = map[string]string{}
	}
	f.specs[name] = string(content)
}

// TestWriteArtifactRecordsSpecs checks every file written under the spec
// directory reaches the recorder by its name there, and a failed write does
// not.
func TestWriteArtifactRecordsSpecs(t *testing.T) {
	rec := &fakeRecorder{}
	cfg := testManagerConfig()
	cfg.Recorder = rec
	m := NewManager(&fakeDeployer{}, testScenarioID, cfg)
	dir := t.TempDir()
	if _, err := m.writeArtifact(t.Context(), dir, "plc.json", []byte(`{"a":1}`), specFilePerm); err != nil {
		t.Fatal(err)
	}
	if _, err := m.writeArtifact(t.Context(), dir, "fw.sh", []byte("iptables -L\n"), scriptFilePerm); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"plc.json": `{"a":1}`, "fw.sh": "iptables -L\n"}
	if !reflect.DeepEqual(rec.specs, want) {
		t.Fatalf("recorded specs = %+v, want %+v", rec.specs, want)
	}
	// A spec directory that cannot be created writes, and records, nothing
	blocked := filepath.Join(dir, "plc.json", "sub")
	if _, err := m.writeArtifact(t.Context(), blocked, "x.json", []byte("x"), specFilePerm); err == nil {
		t.Fatal("writeArtifact under a regular file succeeded")
	}
	if _, ok := rec.specs["x.json"]; ok {
		t.Fatal("a failed write was recorded")
	}
}

// TestDeployRecordsCopies checks the recorder is told every copied file with
// the bytes the container got, at deploy and again at a redeploy, which
// reads the source as it is then.
func TestDeployRecordsCopies(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "files/policy.json", "v1")
	writeSrcFile(t, src, "files/prompt.md", "# go\n")
	rec := &fakeRecorder{}
	cfg := testManagerConfig()
	cfg.Recorder = rec
	m := NewManager(&fakeDeployer{}, testScenarioID, cfg)
	nodes := []schema.Node{copyingNode("files/policy.json:/home/agent/policy.json", "files/prompt.md:/home/agent/prompt.md")}
	layout := Layout{SrcDir: src, SpecDir: t.TempDir()}
	if err := m.Deploy(context.Background(), nodes, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	want := []copyCall{{"agent", "/home/agent/policy.json", "v1"}, {"agent", "/home/agent/prompt.md", "# go\n"}}
	if !reflect.DeepEqual(rec.calls, want) {
		t.Fatalf("recorded at deploy = %+v, want %+v", rec.calls, want)
	}

	writeSrcFile(t, src, "files/policy.json", "v2")
	if _, err := m.RedeployNode(context.Background(), nodes[0], nodes, nil, nil, layout); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	want = append(want, copyCall{"agent", "/home/agent/policy.json", "v2"}, copyCall{"agent", "/home/agent/prompt.md", "# go\n"})
	if !reflect.DeepEqual(rec.calls, want) {
		t.Fatalf("recorded after redeploy = %+v, want %+v", rec.calls, want)
	}
}

// TestFailedDeployRecordsNoCopies checks a container the daemon refused is
// not recorded: nothing was copied into it.
func TestFailedDeployRecordsNoCopies(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "policy.json", "v1")
	rec := &fakeRecorder{}
	cfg := testManagerConfig()
	cfg.Recorder = rec
	m := NewManager(&fakeDeployer{failAt: 1}, testScenarioID, cfg)
	nodes := []schema.Node{copyingNode("policy.json:/policy.json")}
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{SrcDir: src, SpecDir: t.TempDir()}, quiet); err == nil {
		t.Fatal("Deploy() succeeded, want the deploy failure")
	}
	if len(rec.calls) != 0 {
		t.Fatalf("recorded = %+v, want nothing", rec.calls)
	}
}
