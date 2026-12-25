package scenario

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// secretFields lists the paths of the fields of t that carry a secret tag, an
// embedded struct's as its parent's.
func secretFields(t reflect.Type, path string) []string {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		return secretFields(t.Elem(), path)
	case reflect.Struct:
		var out []string
		for f := range t.Fields() {
			at := path + "." + f.Name
			if f.Anonymous {
				at = path
			}
			if tag := f.Tag.Get("secret"); tag == "" {
				out = append(out, secretFields(f.Type, at)...)
			} else {
				out = append(out, at+" "+tag)
			}
		}
		return out
	}
	return nil
}

// TestRawFieldsCarryTheSchemaSecrets checks the descriptor's raw types tag the
// secrets the schema tags, at the same paths: a load fills them by those of the
// topology that stored them.
func TestRawFieldsCarryTheSchemaSecrets(t *testing.T) {
	raw := secretFields(reflect.TypeFor[rawScenario](), "")
	want := secretFields(reflect.TypeFor[schema.Topology](), "")
	// A type's values are public, and the descriptor holds none of them
	want = slices.DeleteFunc(want, func(path string) bool { return strings.HasPrefix(path, ".Types.") })
	slices.Sort(raw)
	slices.Sort(want)
	if len(want) == 0 || !slices.Equal(raw, want) {
		t.Fatalf("raw secrets = %v\nwant the schema's %v", raw, want)
	}
}
