package scenario

import (
	"fmt"
	"reflect"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// onlyOverrides reduces a fully resolved node to its id, name, its `type:`
// reference and only the fields that are set and differ from the type's, so
// the type stays a live reference. Fields are compared by reflection over rawNode.
func onlyOverrides(full, base rawNode) rawNode {
	out := rawNode{ID: full.ID, Name: full.Name, Type: full.Type}
	fullV, baseV, outV := reflect.ValueOf(full), reflect.ValueOf(base), reflect.ValueOf(&out).Elem()
	for i := range fullV.NumField() {
		field := fullV.Type().Field(i)
		// Skip unexported bookkeeping fields (rawNode.resolved).
		if !field.IsExported() {
			continue
		}
		switch field.Name {
		case "ID", "Name", "Type":
			continue
		case "Env":
			// Env is diffed per key, not as a whole list.
			if diff := envOverrides(full.Env, base.Env); diff != nil {
				outV.FieldByName("Env").Set(reflect.ValueOf(diff))
			}
			continue
		case "Cmd":
			// cmd, script and network_device exclude each other: an instance
			// choosing script or network_device must clear the type's cmd.
			if full.Cmd == nil && len(items(base.Cmd)) > 0 && (full.Script != "" || full.NetworkDevice != nil) {
				out.Cmd = &[]string{}
				continue
			}
		}
		fv := fullV.Field(i)
		if reflect.DeepEqual(fv.Interface(), baseV.Field(i).Interface()) {
			continue
		}
		// A nil list or url is unset (neither has presence on the wire): leave
		// the key out so the type's value is inherited. Only a non-nil empty
		// list is written as an explicit clear.
		if fv.Kind() == reflect.Pointer && fv.IsNil() {
			continue
		}
		outV.Field(i).Set(fv)
	}
	return out
}

// EncodeType renders a node as the YAML body of a node type, dropping its id,
// name and type reference (each placed node has its own) and writing only the
// fields that are set. It returns an error when marshalling fails.
func EncodeType(n schema.Node) ([]byte, error) {
	raw := nodeToRaw(n)
	raw.ID = ""
	raw.Name = ""
	raw.Type = ""
	out, err := yaml.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode node type: %w", err)
	}
	return out, nil
}
