package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// shippedProtocols is the repository's own protocols/.
var shippedProtocols = filepath.Join("..", "..", "..", "..", "protocols")

// TestReadProtocols checks the shipped library gives the descriptor of every
// known protocol, in id order.
func TestReadProtocols(t *testing.T) {
	protocols, err := ReadProtocols(t.Context(), shippedProtocols)
	if err != nil {
		t.Fatalf("ReadProtocols() = %v", err)
	}
	ids := scenario.ProtocolIDs()
	if len(protocols) != len(ids) {
		t.Fatalf("ReadProtocols() = %d descriptors, want %d", len(protocols), len(ids))
	}
	for i, p := range protocols {
		if p.ID != ids[i] || p.Label == "" || len(p.Roles) == 0 || p.AddressFormat == "" {
			t.Errorf("descriptor %d = %+v, want the whole one of %s", i, p, ids[i])
		}
	}
}

// TestReadProtocolsFails checks a library that lacks one protocol, or holds an
// invalid descriptor, is refused naming the setting and the file.
func TestReadProtocolsFails(t *testing.T) {
	for name, breakLibrary := range map[string]func(path string) error{
		"missing descriptor": os.Remove,
		"invalid descriptor": func(path string) error { return os.WriteFile(path, []byte("extra: 1\n"), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(shippedProtocols)); err != nil {
				t.Fatal(err)
			}
			if err := breakLibrary(filepath.Join(dir, "mqtt.yaml")); err != nil {
				t.Fatal(err)
			}
			_, err := ReadProtocols(t.Context(), dir)
			if err == nil || !strings.Contains(err.Error(), "paths.protocol_types_dir") || !strings.Contains(err.Error(), "mqtt") {
				t.Fatalf("ReadProtocols() = %v, want the setting and mqtt named", err)
			}
		})
	}
}

// TestProtocols checks a repository gives the library it was built with.
func TestProtocols(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), []schema.ProtocolType{{ID: "mqtt"}})
	if got := r.Protocols(); len(got) != 1 || got[0].ID != "mqtt" {
		t.Fatalf("Protocols() = %+v, want mqtt", got)
	}
}
