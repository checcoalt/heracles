package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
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

// legacyType is a scenario-local node type; its values are public, whatever
// their names.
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

// legacyScenario writes scenario demo with a secret in clear in its
// descriptor, and its own node type.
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

// assertSecretsLoad fails unless scenario id loads with the node's secret and
// the type's value.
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
	if sealed["src/nodes/box.yaml"] != legacyType {
		t.Fatalf("archived type = %q, want it as authored", sealed["src/nodes/box.yaml"])
	}
	if !strings.Contains(sealed["src/scenario.yaml"], "MODE=fast") {
		t.Fatalf("archived descriptor lost its plain env entry:\n%s", sealed["src/scenario.yaml"])
	}
	if got := readSourceFile(t, root, "demo", "scenario.yaml"); got != legacyDescriptor {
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
		legacyScenario(t, template)
		r := NewRepository(root, t.TempDir(), t.TempDir())
		if err := r.Create(t.Context(), "demo", "Demo", "", "", filepath.Join(template, "demo")); err != nil {
			t.Fatalf("Create: %v", err)
		}
		assertSealed(t, "created descriptor", readSourceFile(t, root, "demo", "scenario.yaml"))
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
}

// TestSaveTopologyKeepsTypeValuesPublic checks a value a node takes from its
// type is not written while its field stays the type's, stays in clear once
// the node edits that field, and is sealed once the node sets its own.
func TestSaveTopologyKeepsTypeValuesPublic(t *testing.T) {
	root := t.TempDir()
	writeSourceFileForTest(t, root, "scenario.yaml", "id: demo\nnodes:\n  - {name: n, type: ap}\n")
	writeSourceFileForTest(t, root, "nodes/ap.yaml", `image: {ref: "alpine:3.20"}
interfaces:
  - name: wlan0
    radio: {role: ap, ssid: lab, frequency_mhz: 2437, security: {mode: wpa2-psk, passphrase: of-the-type}}
`)
	r := NewRepository(root, t.TempDir(), t.TempDir())
	for _, step := range []struct {
		name    string
		edit    func(*schema.Radio)
		present []string
		absent  []string
	}{
		{"unchanged", func(*schema.Radio) {}, nil, []string{"passphrase"}},
		{"another field", func(c *schema.Radio) { c.SSID = "plant" }, []string{"plant", "of-the-type"}, []string{schema.RedactedSecret}},
		{"its own secret", func(c *schema.Radio) { c.Security.Passphrase = "of-the-node" }, []string{schema.RedactedSecret}, []string{"of-the-node", "of-the-type"}},
	} {
		sc, err := r.Load(t.Context(), "demo")
		if err != nil {
			t.Fatalf("%s: Load: %v", step.name, err)
		}
		topology := sc.Topology()
		step.edit(topology.Nodes[0].Interfaces[0].Radio)
		if err := r.SaveTopology(t.Context(), "demo", topology); err != nil {
			t.Fatalf("%s: SaveTopology: %v", step.name, err)
		}
		descriptor := readSourceFile(t, root, "demo", "scenario.yaml")
		for _, want := range step.present {
			if !strings.Contains(descriptor, want) {
				t.Errorf("%s: descriptor lacks %q:\n%s", step.name, want, descriptor)
			}
		}
		for _, unwanted := range step.absent {
			if strings.Contains(descriptor, unwanted) {
				t.Errorf("%s: descriptor holds %q:\n%s", step.name, unwanted, descriptor)
			}
		}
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
	if len(published) != 1 || !strings.Contains(string(published["scenario.yaml"]), "TOKEN=t0k") {
		t.Fatalf("PublishedFiles with secrets = %q, want the descriptor alone, with its secret", published)
	}
	if _, err := r.PublishedFiles(t.Context(), "../escape", false); err == nil {
		t.Fatal("PublishedFiles accepted an invalid id")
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
