package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// legacyDescriptor is a descriptor written before the secret store: a
// secret env entry in clear on a node of the scenario's own type box.
const legacyDescriptor = `id: demo
nodes:
  - {name: n, type: box, env: ["TOKEN=t0k", "MODE=fast"]}
`

// legacyType is a scenario-local node type with a secret in clear.
const legacyType = "runtime: image\nimage: {ref: \"alpine:3.20\"}\nenv: [\"ADMIN_PASSWORD=adm1n\"]\n"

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

// legacyScenario writes scenario demo with secrets in clear in its
// descriptor and its own node type.
func legacyScenario(t *testing.T, root string) {
	t.Helper()
	writeSourceFileForTest(t, root, "scenario.yaml", legacyDescriptor)
	writeSourceFileForTest(t, root, "nodes/box.yaml", legacyType)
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

// assertSealed fails unless body holds none of the clear secrets and the
// placeholder in their place.
func assertSealed(t *testing.T, what, body string) {
	t.Helper()
	for _, secret := range []string{"t0k", "adm1n"} {
		if strings.Contains(body, secret) {
			t.Fatalf("%s holds %q:\n%s", what, secret, body)
		}
	}
	if !strings.Contains(body, schema.RedactedSecret) {
		t.Fatalf("%s lacks the placeholder:\n%s", what, body)
	}
}

// assertSecretsLoad fails unless scenario demo loads with both secrets.
func assertSecretsLoad(t *testing.T, r *Repository, id string) {
	t.Helper()
	sc, err := r.Load(t.Context(), id)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	env := strings.Join(sc.Nodes[0].Env, " ")
	if !strings.Contains(env, "TOKEN=t0k") || !strings.Contains(env, "ADMIN_PASSWORD=adm1n") || !strings.Contains(env, "MODE=fast") {
		t.Fatalf("loaded env = %v, want both secrets and the plain entry", sc.Nodes[0].Env)
	}
}

// TestExportNeverCarriesClearSecrets checks a source still holding clear
// secrets is archived sealed without being rewritten, and with every value
// in clear only when the export asks for them.
func TestExportNeverCarriesClearSecrets(t *testing.T) {
	root := t.TempDir()
	legacyScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir())

	sealed := readArchive(t, exportWith(t, r, false))
	assertSealed(t, "archived descriptor", sealed["src/scenario.yaml"])
	assertSealed(t, "archived type", sealed["src/nodes/box.yaml"])
	if !strings.Contains(sealed["src/scenario.yaml"], "MODE=fast") {
		t.Fatalf("archived descriptor lost its plain env entry:\n%s", sealed["src/scenario.yaml"])
	}
	if got := readSourceFile(t, root, "demo", "scenario.yaml"); got != legacyDescriptor {
		t.Fatalf("export rewrote the source:\n%s", got)
	}

	withSecrets := readArchive(t, exportWith(t, r, true))
	if !strings.Contains(withSecrets["src/scenario.yaml"], "TOKEN=t0k") || !strings.Contains(withSecrets["src/nodes/box.yaml"], "ADMIN_PASSWORD=adm1n") {
		t.Fatalf("export with secrets = %v, want both values", withSecrets)
	}
}

// TestExportWithSecretsRestoresTheStoredValues checks a sealed source
// exports its stored values on request, and an import of that archive
// loads them whole while keeping its own source sealed.
func TestExportWithSecretsRestoresTheStoredValues(t *testing.T) {
	root := t.TempDir()
	legacyScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.sealDir(t.Context(), filepath.Join(root, "demo"), "demo"); err != nil {
		t.Fatalf("sealDir: %v", err)
	}
	assertSealed(t, "sealed descriptor", readSourceFile(t, root, "demo", "scenario.yaml"))

	archive := readArchive(t, exportWith(t, r, true))
	if err := r.Import(t.Context(), "copy", bytes.NewReader(makeArchive(t, archive)), 1<<20, 100); err != nil {
		t.Fatalf("Import: %v", err)
	}
	assertSealed(t, "imported descriptor", readSourceFile(t, root, "copy", "scenario.yaml"))
	assertSealed(t, "imported type", readSourceFile(t, root, "copy", "nodes/box.yaml"))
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

// TestEveryWriteSealsTheSource checks Create from a template, SaveMetadata
// and MaterializeTypes leave no clear secret in src/, and the scenario
// still loads with every value.
func TestEveryWriteSealsTheSource(t *testing.T) {
	t.Run("create from a template", func(t *testing.T) {
		root, template := t.TempDir(), t.TempDir()
		legacyScenario(t, template)
		r := NewRepository(root, t.TempDir(), t.TempDir())
		if err := r.Create(t.Context(), "demo", "Demo", "", "", filepath.Join(template, "demo")); err != nil {
			t.Fatalf("Create: %v", err)
		}
		assertSealed(t, "created descriptor", readSourceFile(t, root, "demo", "scenario.yaml"))
		assertSealed(t, "created type", readSourceFile(t, root, "demo", "nodes/box.yaml"))
		assertSecretsLoad(t, r, "demo")
	})
	t.Run("save metadata", func(t *testing.T) {
		root := t.TempDir()
		legacyScenario(t, root)
		r := NewRepository(root, t.TempDir(), t.TempDir())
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
	t.Run("materialize a shared type", func(t *testing.T) {
		root, types := t.TempDir(), t.TempDir()
		writeSourceFileForTest(t, root, "scenario.yaml", legacyDescriptor)
		if err := os.MkdirAll(filepath.Join(types, "control"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(types, "control", "box.yaml"), []byte(legacyType), 0o600); err != nil {
			t.Fatal(err)
		}
		r := NewRepository(root, types, t.TempDir())
		if _, err := r.MaterializeTypes(t.Context(), "demo"); err != nil {
			t.Fatalf("MaterializeTypes: %v", err)
		}
		if body := readSourceFile(t, root, "demo", "nodes/box.yaml"); strings.Contains(body, "adm1n") || !strings.Contains(body, schema.RedactedSecret) {
			t.Fatalf("materialized type = %s, want it sealed", body)
		}
		sc, err := r.Load(t.Context(), "demo")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if env := strings.Join(sc.Nodes[0].Env, " "); !strings.Contains(env, "ADMIN_PASSWORD=adm1n") {
			t.Fatalf("loaded env = %v, want the type's secret", sc.Nodes[0].Env)
		}
	})
}

// TestSaveTopologyLeavesInheritedSecretsWithTheType checks a secret a node
// takes unchanged from a shared type is neither written over the type nor
// stored: the library keeps providing it.
func TestSaveTopologyLeavesInheritedSecretsWithTheType(t *testing.T) {
	root, types := t.TempDir(), t.TempDir()
	writeSourceFileForTest(t, root, "scenario.yaml", "id: demo\nnodes:\n  - {name: n, type: box}\n")
	if err := os.MkdirAll(filepath.Join(types, "control"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(types, "control", "box.yaml"), []byte(legacyType), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRepository(root, types, t.TempDir())
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := r.SaveTopology(t.Context(), "demo", sc.Topology()); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	if descriptor := readSourceFile(t, root, "demo", "scenario.yaml"); strings.Contains(descriptor, "ADMIN_PASSWORD") {
		t.Fatalf("descriptor overrides the type's secret:\n%s", descriptor)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", secretsRel)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat secret store = %v, want none", err)
	}
}

// TestPublishedFilesWithoutSecrets checks a sealed source publishes as it
// is, while the commit view with secrets carries the stored values.
func TestPublishedFilesWithoutSecrets(t *testing.T) {
	root := t.TempDir()
	legacyScenario(t, root)
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.sealDir(t.Context(), filepath.Join(root, "demo"), "demo"); err != nil {
		t.Fatalf("sealDir: %v", err)
	}
	published, err := r.PublishedFiles(t.Context(), "demo", false)
	if err != nil || len(published) != 0 {
		t.Fatalf("PublishedFiles = %v, %v; want the sealed source as it is", published, err)
	}
	published, err = r.PublishedFiles(t.Context(), "demo", true)
	if err != nil {
		t.Fatalf("PublishedFiles with secrets: %v", err)
	}
	want := map[string]string{"scenario.yaml": "TOKEN=t0k", "nodes/box.yaml": "ADMIN_PASSWORD=adm1n"}
	got := map[string]string{}
	for f, data := range published {
		got[f] = string(data)
	}
	for f, secret := range want {
		if !strings.Contains(got[f], secret) {
			t.Fatalf("published %s = %q, want %q", f, got[f], secret)
		}
	}
	if _, err := r.PublishedFiles(t.Context(), "../escape", false); err == nil {
		t.Fatal("PublishedFiles accepted an invalid id")
	}
}

// TestSealRefusesASymlinkedSecretType checks a type file that is a
// symbolic link and holds a secret fails the seal instead of leaking.
func TestSealRefusesASymlinkedSecretType(t *testing.T) {
	root := t.TempDir()
	writeSourceFileForTest(t, root, "scenario.yaml", legacyDescriptor)
	writeSourceFileForTest(t, root, "types/box.yaml", legacyType)
	if err := os.MkdirAll(filepath.Join(root, "demo", "src", "nodes"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../types/box.yaml", filepath.Join(root, "demo", "src", "nodes", "box.yaml")); err != nil {
		t.Fatal(err)
	}
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.PublishedFiles(t.Context(), "demo", false); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("PublishedFiles = %v, want the symlinked type refused", err)
	}
}

// TestSecretKeysErrorFailsTheWrite checks a protocol library that cannot be
// read fails a save instead of writing binding credentials in clear.
func TestSecretKeysErrorFailsTheWrite(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	broken := func(context.Context) (schema.SecretConfigKeys, error) { return nil, errors.New("unreadable") }
	r := NewRepository(root, t.TempDir(), t.TempDir(), WithSecretKeys(broken))
	if err := r.SaveTopology(t.Context(), "demo", actorTopology()); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("SaveTopology = %v, want the key error", err)
	}
	if err := r.SaveMetadata(t.Context(), "demo", "", ""); err == nil {
		t.Fatal("SaveMetadata succeeded without the secret keys")
	}
}

// TestSecretStoreMergeAndClone checks merge adds to a file's entries and a
// clone shares no map with its origin.
func TestSecretStoreMergeAndClone(t *testing.T) {
	s := secretStore{}
	s.merge("f", nil)
	if len(s) != 0 {
		t.Fatalf("merge of nothing = %v, want no entry", s)
	}
	s.merge("f", map[string]string{"a": "1"})
	s.merge("f", map[string]string{"b": "2"})
	c := s.clone()
	c["f"]["a"] = "changed"
	if want := (secretStore{"f": {"a": "1", "b": "2"}}); !reflect.DeepEqual(s, want) {
		t.Fatalf("store = %v, want %v", s, want)
	}
}

// TestPublishedFilesFailures checks every reason the published view cannot
// be built is an error, so nothing leaves unsealed.
func TestPublishedFilesFailures(t *testing.T) {
	broken := func(context.Context) (schema.SecretConfigKeys, error) { return nil, errors.New("unreadable") }
	cases := []struct {
		name  string
		setup func(t *testing.T, root string)
		opts  []Option
		want  string
	}{
		{"secret keys unreadable", legacyScenario, []Option{WithSecretKeys(broken)}, "unreadable"},
		{"corrupt store", func(t *testing.T, root string) {
			legacyScenario(t, root)
			writeStoreFile(t, root, "{")
		}, nil, secretsRel},
		{"corrupt legacy keys", func(t *testing.T, root string) {
			legacyScenario(t, root)
			path := filepath.Join(root, "demo", modelKeysRel)
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, nil, modelKeysRel},
		{"invalid local type", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "scenario.yaml", legacyDescriptor)
			writeSourceFileForTest(t, root, "nodes/box.yaml", "image: [\n")
		}, nil, `"box"`},
		{"descriptor that does not decode", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "scenario.yaml", "nodes: [\n")
		}, nil, "scenario"},
		{"descriptor that does not resolve", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "scenario.yaml", "id: demo\nnodes:\n  - {name: n, type: ghost}\n")
		}, nil, "ghost"},
		{"no descriptor", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "files/x", "x")
		}, nil, descriptorFile},
		{"nodes is a file", func(t *testing.T, root string) {
			writeSourceFileForTest(t, root, "scenario.yaml", legacyDescriptor)
			writeSourceFileForTest(t, root, "nodes", "not a directory")
		}, nil, nodesRel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			tc.setup(t, root)
			r := NewRepository(root, t.TempDir(), t.TempDir(), tc.opts...)
			for _, include := range []bool{false, true} {
				if _, err := r.PublishedFiles(t.Context(), "demo", include); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("PublishedFiles(include %v) = %v, want an error naming %q", include, err, tc.want)
				}
			}
			if err := r.sealDir(t.Context(), filepath.Join(root, "demo"), "demo"); err == nil {
				t.Fatal("sealDir succeeded")
			}
		})
	}
}

// TestCreateAndImportRefuseWhatCannotBeSealed checks a template or an
// archive whose secrets cannot be taken out is not published.
func TestCreateAndImportRefuseWhatCannotBeSealed(t *testing.T) {
	broken := func(context.Context) (schema.SecretConfigKeys, error) { return nil, errors.New("unreadable") }
	root, template := t.TempDir(), t.TempDir()
	legacyScenario(t, template)
	r := NewRepository(root, t.TempDir(), t.TempDir(), WithSecretKeys(broken))
	if err := r.Create(t.Context(), "demo", "Demo", "", "", filepath.Join(template, "demo")); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("Create = %v, want the key error", err)
	}
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": legacyDescriptor, "src/nodes/box.yaml": legacyType})
	if err := r.Import(t.Context(), "copy", bytes.NewReader(archive), 1<<20, 100); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("Import = %v, want the key error", err)
	}
	if ids, err := r.IDs(t.Context()); err != nil || len(ids) != 0 {
		t.Fatalf("IDs = %v, %v; want nothing published", ids, err)
	}
}
