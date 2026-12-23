package scenario

import (
	"fmt"
	"reflect"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// normalizedType returns the raw type node as a node placed from it, with
// nothing of its own, reads back: the form onlyOverrides compares, whatever
// spelling the type's file uses. A type that does not validate alone is
// returned as it is.
func normalizedType(base rawNode) rawNode {
	alone, err := mergeRawNode(base, rawNode{Name: "type"}).validate()
	if err != nil {
		return base
	}
	return nodeToRaw(alone)
}

// onlyOverrides reduces a fully resolved node to its id, name, its `type:`
// reference and only the fields that differ from its normalized type's, so
// the type stays a live reference. A list or url the node leaves empty and
// the type sets is written as an explicit clear. Fields are compared by
// reflection over rawNode.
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
		}
		fv, bv := fullV.Field(i), baseV.Field(i)
		switch {
		case clearable(field.Type) && isEmpty(fv):
			if !isEmpty(bv) {
				empty := reflect.New(field.Type.Elem())
				if field.Type.Elem().Kind() == reflect.Slice {
					empty.Elem().Set(reflect.MakeSlice(field.Type.Elem(), 0, 0))
				}
				outV.Field(i).Set(empty)
			}
		case fv.Kind() == reflect.Pointer && fv.IsNil():
			// An absent block inherits the type's.
		case !reflect.DeepEqual(fv.Interface(), bv.Interface()):
			outV.Field(i).Set(fv)
		}
	}
	return out
}

// clearable reports whether a rawNode field of type t is a list or a url,
// whose empty value on disk clears the type's.
func clearable(t reflect.Type) bool {
	return t.Kind() == reflect.Pointer && (t.Elem().Kind() == reflect.Slice || t.Elem().Kind() == reflect.String)
}

// isEmpty reports whether the clearable field v is absent or holds nothing.
func isEmpty(v reflect.Value) bool {
	return v.IsNil() || v.Elem().Len() == 0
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
