package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
)

// templateDescriptor is a template's scenario.yaml: one plant node with its
// script in files/ and a node of a type local to the template.
const templateDescriptor = `id: tank-template
name: Tank Template
description: A draining tank.
icon: Gauge
signals:
  - id: level
nodes:
  - name: tank
    type: fixture_plant
    runtime: plant
    plant:
      script: files/tank.py
      sensors: [level]
      step: 100ms
  - name: probe
    type: probe
`

// writeTemplate writes a template scenario directory, with the fixture node
// types in its src/nodes/, and returns it.
func writeTemplate(t *testing.T, descriptor string) string {
	t.Helper()
	dir := t.TempDir()
	scenariotest.WriteTypes(t, filepath.Join(dir, "src", "nodes"))
	for rel, content := range map[string]string{
		"src/scenario.yaml":    descriptor,
		"src/files/tank.py":    "def initial():\n    return {'level': 1.0}\n",
		"src/nodes/probe.yaml": "runtime: image\nimage:\n  ref: busybox\n",
	} {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCreateFromTemplateCopiesSourceUnderNewIdentity(t *testing.T) {
	tmpl := writeTemplate(t, templateDescriptor)
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.Create(t.Context(), "my-tank", "My Tank", "Mine.", "Droplet", tmpl); err != nil {
		t.Fatalf("Create: %v", err)
	}
	sc, err := r.Load(t.Context(), "my-tank")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if sc.ID != "my-tank" || sc.Name != "My Tank" || sc.Description != "Mine." || sc.Icon != "Droplet" {
		t.Errorf("metadata = %q %q %q %q", sc.ID, sc.Name, sc.Description, sc.Icon)
	}
	if len(sc.Nodes) != 2 || len(sc.Signals) != 1 {
		t.Errorf("topology = %d nodes, %d signals", len(sc.Nodes), len(sc.Signals))
	}
	got, err := r.ReadFile(t.Context(), "my-tank", "files/tank.py")
	if err != nil || !strings.Contains(got, "initial") {
		t.Errorf("files/tank.py = %q, %v", got, err)
	}
	// The template is read, never written.
	data, err := os.ReadFile(filepath.Join(tmpl, "src", "scenario.yaml"))
	if err != nil || string(data) != templateDescriptor {
		t.Errorf("template descriptor changed: %q, %v", data, err)
	}
}

func TestCreateFromTemplateRefusals(t *testing.T) {
	symlinked := writeTemplate(t, templateDescriptor)
	if err := os.Symlink("/etc/passwd", filepath.Join(symlinked, "src", "files", "link")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		tmpl string
		want string
	}{
		{"missing source", t.TempDir(), "from template"},
		{"symlink", symlinked, "not a regular file or directory"},
		{"unknown type", writeTemplate(t, strings.Replace(templateDescriptor, "type: probe", "type: absent", 1)), "absent"},
		{"malformed descriptor", writeTemplate(t, "nodes: ["), "my-tank"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			r := NewRepository(root, t.TempDir(), t.TempDir())
			err := r.Create(t.Context(), "my-tank", "My Tank", "", "", tc.tmpl)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Create error = %v, want it to contain %q", err, tc.want)
			}
			// Nothing is published, and staging is cleaned up.
			if entries, _ := os.ReadDir(root); len(entries) != 0 {
				t.Errorf("scenarios root holds %v after a refused Create", entries)
			}
		})
	}
}

func TestCreateFromTemplateRefusesTakenID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.Create(t.Context(), "my-tank", "My Tank", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := r.Create(t.Context(), "my-tank", "My Tank", "", "", writeTemplate(t, templateDescriptor)); !errors.Is(err, ErrExists) {
		t.Fatalf("Create error = %v, want ErrExists", err)
	}
}
