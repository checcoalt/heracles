package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// ProtocolIDs returns, sorted, the protocols a binding may name.
func ProtocolIDs() []string {
	return slices.Sorted(maps.Keys(knownProtocols))
}

// DecodeProtocolType decodes and validates data, the descriptor of protocol
// id, refusing unknown fields.
func DecodeProtocolType(data []byte, id string) (schema.ProtocolType, error) {
	pt := schema.ProtocolType{ID: id}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err := dec.Decode(&pt)
	if err == nil {
		err = validateProtocolType(pt)
	}
	if err != nil {
		return schema.ProtocolType{}, fmt.Errorf("protocol type %q: %w", id, err)
	}
	return pt, nil
}

// validateProtocolType checks that a descriptor's roles have an id and its
// settings are well formed.
func validateProtocolType(pt schema.ProtocolType) error {
	roles := map[string]bool{}
	for _, r := range pt.Roles {
		if r.ID == "" {
			return errors.New("role id is required")
		}
		roles[r.ID] = true
	}
	keys := map[string]bool{}
	for _, f := range pt.Config {
		if f.Key == "" {
			return errors.New("config field key is required")
		}
		if keys[f.Key] {
			return fmt.Errorf("config field %q is declared twice", f.Key)
		}
		keys[f.Key] = true
		if err := validateFieldSpec(f, roles); err != nil {
			return fmt.Errorf("config field %q %w", f.Key, err)
		}
	}
	return validateBusReferences(pt.Config)
}

// validateFieldSpec checks a field's kind, options, range, roles, against the
// protocol's own, and default, against the rest.
func validateFieldSpec(f schema.FieldSpec, roles map[string]bool) error {
	if !f.Kind.Valid() {
		return fmt.Errorf("has unknown kind %q", f.Kind)
	}
	if f.Kind == schema.FieldKindEnum && len(f.Options) == 0 {
		return errors.New("is an enum with no options")
	}
	if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
		return fmt.Errorf("has min %g above max %g", *f.Min, *f.Max)
	}
	for _, role := range f.Roles {
		if !roles[role] {
			return fmt.Errorf("scopes to unknown role %q", role)
		}
	}
	if err := checkFieldValue(f, f.Default); err != nil {
		return fmt.Errorf("has a wrong default: %w", err)
	}
	return nil
}

// validateBusReferences checks a config's bus references: at most one
// can_bus field, and a bus_member field only beside one, whose bus it picks
// a member of.
func validateBusReferences(config []schema.FieldSpec) error {
	buses, members := 0, 0
	for _, f := range config {
		switch f.Kind {
		case schema.FieldKindCANBus:
			buses++
		case schema.FieldKindBusMember:
			members++
		}
	}
	if buses > 1 {
		return fmt.Errorf("config has %d can_bus fields, at most one", buses)
	}
	if members > 0 && buses == 0 {
		return errors.New("a bus_member field needs a can_bus field to pick its bus")
	}
	return nil
}
