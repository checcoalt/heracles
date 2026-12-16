package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

const _modbusFixture = `
id: modbus_tcp
ui:
  icon: Network
  label: "Modbus TCP"
runtime:
  module: runner.protocols.modbus
  class: ModbusStack
roles:
  - id: server
    label: "Server"
  - id: client
    label: "Client"
config:
  - key: host
    label: "Host"
    kind: string
    required: true
  - key: device_id
    label: "Unit id"
    kind: integer
    default: "1"
    min: 0
    max: 247
    roles: [client]
signals:
  label: "Registers"
  address:
    template: "{space}:{offset}"
    pattern: "^(hr|coil):\\d+$"
  fields:
    - key: space
      label: "Space"
      kind: enum
      options:
        - value: hr
          label: "Holding register"
        - value: coil
          label: "Coil"
    - key: offset
      label: "Offset"
      kind: integer
      min: 0
`

// TestDecodeProtocolType checks a descriptor's full shape survives decoding:
// UI, roles, a role-scoped config field with numeric bounds, and the signal
// schema's address template and enum-typed column.
func TestDecodeProtocolType(t *testing.T) {
	pt, err := DecodeProtocolType([]byte(_modbusFixture), "modbus_tcp")
	if err != nil {
		t.Fatalf("DecodeProtocolType() = %v", err)
	}
	if pt.ID != "modbus_tcp" || pt.UI.Icon != "Network" || pt.UI.Label != "Modbus TCP" {
		t.Errorf("ProtocolType = %+v, want id modbus_tcp with UI {Network, Modbus TCP}", pt)
	}
	if pt.Runtime.Module != "runner.protocols.modbus" || pt.Runtime.Class != "ModbusStack" {
		t.Errorf("Runtime = %+v", pt.Runtime)
	}
	if len(pt.Roles) != 2 || pt.Roles[0].ID != "server" || pt.Roles[1].ID != "client" {
		t.Fatalf("Roles = %+v, want [server, client]", pt.Roles)
	}
	if len(pt.Config) != 2 {
		t.Fatalf("Config = %+v, want 2 fields", pt.Config)
	}
	deviceID := pt.Config[1]
	if deviceID.Key != "device_id" || deviceID.Kind != "integer" || deviceID.Default != "1" {
		t.Errorf("Config[1] = %+v", deviceID)
	}
	if deviceID.Min == nil || *deviceID.Min != 0 || deviceID.Max == nil || *deviceID.Max != 247 {
		t.Errorf("Config[1] min/max = %v/%v, want 0/247", deviceID.Min, deviceID.Max)
	}
	if len(deviceID.Roles) != 1 || deviceID.Roles[0] != "client" {
		t.Errorf("Config[1].Roles = %v, want [client]", deviceID.Roles)
	}
	if pt.Signals.Label != "Registers" || pt.Signals.Address.Template != "{space}:{offset}" {
		t.Errorf("Signals = %+v", pt.Signals)
	}
	if len(pt.Signals.Fields) != 2 || pt.Signals.Fields[0].Kind != "enum" {
		t.Fatalf("Signals.Fields = %+v", pt.Signals.Fields)
	}
	if len(pt.Signals.Fields[0].Options) != 2 || pt.Signals.Fields[0].Options[0].Value != "hr" {
		t.Errorf("Signals.Fields[0].Options = %+v", pt.Signals.Fields[0].Options)
	}
}

// TestDecodeProtocolTypeRefuses checks each descriptor DecodeProtocolType
// refuses, with the part of the error that names the cause.
func TestDecodeProtocolTypeRefuses(t *testing.T) {
	cases := []struct {
		name, id, body, want string
	}{
		{"an invalid id", "..", "id: ..\n", "invalid protocol type id"},
		{"malformed YAML", "bad", "not: [valid", "parse protocol type"},
		{"an unknown top-level field", "bad", "id: bad\nextra: 1\n", "parse protocol type"},
		{"an id other than its own", "modbus_tcp", "id: something_else\n", `declares id "something_else"`},
		{"an unknown field kind", "bad", "id: bad\nconfig:\n  - key: x\n    kind: not-a-kind\n", "not-a-kind"},
		{"a field scoped to an undeclared role", "bad", "id: bad\nconfig:\n  - key: x\n    kind: string\n    roles: [ghost]\n", "ghost"},
		{"a secret signal column", "bad", "id: bad\nsignals:\n  fields:\n    - key: x\n      kind: string\n      secret: true\n", "cannot be secret"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeProtocolType([]byte(c.body), c.id)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("DecodeProtocolType() = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// TestDecodeProtocolTypeSecretConfigField checks a config field may be
// marked secret.
func TestDecodeProtocolTypeSecretConfigField(t *testing.T) {
	pt, err := DecodeProtocolType([]byte("id: ok\nconfig:\n  - key: password\n    kind: string\n    secret: true\n"), "ok")
	if err != nil || len(pt.Config) != 1 || !pt.Config[0].Secret {
		t.Fatalf("DecodeProtocolType() = %+v, %v, want a secret config field", pt, err)
	}
}

// libraryProtocolTypes decodes every descriptor of the repository's
// protocols/ library.
func libraryProtocolTypes(t *testing.T) []schema.ProtocolType {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "protocols")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read protocol library: %v", err)
	}
	var types []schema.ProtocolType
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		pt, err := DecodeProtocolType(data, id)
		if err != nil {
			t.Fatalf("decode %s: %v", e.Name(), err)
		}
		types = append(types, pt)
	}
	return types
}

// TestRealProtocolLibraryDecodes checks the repository's protocols/*.yaml
// descriptors decode cleanly and keep their credential fields secret.
func TestRealProtocolLibraryDecodes(t *testing.T) {
	types := libraryProtocolTypes(t)
	ids := make(map[string]bool, len(types))
	for _, pt := range types {
		ids[pt.ID] = true
	}
	for _, want := range []string{"modbus_tcp", "ethernet_ip"} {
		if !ids[want] {
			t.Errorf("real protocol library missing %q, got %+v", want, types)
		}
	}
	// The credential fields are redacted on every read of the scenario.
	secrets := schema.SecretConfigKeysOf(types)
	for _, id := range []string{"mqtt", "opcua"} {
		if !secrets[id]["password"] || !secrets[id]["users"] {
			t.Errorf("%s secret config keys = %v, want password and users", id, secrets[id])
		}
	}
}

// TestKnownProtocolsMatchLibrary checks the protocols a binding may name,
// and their roles, are exactly those protocols/*.yaml declares.
func TestKnownProtocolsMatchLibrary(t *testing.T) {
	types := libraryProtocolTypes(t)
	if len(types) != len(knownProtocols) {
		t.Fatalf("library has %d protocols, knownProtocols %d", len(types), len(knownProtocols))
	}
	for _, pt := range types {
		meta, ok := knownProtocols[pt.ID]
		if !ok {
			t.Errorf("protocol %q is in the library but not in knownProtocols", pt.ID)
			continue
		}
		if len(pt.Roles) != len(meta.roles) {
			t.Errorf("protocol %q: library roles %v, knownProtocols %v", pt.ID, pt.Roles, meta.roles)
		}
		for _, r := range pt.Roles {
			if !meta.roles[r.ID] {
				t.Errorf("protocol %q: role %q missing from knownProtocols", pt.ID, r.ID)
			}
		}
	}
}
