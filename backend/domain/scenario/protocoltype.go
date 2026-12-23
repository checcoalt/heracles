package scenario

import (
	"bytes"
	"errors"
	"fmt"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// rawProtocolType is a protocol descriptor file's on-disk shape.
type rawProtocolType struct {
	ID      string                 `yaml:"id"`
	UI      *rawUI                 `yaml:"ui"`
	Runtime schema.ProtocolRuntime `yaml:"runtime"`
	Roles   []rawProtocolRole      `yaml:"roles"`
	Config  []rawFieldSpec         `yaml:"config"`
	Signals rawSignalSchema        `yaml:"signals"`
}

// The sections below are written on disk exactly as the schema holds them.
type (
	rawFieldSpec    = schema.FieldSpec
	rawProtocolRole = schema.ProtocolRole
	rawSignalSchema = schema.SignalSchema
)

// parseProtocolType parses a protocol descriptor, rejecting unknown fields.
func parseProtocolType(data []byte) (rawProtocolType, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var rp rawProtocolType
	if err := dec.Decode(&rp); err != nil {
		return rawProtocolType{}, fmt.Errorf("parse protocol type: %w", err)
	}
	return rp, nil
}

// validate checks the descriptor's structural shape (roles a field scopes to
// exist, every field Kind is renderable) and returns its domain form.
func (rp rawProtocolType) validate() (schema.ProtocolType, error) {
	if rp.ID == "" {
		return schema.ProtocolType{}, errors.New("protocol type: id is required")
	}
	roleIDs := make(map[string]bool, len(rp.Roles))
	for _, r := range rp.Roles {
		if r.ID == "" {
			return schema.ProtocolType{}, fmt.Errorf("protocol type %q: role id is required", rp.ID)
		}
		roleIDs[r.ID] = true
	}

	if err := validateFieldSpecs(rp.ID, "config", rp.Config, roleIDs); err != nil {
		return schema.ProtocolType{}, err
	}
	if err := validateBusReferences(rp.ID, rp.Config); err != nil {
		return schema.ProtocolType{}, err
	}
	if err := validateFieldSpecs(rp.ID, "signals", rp.Signals.Fields, roleIDs); err != nil {
		return schema.ProtocolType{}, err
	}
	for _, f := range rp.Signals.Fields {
		if f.Kind == schema.FieldKindCANBus || f.Kind == schema.FieldKindBusMember {
			return schema.ProtocolType{}, fmt.Errorf("protocol type %q: signals field %q: a %s field belongs in config", rp.ID, f.Key, f.Kind)
		}
	}

	var ui schema.NodeUI
	if rp.UI != nil {
		ui = schema.NodeUI{Icon: rp.UI.Icon, Label: rp.UI.Label, Description: rp.UI.Description}
	}

	return schema.ProtocolType{ID: rp.ID, UI: ui, Runtime: rp.Runtime, Roles: rp.Roles, Config: rp.Config, Signals: rp.Signals}, nil
}

// validateFieldSpecs checks each field's Key, Kind, and Roles (against
// roleIDs, the protocol's own declared roles). block names the section ("config" or "signals") for error messages.
func validateFieldSpecs(
	protocolID, block string, fields []rawFieldSpec, roleIDs map[string]bool,
) error {
	for _, f := range fields {
		if f.Key == "" {
			return fmt.Errorf("protocol type %q: %s field key is required", protocolID, block)
		}
		// A known kind; an enum needs choices, a range needs min <= max
		if !f.Kind.Valid() {
			return fmt.Errorf(
				"protocol type %q: %s field %q has unknown kind %q", protocolID, block, f.Key, f.Kind,
			)
		}
		if f.Kind == schema.FieldKindEnum && len(f.Options) == 0 {
			return fmt.Errorf("protocol type %q: %s field %q is an enum with no options", protocolID, block, f.Key)
		}
		if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			return fmt.Errorf("protocol type %q: %s field %q has min %g above max %g", protocolID, block, f.Key, *f.Min, *f.Max)
		}
		// Only a config value is redacted; a signal column cannot be secret.
		if f.Secret && block != "config" {
			return fmt.Errorf("protocol type %q: %s field %q cannot be secret", protocolID, block, f.Key)
		}
		for _, roleID := range f.Roles {
			if !roleIDs[roleID] {
				return fmt.Errorf(
					"protocol type %q: %s field %q scopes to unknown role %q",
					protocolID, block, f.Key, roleID,
				)
			}
		}
	}
	return nil
}

// validateBusReferences checks a config's bus references: at most one
// can_bus field, and a bus_member field only beside one, whose bus it picks
// a member of.
func validateBusReferences(protocolID string, config []schema.FieldSpec) error {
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
		return fmt.Errorf("protocol type %q: config has %d can_bus fields, at most one", protocolID, buses)
	}
	if members > 0 && buses == 0 {
		return fmt.Errorf("protocol type %q: a bus_member field needs a can_bus field to pick its bus", protocolID)
	}
	return nil
}

// DecodeProtocolType decodes and validates data, the descriptor of protocol
// type id, refusing an invalid id or a descriptor that declares another one.
func DecodeProtocolType(data []byte, id string) (schema.ProtocolType, error) {
	if !ValidID(id) {
		return schema.ProtocolType{}, fmt.Errorf("invalid protocol type id %q", id)
	}
	rp, err := parseProtocolType(data)
	if err != nil {
		return schema.ProtocolType{}, fmt.Errorf("protocol type %q: %w", id, err)
	}
	pt, err := rp.validate()
	if err != nil {
		return schema.ProtocolType{}, err
	}
	if pt.ID != id {
		return schema.ProtocolType{}, fmt.Errorf("protocol type %q declares id %q", id, pt.ID)
	}
	return pt, nil
}
