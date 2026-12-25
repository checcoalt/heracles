package storage

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// clearDescriptor is a descriptor written by hand: a secret env entry in
// clear.
const clearDescriptor = `id: demo
nodes:
  - {name: n, image: "alpine:3.20", env: ["TOKEN=t0k", "MODE=fast"]}
`

// writeSourceFileForTest writes body at rel under scenario demo's src/.
func writeSourceFileForTest(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, "demo", "src", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeClearScenario writes scenario demo with a secret in clear in its
// descriptor.
func writeClearScenario(t *testing.T, root string) {
	t.Helper()
	writeSourceFileForTest(t, root, "scenario.yaml", clearDescriptor)
}

// readSourceFile returns rel under scenario id's src/.
func readSourceFile(t *testing.T, root, id, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, id, "src", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// assertSealed fails unless body holds the placeholder in place of the
// node's clear secret.
func assertSealed(t *testing.T, what, body string) {
	t.Helper()
	if strings.Contains(body, "t0k") {
		t.Fatalf("%s holds the secret:\n%s", what, body)
	}
	if !strings.Contains(body, schema.RedactedSecret) {
		t.Fatalf("%s lacks the placeholder:\n%s", what, body)
	}
}

// assertSecretsLoad fails unless scenario id loads with the node's secret.
func assertSecretsLoad(t *testing.T, r *Repository, id string) {
	t.Helper()
	sc, err := r.Load(t.Context(), id)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	env := strings.Join(sc.Nodes[0].Env, " ")
	if !strings.Contains(env, "TOKEN=t0k") || !strings.Contains(env, "MODE=fast") {
		t.Fatalf("loaded env = %v, want the secret and the plain entry", sc.Nodes[0].Env)
	}
}

// TestExportNeverCarriesClearSecrets checks a source still holding clear
// secrets is archived sealed without being rewritten, and with every value
// in clear only when the export asks for them.
func TestExportNeverCarriesClearSecrets(t *testing.T) {
	root := t.TempDir()
	writeClearScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	sealed := readArchive(t, exportWith(t, r, false))
	assertSealed(t, "archived descriptor", sealed["src/scenario.yaml"])
	if !strings.Contains(sealed["src/scenario.yaml"], "MODE=fast") {
		t.Fatalf("archived descriptor lost its plain env entry:\n%s", sealed["src/scenario.yaml"])
	}
	if got := readSourceFile(t, root, "demo", "scenario.yaml"); got != clearDescriptor {
		t.Fatalf("export rewrote the source:\n%s", got)
	}

	withSecrets := readArchive(t, exportWith(t, r, true))
	if !strings.Contains(withSecrets["src/scenario.yaml"], "TOKEN=t0k") {
		t.Fatalf("export with secrets = %v, want the node's value", withSecrets)
	}
}

// TestExportWithSecretsRestoresTheStoredValues checks a sealed source
// exports its stored values on request, and an import of that archive
// loads them whole while keeping its own source sealed.
func TestExportWithSecretsRestoresTheStoredValues(t *testing.T) {
	root := t.TempDir()
	writeClearScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if err := r.sealDir(filepath.Join(root, "demo"), "demo"); err != nil {
		t.Fatalf("sealDir: %v", err)
	}
	assertSealed(t, "sealed descriptor", readSourceFile(t, root, "demo", "scenario.yaml"))

	archive := readArchive(t, exportWith(t, r, true))
	if err := r.Import(t.Context(), "copy", bytes.NewReader(makeArchive(t, archive)), 1<<20, 100); err != nil {
		t.Fatalf("Import: %v", err)
	}
	assertSealed(t, "imported descriptor", readSourceFile(t, root, "copy", "scenario.yaml"))
	assertSecretsLoad(t, r, "copy")
}

// exportWith exports scenario demo, with its secrets when includeSecrets.
func exportWith(t *testing.T, r *Repository, includeSecrets bool) io.ReadCloser {
	t.Helper()
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	rc, err := r.ExportSnapshot(t.Context(), snap, includeSecrets)
	if err != nil {
		t.Fatalf("ExportSnapshot: %v", err)
	}
	return rc
}

// TestEveryWriteSealsTheSource checks Create from a template and
// SaveMetadata leave no clear secret in src/, and the scenario still loads
// with every value.
func TestEveryWriteSealsTheSource(t *testing.T) {
	t.Run("create from a template", func(t *testing.T) {
		root, template := t.TempDir(), t.TempDir()
		writeClearScenario(t, template)
		r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
		if err := r.Create(t.Context(), "demo", "Demo", "", "", filepath.Join(template, "demo")); err != nil {
			t.Fatalf("Create: %v", err)
		}
		assertSealed(t, "created descriptor", readSourceFile(t, root, "demo", "scenario.yaml"))
		assertSecretsLoad(t, r, "demo")
	})
	t.Run("save metadata", func(t *testing.T) {
		root := t.TempDir()
		writeClearScenario(t, root)
		r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
		if err := r.SaveMetadata(t.Context(), "demo", "about", "star"); err != nil {
			t.Fatalf("SaveMetadata: %v", err)
		}
		descriptor := readSourceFile(t, root, "demo", "scenario.yaml")
		assertSealed(t, "descriptor", descriptor)
		if !strings.Contains(descriptor, "about") {
			t.Fatalf("descriptor lost the metadata:\n%s", descriptor)
		}
		assertSecretsLoad(t, r, "demo")
	})
}

// TestPublishedFilesWithoutSecrets checks a sealed source publishes as it
// is, while the commit view with secrets carries the stored values.
func TestPublishedFilesWithoutSecrets(t *testing.T) {
	root := t.TempDir()
	writeClearScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if err := r.sealDir(filepath.Join(root, "demo"), "demo"); err != nil {
		t.Fatalf("sealDir: %v", err)
	}
	published, err := r.PublishedFiles("demo", false)
	if err != nil || len(published) != 0 {
		t.Fatalf("PublishedFiles = %v, %v; want the sealed source as it is", published, err)
	}
	published, err = r.PublishedFiles("demo", true)
	if err != nil {
		t.Fatalf("PublishedFiles with secrets: %v", err)
	}
	if len(published) != 1 || !strings.Contains(string(published["scenario.yaml"]), "TOKEN=t0k") {
		t.Fatalf("PublishedFiles with secrets = %q, want the descriptor alone, with its secret", published)
	}
	if _, err := r.PublishedFiles("../escape", false); err == nil {
		t.Fatal("PublishedFiles accepted an invalid id")
	}
}

// TestPublishedFilesFailures checks every reason the published view cannot
// be built is an error, so nothing leaves unsealed.
func TestPublishedFilesFailures(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
		want  string
	}{
		{"corrupt store", func(t *testing.T, root string) {
			writeClearScenario(t, root)
			writeStoreFile(t, root, "{")
		}, secretsRel},
		{"descriptor that does not decode", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "scenario.yaml", "nodes: [\n")
		}, "scenario"},
		{"descriptor that does not validate", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "scenario.yaml", "id: demo\nnodes:\n  - {name: n, runtime: ghost}\n")
		}, "ghost"},
		{"no descriptor", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "files/x", "x")
		}, DescriptorFile},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			tc.setup(t, root)
			r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
			for _, include := range []bool{false, true} {
				if _, err := r.PublishedFiles("demo", include); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("PublishedFiles(include %v) = %v, want an error naming %q", include, err, tc.want)
				}
			}
			if err := r.sealDir(filepath.Join(root, "demo"), "demo"); err == nil {
				t.Fatal("sealDir succeeded")
			}
		})
	}
}
