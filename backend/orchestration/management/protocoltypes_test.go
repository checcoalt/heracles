package management

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeProtocolTypes writes each descriptor body under dir by file name.
func writeProtocolTypes(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		writeFile(t, filepath.Join(dir, name), body)
	}
}

// TestListProtocolTypes checks the library lists every .yaml descriptor,
// sorted by id rather than by file name, and skips other files and
// directories.
func TestListProtocolTypes(t *testing.T) {
	dir := t.TempDir()
	writeProtocolTypes(t, dir, map[string]string{
		"modbus.yaml":   "id: modbus\nroles:\n  - id: server\n",
		"modbus-x.yaml": "id: modbus-x\n",
		"README.md":     "not a protocol type",
	})
	if err := os.Mkdir(filepath.Join(dir, "drafts.yaml"), 0o750); err != nil {
		t.Fatal(err)
	}
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	o.cfg.Paths.ProtocolTypesDir = dir

	types, err := o.ListProtocolTypes(t.Context())
	if err != nil {
		t.Fatalf("ListProtocolTypes: %v", err)
	}
	if len(types) != 2 || types[0].ID != "modbus" || types[1].ID != "modbus-x" {
		t.Fatalf("ListProtocolTypes = %+v, want [modbus modbus-x]", types)
	}
	if len(types[0].Roles) != 1 || types[0].Roles[0].ID != "server" {
		t.Fatalf("modbus roles = %+v, want the decoded [server]", types[0].Roles)
	}
}

// TestListProtocolTypesMissingDir checks a protocol library that does not
// exist is empty, not an error.
func TestListProtocolTypesMissingDir(t *testing.T) {
	types, err := listProtocolTypes(t.Context(), filepath.Join(t.TempDir(), "absent"))
	if err != nil || types != nil {
		t.Fatalf("listProtocolTypes(missing) = %v, %v; want nil, nil", types, err)
	}
}

// TestListProtocolTypesFails checks one unreadable or invalid descriptor, or
// an unreadable library, fails the whole listing with the cause.
func TestListProtocolTypesFails(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		want  string
	}{
		{"an invalid descriptor", func(t *testing.T, dir string) {
			writeProtocolTypes(t, dir, map[string]string{"modbus.yaml": "id: other\n"})
		}, `declares id "other"`},
		{"an invalid id in a file name", func(t *testing.T, dir string) {
			writeProtocolTypes(t, dir, map[string]string{"Bad Name.yaml": "id: x\n"})
		}, "invalid protocol type id"},
		{"an unreadable descriptor", func(t *testing.T, dir string) {
			writeProtocolTypes(t, dir, map[string]string{"modbus.yaml": "id: modbus\n"})
			makeUnreadable(t, filepath.Join(dir, "modbus.yaml"))
		}, "read protocol type"},
		{"an unreadable library", func(t *testing.T, dir string) {
			makeUnreadable(t, dir)
		}, "open protocol types dir"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			c.setup(t, dir)
			if _, err := listProtocolTypes(t.Context(), dir); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("listProtocolTypes = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// makeUnreadable removes every permission from path until the test ends; it
// skips the test under root, whom permissions do not stop.
func makeUnreadable(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads regardless of permissions")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, info.Mode()) })
}
