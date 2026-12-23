package schema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// RedactedSecret stands for a secret value in a copy shown outside the
// backend; RestoreSecrets puts the real value back.
const RedactedSecret = "[REDACTED]"

// Secret field tags: a `secret:"value"` string is replaced whole, each
// `KEY=VALUE` entry of a `secret:"env"` list whose key SecretEnvName accepts
// keeps its key, and a
// `secret:"config"` binding config hides the values of the keys its
// protocol marks secret.
const (
	secretTag      = "secret"
	secretValue    = "value"
	secretEnv      = "env"
	secretConfig   = "config"
	envRedactedTag = "=" + RedactedSecret
)

// secretEnvParts are the name parts, split on '_', '-' and '.', that mark an
// env value as a secret; secretEnvWords mark it anywhere in the name.
var (
	secretEnvParts = []string{"KEY", "KEYS", "PASS", "PSK"}
	secretEnvWords = []string{"PASSWORD", "PASSWD", "PASSPHRASE", "SECRET", "TOKEN", "CREDENTIAL", "APIKEY", "PRIVATEKEY"}
)

// SecretEnvName reports whether an env entry named name holds a secret: a
// name with a part such as KEY or PASS, or containing a word such as
// PASSWORD, SECRET or TOKEN, in any case.
func SecretEnvName(name string) bool {
	upper := strings.ToUpper(name)
	for _, word := range secretEnvWords {
		if strings.Contains(upper, word) {
			return true
		}
	}
	parts := strings.FieldsFunc(upper, func(r rune) bool { return r == '_' || r == '-' || r == '.' })
	return slices.ContainsFunc(parts, func(p string) bool { return slices.Contains(secretEnvParts, p) })
}

// SecretConfigKeys names, per protocol id, the binding config keys whose
// values are secrets.
type SecretConfigKeys map[string]map[string]bool

// SecretConfigKeysOf collects the config keys each protocol marks Secret.
func SecretConfigKeysOf(protocols []ProtocolType) SecretConfigKeys {
	keys := SecretConfigKeys{}
	for _, p := range protocols {
		for _, f := range p.Config {
			if !f.Secret {
				continue
			}
			if keys[p.ID] == nil {
				keys[p.ID] = map[string]bool{}
			}
			keys[p.ID][f.Key] = true
		}
	}
	return keys
}

// RedactSecrets returns a deep copy of v with every non-empty secret
// replaced by RedactedSecret; keys names the secrets of protocol binding
// configs. It fails when JSON cannot copy v.
func RedactSecrets[T any](v T, keys SecretConfigKeys) (T, error) {
	out, err := deepCopy(v)
	if err != nil {
		return out, fmt.Errorf("copy for redaction: %w", err)
	}
	redactor{keys}.redact(reflect.ValueOf(&out).Elem())
	return out, nil
}

// redactor walks a value, replacing its secrets; keys names the secrets of
// protocol binding configs.
type redactor struct{ keys SecretConfigKeys }

// deepCopy copies v through a JSON round trip.
func deepCopy[T any](v T) (T, error) {
	var out T
	data, err := json.Marshal(v)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(data, &out)
	return out, err
}

// redact replaces, in place, every secret reachable from v.
func (r redactor) redact(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			r.redact(v.Elem())
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			r.redact(v.Index(i))
		}
	case reflect.Map:
		// A map value is not addressable: redact a copy and store it back.
		for _, k := range v.MapKeys() {
			elem := reflect.New(v.Type().Elem()).Elem()
			elem.Set(v.MapIndex(k))
			r.redact(elem)
			v.SetMapIndex(k, elem)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() {
				r.redactField(f.Tag.Get(secretTag), v, v.Field(i))
			}
		}
	}
}

// redactField redacts one field of the struct parent by its secret tag: a
// value whole, the secret values of an env list, the secret keys of a binding
// config, and anything untagged by walking into it.
func (r redactor) redactField(tag string, parent, field reflect.Value) {
	switch tag {
	case secretValue:
		if field.String() != "" {
			field.SetString(RedactedSecret)
		}
	case secretEnv:
		for i := range field.Len() {
			entry := field.Index(i)
			if key, value, ok := strings.Cut(entry.String(), "="); ok && value != "" && SecretEnvName(key) {
				entry.SetString(key + envRedactedTag)
			}
		}
	case secretConfig:
		secret := r.keys[parent.FieldByName("Protocol").String()]
		placeholder := reflect.ValueOf(RedactedSecret).Convert(field.Type().Elem())
		for _, key := range field.MapKeys() {
			if secret[key.String()] && field.MapIndex(key).String() != "" {
				field.SetMapIndex(key, placeholder)
			}
		}
	default:
		r.redact(field)
	}
}

// RestoreSecrets replaces every RedactedSecret in next with the value the
// same secret has in current, matching list entries by id, name or address
// rather than position. A placeholder with no current value is an error, so
// the placeholder itself is never written back.
func RestoreSecrets(next *Topology, current Topology) error {
	return restore(reflect.ValueOf(next).Elem(), reflect.ValueOf(current), "topology")
}

// restore walks next alongside current (invalid when current has no
// counterpart) and restores the placeholders under next; path names the
// position in errors.
func restore(next, current reflect.Value, path string) error {
	switch next.Kind() {
	case reflect.Pointer:
		if next.IsNil() {
			return nil
		}
		// Elem of a nil current pointer is invalid: no counterpart.
		if current.IsValid() {
			current = current.Elem()
		}
		return restore(next.Elem(), current, path)
	case reflect.Slice:
		for i := range next.Len() {
			elem := next.Index(i)
			if err := restore(elem, counterpart(next, current, i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case reflect.Struct:
		for i := range next.NumField() {
			if err := restoreField(next, current, i, path); err != nil {
				return err
			}
		}
	}
	return nil
}

// restoreField restores field i of the struct next from the same field of
// current, by the field's secret tag.
func restoreField(next, current reflect.Value, i int, path string) error {
	f := next.Type().Field(i)
	if !f.IsExported() {
		return nil
	}
	var cur reflect.Value
	if current.IsValid() {
		cur = current.Field(i)
	}
	fieldPath := path + "." + f.Name
	switch f.Tag.Get(secretTag) {
	case secretValue:
		return restoreValue(next.Field(i), cur, fieldPath)
	case secretEnv:
		return restoreEnv(next.Field(i), cur, fieldPath)
	case secretConfig:
		return restoreConfig(next.Field(i), cur, fieldPath)
	default:
		return restore(next.Field(i), cur, fieldPath)
	}
}

// restoreValue puts current's value in place of a placeholder.
func restoreValue(next, current reflect.Value, path string) error {
	if next.String() != RedactedSecret {
		return nil
	}
	if !current.IsValid() || current.String() == "" {
		return fmt.Errorf("%s is %q but has no current value to keep", path, RedactedSecret)
	}
	next.SetString(current.String())
	return nil
}

// restoreEnv puts in place of each KEY=placeholder the value of the same
// occurrence of KEY in current, so a repeated key keeps each of its values.
func restoreEnv(next, current reflect.Value, path string) error {
	seen := map[string]int{}
	for i := range next.Len() {
		entry := next.Index(i)
		// Count every occurrence of the entry's key, redacted or not.
		name, _, _ := strings.Cut(entry.String(), "=")
		occurrence := seen[name]
		seen[name]++
		key, ok := strings.CutSuffix(entry.String(), envRedactedTag)
		if !ok {
			continue
		}
		value, found := envValue(current, key, occurrence)
		if !found {
			return fmt.Errorf("%s: %s is %q but has no current value to keep", path, key, RedactedSecret)
		}
		entry.SetString(key + "=" + value)
	}
	return nil
}

// restoreConfig puts in place of each placeholder value of the config next
// the value of the same key in current, whatever the key: a placeholder is
// never written back.
func restoreConfig(next, current reflect.Value, path string) error {
	for _, key := range next.MapKeys() {
		if next.MapIndex(key).String() != RedactedSecret {
			continue
		}
		var value reflect.Value
		if current.IsValid() {
			value = current.MapIndex(key)
		}
		if !value.IsValid() || value.String() == "" {
			return fmt.Errorf("%s[%q] is %q but has no current value to keep", path, key.String(), RedactedSecret)
		}
		next.SetMapIndex(key, value)
	}
	return nil
}

// envValue returns the value of the n-th (from 0) KEY=VALUE entry of env
// whose key is key.
func envValue(env reflect.Value, key string, n int) (string, bool) {
	if !env.IsValid() {
		return "", false
	}
	for i := range env.Len() {
		k, v, ok := strings.Cut(env.Index(i).String(), "=")
		if !ok || k != key {
			continue
		}
		if n == 0 {
			return v, true
		}
		n--
	}
	return "", false
}

// identityFields name a list entry in its list, in order of preference.
var identityFields = []string{"Name", "Address", "ID"}

// matchFields find an entry's saved version, in order of preference: a rename
// keeps a node's id.
var matchFields = []string{"ID", "Name", "Address"}

// bindingFields identify a protocol binding: its n-th entry with a given
// protocol and role stands for the n-th such entry of current.
var bindingFields = []string{"Protocol", "Role"}

// counterpart returns the entry of current that next[i] stands for: the one
// with the same id, name or address, the first of them next[i] has, the same
// occurrence of its protocol and role, or the one at index i when the entries
// have no identity.
func counterpart(next, current reflect.Value, i int) reflect.Value {
	if !current.IsValid() {
		return reflect.Value{}
	}
	elem := next.Index(i)
	if elem.Kind() != reflect.Struct {
		return atIndex(current, i)
	}
	for _, name := range matchFields {
		if id := elem.FieldByName(name); id.IsValid() && id.Kind() == reflect.String && id.String() != "" {
			return nthMatch(current, 0, func(e reflect.Value) bool { return e.FieldByName(name).String() == id.String() })
		}
	}
	if hasStringFields(elem, bindingFields) {
		same := func(e reflect.Value) bool { return equalFields(e, elem, bindingFields) }
		return nthMatch(current, countMatches(next, i, same), same)
	}
	return atIndex(current, i)
}

// atIndex returns list[i], or the invalid Value when list is shorter.
func atIndex(list reflect.Value, i int) reflect.Value {
	if i < list.Len() {
		return list.Index(i)
	}
	return reflect.Value{}
}

// nthMatch returns the n-th (from 0) entry of list that match accepts, or
// the invalid Value when there are fewer.
func nthMatch(list reflect.Value, n int, match func(reflect.Value) bool) reflect.Value {
	for j := range list.Len() {
		if !match(list.Index(j)) {
			continue
		}
		if n == 0 {
			return list.Index(j)
		}
		n--
	}
	return reflect.Value{}
}

// countMatches counts the entries of list before index i that match accepts.
func countMatches(list reflect.Value, i int, match func(reflect.Value) bool) int {
	n := 0
	for j := range i {
		if match(list.Index(j)) {
			n++
		}
	}
	return n
}

// hasStringFields reports whether the struct v has every named string field.
func hasStringFields(v reflect.Value, names []string) bool {
	for _, name := range names {
		if f := v.FieldByName(name); !f.IsValid() || f.Kind() != reflect.String {
			return false
		}
	}
	return true
}

// equalFields reports whether the structs a and b agree on every named field.
func equalFields(a, b reflect.Value, names []string) bool {
	for _, name := range names {
		if a.FieldByName(name).String() != b.FieldByName(name).String() {
			return false
		}
	}
	return true
}
