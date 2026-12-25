package scenario

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

const _modbusFixture = `
label: "Modbus TCP"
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
    pattern: "^[a-z]+$"
  - key: device_id
    label: "Unit id"
    kind: integer
    unit: x
    default: "1"
    min: 0
    max: 247
    roles: [client]
  - key: password
    kind: string
    secret: true
  - key: order
    kind: enum
    default: ABCD
    options:
      - value: ABCD
        label: "Big-endian"
address_format: "{space}:{offset}"
`

// TestDecodeProtocolType checks a descriptor's full shape survives decoding,
// under the id its file is named by.
func TestDecodeProtocolType(t *testing.T) {
	got, err := DecodeProtocolType([]byte(_modbusFixture), "modbus_tcp")
	if err != nil {
		t.Fatalf("DecodeProtocolType() = %v", err)
	}
	lowest, highest := 0.0, 247.0
	want := schema.ProtocolType{
		ID:    "modbus_tcp",
		Label: "Modbus TCP",
		Roles: []schema.ProtocolRole{{ID: "server", Label: "Server"}, {ID: "client", Label: "Client"}},
		Config: []schema.FieldSpec{
			{Key: "host", Label: "Host", Kind: schema.FieldKindString, Required: true, Pattern: regexp.MustCompile("^[a-z]+$")},
			{Key: "device_id", Label: "Unit id", Kind: schema.FieldKindInteger, Unit: "x", Default: "1", Min: &lowest, Max: &highest, Roles: []string{"client"}},
			{Key: "password", Kind: schema.FieldKindString, Secret: true},
			{Key: "order", Kind: schema.FieldKindEnum, Default: "ABCD", Options: []schema.FieldOption{{Value: "ABCD", Label: "Big-endian"}}},
		},
		AddressFormat: "{space}:{offset}",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DecodeProtocolType() = %+v, want %+v", got, want)
	}
}

// TestDecodeProtocolTypeRefuses checks each descriptor DecodeProtocolType
// refuses, naming the protocol and the cause.
func TestDecodeProtocolTypeRefuses(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"malformed YAML", "not: [valid", "yaml"},
		{"an unknown top-level field", "extra: 1\n", "extra"},
		{"an id, which the file name gives", "id: bad\n", "id"},
		{"a role without id", "roles: [{label: Server}]\n", "role id is required"},
		{"a field without key", "config: [{kind: string}]\n", "key is required"},
		{"a repeated key", "config: [{key: x, kind: string}, {key: x, kind: float}]\n", `"x" is declared twice`},
		{"an unknown field kind", "config: [{key: x, kind: duration}]\n", `unknown kind "duration"`},
		{"an enum without options", "config: [{key: x, kind: enum}]\n", "no options"},
		{"an empty range", "config: [{key: x, kind: float, min: 2, max: 1}]\n", "min 2 above max 1"},
		{"a field scoped to an undeclared role", "config: [{key: x, kind: string, roles: [ghost]}]\n", "ghost"},
		{"a pattern that does not compile", "config: [{key: x, kind: string, pattern: \"(\"}]\n", "missing closing )"},
		{"a default out of its kind", "config: [{key: x, kind: integer, default: \"1.5\"}]\n", "wrong default"},
		{"a default out of its range", "config: [{key: x, kind: float, min: 1, default: \"0\"}]\n", "wrong default"},
		{"a default that is no option", "config: [{key: x, kind: enum, default: b, options: [{value: a}]}]\n", "wrong default"},
		{"a default off its pattern", "config: [{key: x, kind: string, default: b, pattern: \"^a$\"}]\n", "wrong default"},
		{"two buses", "config: [{key: x, kind: can_bus}, {key: y, kind: can_bus}]\n", "at most one"},
		{"a bus member without a bus", "config: [{key: x, kind: bus_member}]\n", "needs a can_bus field"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeProtocolType([]byte(c.body), "bad")
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), `protocol type "bad"`) {
				t.Fatalf("DecodeProtocolType() = %v, want an error naming the protocol and %q", err, c.want)
			}
		})
	}
}

// libraryProtocolTypes decodes the shipped descriptor of every known protocol.
func libraryProtocolTypes(t *testing.T) []schema.ProtocolType {
	t.Helper()
	var types []schema.ProtocolType
	for _, id := range ProtocolIDs() {
		data, err := os.ReadFile(filepath.Join(protocolLibrary, id+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		pt, err := DecodeProtocolType(data, id)
		if err != nil {
			t.Fatal(err)
		}
		types = append(types, pt)
	}
	return types
}

// protocolLibrary is the repository's own protocols/.
var protocolLibrary = filepath.Join("..", "..", "..", "protocols")

// TestShippedCredentialsAreSecret checks the shipped descriptors keep their
// credential fields secret.
func TestShippedCredentialsAreSecret(t *testing.T) {
	secrets := schema.SecretConfigKeysOf(libraryProtocolTypes(t))
	for _, id := range []string{"mqtt", "opcua"} {
		if !secrets[id]["password"] || !secrets[id]["users"] {
			t.Errorf("%s secret config keys = %v, want password and users", id, secrets[id])
		}
	}
}

// TestProtocolIDsMatchLibrary checks the protocols a binding may name are, in
// order, exactly those protocols/*.yaml describes.
func TestProtocolIDsMatchLibrary(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(protocolLibrary, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var shipped []string
	for _, f := range files {
		shipped = append(shipped, strings.TrimSuffix(filepath.Base(f), ".yaml"))
	}
	slices.Sort(shipped)
	if got := ProtocolIDs(); !slices.Equal(got, shipped) {
		t.Fatalf("ProtocolIDs() = %v, want the shipped %v", got, shipped)
	}
}
