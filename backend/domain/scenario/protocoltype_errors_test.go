package scenario

import (
	"testing"
)

// TestRawProtocolTypeValidate checks validate rejects a missing id, a role
// with no id, and an invalid signals-block field.
func TestRawProtocolTypeValidate(t *testing.T) {
	cases := []struct {
		name    string
		rp      rawProtocolType
		wantErr bool
	}{
		{"missing id", rawProtocolType{}, true},
		{"role with no id", rawProtocolType{ID: "p", Roles: []rawProtocolRole{{Label: "no id"}}}, true},
		{
			"signals field unknown kind",
			rawProtocolType{
				ID:      "p",
				Roles:   []rawProtocolRole{{ID: "server"}},
				Signals: rawSignalSchema{Fields: []rawFieldSpec{{Key: "level", Kind: "carrier-pigeon"}}},
			},
			true,
		},
		{
			"valid",
			rawProtocolType{
				ID:    "p",
				Roles: []rawProtocolRole{{ID: "server"}},
			},
			false,
		},
		{
			"a bus and a member of it",
			rawProtocolType{ID: "p", Config: []rawFieldSpec{{Key: "bus", Kind: "can_bus"}, {Key: "target", Kind: "bus_member"}}},
			false,
		},
		{
			"a bus member with no bus to pick it from",
			rawProtocolType{ID: "p", Config: []rawFieldSpec{{Key: "target", Kind: "bus_member"}}},
			true,
		},
		{
			"two buses",
			rawProtocolType{ID: "p", Config: []rawFieldSpec{{Key: "a", Kind: "can_bus"}, {Key: "b", Kind: "can_bus"}}},
			true,
		},
		{
			"a bus among the signal columns",
			rawProtocolType{ID: "p", Signals: rawSignalSchema{Fields: []rawFieldSpec{{Key: "bus", Kind: "can_bus"}}}},
			true,
		},
		{
			"an enum with no options",
			rawProtocolType{ID: "p", Config: []rawFieldSpec{{Key: "mode", Kind: "enum"}}},
			true,
		},
		{
			"a range with min above max",
			rawProtocolType{ID: "p", Config: []rawFieldSpec{{Key: "port", Kind: "integer", Min: new(float64(10)), Max: new(float64(1))}}},
			true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.rp.validate()
			if (err != nil) != c.wantErr {
				t.Fatalf("validate() error = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}

// TestValidateFieldSpecsEmptyKey checks validateFieldSpecs rejects a field
// with no key directly, rather than only through the full descriptor.
func TestValidateFieldSpecsEmptyKey(t *testing.T) {
	_, err := validateFieldSpecs("p", "config", []rawFieldSpec{{Kind: "string"}}, nil)
	if err == nil {
		t.Fatal("expected an error for a field with no key")
	}
}
