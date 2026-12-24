package config

import (
	"encoding"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// durationType is time.Duration's reflect.Type, parsed from its string form
// rather than set as an integer.
var durationType = reflect.TypeOf(time.Duration(0))

// textUnmarshalerType is encoding.TextUnmarshaler's reflect.Type, implemented
// by a leaf that parses its own text (netip.Addr).
var textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()

// SetPath sets the leaf at dotted TOML path on cfg to value, parsed to the
// leaf's type: a scalar (string, bool, integer, duration, IP address) or an
// entry of a string map ("hardware.ports.uplink-a"). An edited map is a
// fresh copy, so a shallow copy of cfg never aliases the original.
func SetPath(cfg *AppConfig, path string, value string) error {
	t, err := walk(cfg, path)
	if err != nil {
		return err
	}
	if t.entry {
		return setMapEntry(t, path, value)
	}
	if t.field.Kind() == reflect.Slice {
		return fmt.Errorf("path %q: a list field takes a list of entries", path)
	}
	if err := setScalar(t.field, value); err != nil {
		return fmt.Errorf("path %q: %w", path, err)
	}
	return nil
}

// SetListPath sets the list at dotted path on cfg to items, each taken whole;
// empty items clears the list, a blank item is refused.
func SetListPath(cfg *AppConfig, path string, items []string) error {
	t, err := walk(cfg, path)
	if err != nil {
		return err
	}
	list, ok := t.field.Addr().Interface().(*[]string)
	if t.entry || !ok {
		return fmt.Errorf("path %q: field of type %s is not a list", path, t.field.Type())
	}
	for _, item := range items {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("path %q: empty list entry", path)
		}
	}
	*list = slices.Clone(items)
	return nil
}

// RemovePath deletes the map entry at dotted path ("hardware.devices.mcu-a")
// from a fresh copy of its map; an unknown entry or a field is refused.
func RemovePath(cfg *AppConfig, path string) error {
	t, err := walk(cfg, path)
	if err != nil {
		return err
	}
	if !t.entry {
		return fmt.Errorf("path %q: only a map entry can be removed", path)
	}
	key := reflect.ValueOf(t.key).Convert(t.field.Type().Key())
	if !t.field.MapIndex(key).IsValid() {
		return fmt.Errorf("path %q: unknown entry %q", path, t.key)
	}
	clone := cloneMap(t.field)
	clone.SetMapIndex(key, reflect.Value{})
	t.field.Set(clone)
	return nil
}

// Flatten returns every key of cfg under its dotted TOML path, as SetPath and
// SetListPath take it back: the scalars and the map entries as text, and the
// lists apart.
func Flatten(cfg *AppConfig) (values map[string]string, lists map[string][]string) {
	values, lists = make(map[string]string), make(map[string][]string)
	flatten(reflect.ValueOf(cfg).Elem(), "", values, lists)
	return values, lists
}

// flatten adds the fields of struct v to values and lists, their paths under prefix.
func flatten(v reflect.Value, prefix string, values map[string]string, lists map[string][]string) {
	for i := range v.NumField() {
		path := prefix + v.Type().Field(i).Tag.Get("toml")
		switch leaf := v.Field(i).Interface().(type) {
		case []string:
			lists[path] = leaf
		case map[string]string:
			for key, value := range leaf {
				values[path+"."+key] = value
			}
		case netip.Addr:
			// Unlike String, empty for an unset address
			text, _ := leaf.MarshalText()
			values[path] = string(text)
		default:
			if v.Field(i).Kind() == reflect.Struct {
				flatten(v.Field(i), path+".", values, lists)
			} else {
				values[path] = fmt.Sprint(leaf)
			}
		}
	}
}

// target is where a dotted path lands: a settable field, or an entry of a
// map.
type target struct {
	// field is the settable leaf, or the map holding the entry.
	field reflect.Value
	// key is the map key.
	key string
	// entry reports whether the path names an entry of field.
	entry bool
}

// walk follows dotted path through cfg's TOML tags, down to a leaf or to
// an entry of a map.
func walk(cfg *AppConfig, path string) (target, error) {
	parts := strings.Split(path, ".")
	v := reflect.ValueOf(cfg).Elem()
	for i := 0; ; i++ {
		field, err := fieldByTOMLTag(v, parts[i])
		if err != nil {
			return target{}, fmt.Errorf("path %q: %w", path, err)
		}
		if i == len(parts)-1 {
			return target{field: field}, nil
		}
		// A map: the rest of the path is one key, which may itself hold dots.
		if field.Kind() == reflect.Map {
			key := strings.Join(parts[i+1:], ".")
			if strings.TrimSpace(key) == "" {
				return target{}, fmt.Errorf("path %q: blank map key", path)
			}
			return target{field: field, key: key, entry: true}, nil
		}
		v = field
		if v.Kind() != reflect.Struct {
			return target{}, fmt.Errorf("path %q: %q does not address an editable field", path, strings.Join(parts[:i+1], "."))
		}
	}
}

// setMapEntry sets t's map entry to value, in a fresh copy of the map.
func setMapEntry(t target, path, value string) error {
	elem := reflect.New(t.field.Type().Elem()).Elem()
	if err := setScalar(elem, value); err != nil {
		return fmt.Errorf("path %q: %w", path, err)
	}
	clone := cloneMap(t.field)
	clone.SetMapIndex(reflect.ValueOf(t.key).Convert(t.field.Type().Key()), elem)
	t.field.Set(clone)
	return nil
}

// cloneMap returns a fresh copy of the map m.
func cloneMap(m reflect.Value) reflect.Value {
	clone := reflect.MakeMapWithSize(m.Type(), m.Len())
	for it := m.MapRange(); it.Next(); {
		clone.SetMapIndex(it.Key(), it.Value())
	}
	return clone
}

// fieldByTOMLTag returns struct v's exported field tagged toml:"name".
func fieldByTOMLTag(v reflect.Value, name string) (reflect.Value, error) {
	if v.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("%q does not address a struct field", name)
	}
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).IsExported() && t.Field(i).Tag.Get("toml") == name {
			return v.Field(i), nil
		}
	}
	return reflect.Value{}, fmt.Errorf("unknown field %q", name)
}

// setScalar parses s to settable field's type and sets it: a text
// unmarshaler (an IP address), a duration, a string, a bool or an integer.
func setScalar(field reflect.Value, s string) error {
	// Parsed into a fresh value: a failed UnmarshalText may clobber its receiver.
	if fresh := reflect.New(field.Type()); fresh.Type().Implements(textUnmarshalerType) {
		if err := fresh.Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(s)); err != nil {
			return fmt.Errorf("invalid %s %q: %w", field.Type(), s, err)
		}
		field.Set(fresh.Elem())
		return nil
	}
	if field.Type() == durationType {
		d, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", s, err)
		}
		field.SetInt(int64(d))
		return nil
	}
	switch field.Kind() {
	case reflect.String:
		field.SetString(s)
		return nil
	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return fmt.Errorf("invalid bool %q: %w", s, err)
		}
		field.SetBool(b)
		return nil
	case reflect.Int, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid integer %q: %w", s, err)
		}
		field.SetInt(n)
		return nil
	default:
		return fmt.Errorf("field of type %s is not editable", field.Type())
	}
}
