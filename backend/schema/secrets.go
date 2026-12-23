package schema

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// RedactedSecret stands, in a scenario's source, for a secret value kept out
// of it; one read back as the placeholder is not held by this host.
const RedactedSecret = "[REDACTED]"

// Secret field tags: a `secret:"value"` string is replaced whole, each
// `KEY=VALUE` entry of a `secret:"env"` list whose key SecretEnvName accepts
// keeps its key, and a
// `secret:"config"` binding config hides the values of the keys its
// protocol marks secret.
const (
	secretTag    = "secret"
	secretValue  = "value"
	secretEnv    = "env"
	secretConfig = "config"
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

// identityFields name a list entry in its list, in order of preference.
var identityFields = []string{"Name", "Address", "ID"}

// bindingFields identify a protocol binding, with its occurrence among the
// bindings of the same protocol and role.
var bindingFields = []string{"Protocol", "Role"}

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
