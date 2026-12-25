package schema

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// secretSlot is one secret reachable from a value: its path, and how to
// read and write the string that holds it.
type secretSlot struct {
	path string
	// exported is set for a secret its struct keeps in the source (a
	// ModelProvider with ExportKey).
	exported bool
	get      func() string
	set      func(string)
}

// secretWalker visits every secret reachable from a value; configSecret
// decides which binding config keys are secrets.
type secretWalker struct {
	configSecret func(protocol, key string) bool
	visit        func(secretSlot)
}

// ExtractSecrets replaces each non-empty secret of v that leaves the source by
// RedactedSecret, and returns the values it replaced by path. keys names the
// secrets of protocol binding configs. A provider key marked ExportKey, and a
// secret that already is the placeholder, stay as they are.
func ExtractSecrets[T any](v *T, keys SecretConfigKeys) map[string]string {
	secrets := map[string]string{}
	w := secretWalker{
		configSecret: func(protocol, key string) bool { return keys[protocol][key] },
		visit: func(s secretSlot) {
			if value := s.get(); !s.exported && value != "" && value != RedactedSecret {
				secrets[s.path] = value
				s.set(RedactedSecret)
			}
		},
	}
	w.walk(reflect.ValueOf(v).Elem(), "")
	return secrets
}

// FillSecrets replaces each RedactedSecret of v whose path has a
// value in secrets, and returns how many it replaced. Any binding config
// key may be filled.
func FillSecrets[T any](v *T, secrets map[string]string) int {
	filled := 0
	w := secretWalker{
		configSecret: func(string, string) bool { return true },
		visit: func(s secretSlot) {
			if value, ok := secrets[s.path]; ok && s.get() == RedactedSecret {
				s.set(value)
				filled++
			}
		},
	}
	w.walk(reflect.ValueOf(v).Elem(), "")
	return filled
}

// UnsetSecrets returns, sorted, the paths of the secrets of v that are
// still RedactedSecret: values this host does not hold.
func UnsetSecrets[T any](v T) []string {
	var paths []string
	w := secretWalker{
		configSecret: func(string, string) bool { return true },
		visit: func(s secretSlot) {
			if s.get() == RedactedSecret {
				paths = append(paths, s.path)
			}
		},
	}
	w.walk(reflect.ValueOf(&v).Elem(), "")
	slices.Sort(paths)
	return paths
}

// walk visits every secret reachable from v, an addressable value at path. An
// embedded struct's fields are its parent's, in the path too.
func (w secretWalker) walk(v reflect.Value, path string) {
	unshare(v)
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			w.walk(v.Elem(), path)
		}
	case reflect.Slice:
		for i := range v.Len() {
			w.walk(v.Index(i), path+entryKey(v, i))
		}
	case reflect.Map:
		// A map value is not addressable: walk a copy and store it back.
		for _, k := range v.MapKeys() {
			elem := reflect.New(v.Type().Elem()).Elem()
			elem.Set(v.MapIndex(k))
			w.walk(elem, fmt.Sprintf("%s[%v]", path, k))
			v.SetMapIndex(k, elem)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			switch f := v.Type().Field(i); {
			case f.Anonymous:
				w.walk(v.Field(i), path)
			case f.IsExported():
				w.walkField(f, v, path+"."+f.Name)
			}
		}
	}
}

// unshare gives v, a pointer, slice or map, storage of its own, so a secret set
// through it changes no other value that shares it.
func unshare(v reflect.Value) {
	switch {
	case v.Kind() == reflect.Pointer && !v.IsNil():
		own := reflect.New(v.Type().Elem())
		own.Elem().Set(v.Elem())
		v.Set(own)
	case v.Kind() == reflect.Slice && !v.IsNil():
		own := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		reflect.Copy(own, v)
		v.Set(own)
	case v.Kind() == reflect.Map && !v.IsNil():
		own := reflect.MakeMapWithSize(v.Type(), v.Len())
		for _, k := range v.MapKeys() {
			own.SetMapIndex(k, v.MapIndex(k))
		}
		v.Set(own)
	}
}

// walkField visits the secrets of field f of the struct parent by its
// secret tag, and walks into an untagged field.
func (w secretWalker) walkField(f reflect.StructField, parent reflect.Value, path string) {
	path = strings.TrimPrefix(path, ".")
	field := parent.FieldByIndex(f.Index)
	switch f.Tag.Get(secretTag) {
	case secretValue:
		export := parent.FieldByName("ExportKey")
		w.visit(secretSlot{
			path:     path,
			exported: export.IsValid() && export.Kind() == reflect.Bool && export.Bool(),
			get:      field.String,
			set:      field.SetString,
		})
	case secretEnv:
		w.walkEnv(field, path)
	case secretConfig:
		w.walkConfig(field, parent.FieldByName("Protocol").String(), path)
	default:
		w.walk(field, path)
	}
}

// walkEnv visits the value of each KEY=VALUE entry of env whose key
// SecretEnvName accepts, at path[KEY#n] for the n-th entry of that key.
func (w secretWalker) walkEnv(env reflect.Value, path string) {
	unshare(env)
	seen := map[string]int{}
	for i := range env.Len() {
		entry := env.Index(i)
		key, _, ok := strings.Cut(entry.String(), "=")
		if !ok || !SecretEnvName(key) {
			continue
		}
		occurrence := seen[key]
		seen[key]++
		w.visit(secretSlot{
			path: fmt.Sprintf("%s[%s#%d]", path, key, occurrence),
			get: func() string {
				_, value, _ := strings.Cut(entry.String(), "=")
				return value
			},
			set: func(value string) { entry.SetString(key + "=" + value) },
		})
	}
}

// walkConfig visits the secret keys of the binding config of protocol.
func (w secretWalker) walkConfig(config reflect.Value, protocol, path string) {
	unshare(config)
	for _, k := range config.MapKeys() {
		if !w.configSecret(protocol, k.String()) {
			continue
		}
		w.visit(secretSlot{
			path: fmt.Sprintf("%s[%s]", path, k.String()),
			get:  func() string { return config.MapIndex(k).String() },
			set: func(value string) {
				config.SetMapIndex(k, reflect.ValueOf(value).Convert(config.Type().Elem()))
			},
		})
	}
}

// entryKey names list[i] in a secret's path: by its Name or Address, a
// protocol binding by its protocol, role and occurrence among its equals,
// any other entry by its index.
func entryKey(list reflect.Value, i int) string {
	elem := list.Index(i)
	if b, ok := elem.Interface().(ProtocolBinding); ok {
		n := 0
		for _, other := range list.Interface().([]ProtocolBinding)[:i] {
			if other.Protocol == b.Protocol && other.Role == b.Role {
				n++
			}
		}
		return fmt.Sprintf("[%s/%s#%d]", b.Protocol, b.Role, n)
	}
	if elem.Kind() == reflect.Struct {
		for _, name := range []string{"Name", "Address"} {
			if id := elem.FieldByName(name); id.IsValid() {
				return fmt.Sprintf("[%s=%s]", name, id.String())
			}
		}
	}
	return fmt.Sprintf("[%d]", i)
}
