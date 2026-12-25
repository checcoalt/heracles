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

// seededNode returns an image node seeding the given "src:dst" entries.
func seededNode(entries ...string) schema.Node {
	var seeds []schema.SeedFile
	for _, e := range entries {
		src, dst, _ := strings.Cut(e, ":")
		seeds = append(seeds, schema.SeedFile{Src: src, Dst: dst})
	}
	return schema.Node{Name: "agent", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, SeedFiles: seeds}
}

// writeSrcFile writes content at rel under src with perm.
func writeSrcFile(t *testing.T, src, rel, content string, perm os.FileMode) {
	t.Helper()
	p := filepath.Join(src, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	// WriteFile keeps an existing file's mode, so set it explicitly
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
}

// TestDeploySeedsFiles checks a node's seed files reach its spec with the
// source's content and permission bits, at their container paths.
func TestDeploySeedsFiles(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "files/notebook.md", "# notes\n", 0o644)
	writeSrcFile(t, src, "run.sh", "#!/bin/sh\n", 0o755)
	dep := &fakeDeployer{}
	m := testManager(dep)
	node := seededNode("files/notebook.md:/home/agent/notebook.md", "run.sh:/opt/run.sh")
	if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{SrcDir: src, SpecDir: t.TempDir()}, quiet); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	want := []docker.ContainerFile{
		{Path: "/home/agent/notebook.md", Content: []byte("# notes\n"), Mode: 0o644},
		{Path: "/opt/run.sh", Content: []byte("#!/bin/sh\n"), Mode: 0o755},
	}
	if got := dep.deployed[0].Files; !reflect.DeepEqual(got, want) {
		t.Fatalf("Files = %+v, want %+v", got, want)
	}
}

// TestRedeployReseedsAuthorFile checks a redeploy reads the seed again, so
// the new container starts from the scenario's file as it is now.
func TestRedeployReseedsAuthorFile(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "notebook.md", "v1", 0o644)
	dep := &fakeDeployer{}
	m := testManager(dep)
	nodes := []schema.Node{seededNode("notebook.md:/notebook.md")}
	layout := Layout{SrcDir: src, SpecDir: t.TempDir()}
	if err := m.Deploy(context.Background(), nodes, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	writeSrcFile(t, src, "notebook.md", "v2", 0o644)
	if _, err := m.RedeployNode(context.Background(), nodes[0], nodes, nil, nil, layout); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	if got := string(dep.deployed[1].Files[0].Content); got != "v2" {
		t.Fatalf("redeployed content = %q, want the current author file", got)
	}
}

// TestSeedFilesErrors checks a seed that is missing, a directory, or
// outside src/ fails, and a node with no seeds gets none.
func TestSeedFilesErrors(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "dir/inner", "x", 0o644)
	outside := filepath.Join(t.TempDir(), "secret")
	writeSrcFile(t, filepath.Dir(outside), "secret", "x", 0o644)
	if err := os.Symlink(outside, filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}

	cases := map[string]string{
		"missing":     "nope.md:/n.md",
		"directory":   "dir:/d",
		"dot-dot":     "../secret:/s",
		"symlink out": "link:/s",
	}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := seedFiles(src, seededNode(seed)); err == nil || !strings.Contains(err.Error(), "seed file") {
				t.Fatalf("seedFiles(%q) = %v, want a seed file error", seed, err)
			}
		})
	}

	files, err := seedFiles(src, seededNode())
	if err != nil || files != nil {
		t.Fatalf("seedFiles(no seeds) = %v, %v; want nil, nil", files, err)
	}
}

// seedCall is one file a Recorder was told was seeded.
type seedCall struct {
	node, path, content string
}

// fakeRecorder records every seed and spec file it is told about.
type fakeRecorder struct {
	// mu guards seeds: nodes start together.
	mu    sync.Mutex
	calls []seedCall
	// specs maps a spec file's name to its content.
	specs map[string]string
}

// SeedFile records the call.
func (f *fakeRecorder) SeedFile(_ context.Context, node, containerPath string, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, seedCall{node, containerPath, string(content)})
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

// TestDeployRecordsSeeds checks the recorder is told every seeded file with
// the bytes the container got, at deploy and again at a redeploy, which
// reads the source as it is then.
func TestDeployRecordsSeeds(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "files/policy.json", "v1", 0o644)
	writeSrcFile(t, src, "files/prompt.md", "# go\n", 0o644)
	rec := &fakeRecorder{}
	cfg := testManagerConfig()
	cfg.Recorder = rec
	m := NewManager(&fakeDeployer{}, testScenarioID, cfg)
	nodes := []schema.Node{seededNode("files/policy.json:/home/agent/policy.json", "files/prompt.md:/home/agent/prompt.md")}
	layout := Layout{SrcDir: src, SpecDir: t.TempDir()}
	if err := m.Deploy(context.Background(), nodes, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	want := []seedCall{{"agent", "/home/agent/policy.json", "v1"}, {"agent", "/home/agent/prompt.md", "# go\n"}}
	if !reflect.DeepEqual(rec.calls, want) {
		t.Fatalf("recorded at deploy = %+v, want %+v", rec.calls, want)
	}

	writeSrcFile(t, src, "files/policy.json", "v2", 0o644)
	if _, err := m.RedeployNode(context.Background(), nodes[0], nodes, nil, nil, layout); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	want = append(want, seedCall{"agent", "/home/agent/policy.json", "v2"}, seedCall{"agent", "/home/agent/prompt.md", "# go\n"})
	if !reflect.DeepEqual(rec.calls, want) {
		t.Fatalf("recorded after redeploy = %+v, want %+v", rec.calls, want)
	}
}

// TestFailedDeployRecordsNoSeeds checks a container the daemon refused is
// not recorded: nothing was seeded into it.
func TestFailedDeployRecordsNoSeeds(t *testing.T) {
	src := t.TempDir()
	writeSrcFile(t, src, "policy.json", "v1", 0o644)
	rec := &fakeRecorder{}
	cfg := testManagerConfig()
	cfg.Recorder = rec
	m := NewManager(&fakeDeployer{failAt: 1}, testScenarioID, cfg)
	nodes := []schema.Node{seededNode("policy.json:/policy.json")}
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{SrcDir: src, SpecDir: t.TempDir()}, quiet); err == nil {
		t.Fatal("Deploy() succeeded, want the deploy failure")
	}
	if len(rec.calls) != 0 {
		t.Fatalf("recorded = %+v, want nothing", rec.calls)
	}
}
