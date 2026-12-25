package config

import (
	"bytes"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"

	"github.com/BurntSushi/toml"
)

// File is the config.toml of a home, which holds only what the user changed.
type File struct {
	// Path is where the file is.
	Path string
	// Defaults are the values of the keys the file lacks.
	Defaults *AppConfig
}

// fileHeader opens every file Save writes.
const fileHeader = `# The settings of this Heracles that differ from its defaults, one per key.
# docs/config-reference.md documents every key and its default. Saving a change
# in Settings writes this file anew: comments added here do not survive it.

`

// Save atomically replaces the file with the keys of cfg, a valid
// configuration, that differ from the defaults, keeping an existing file's
// mode. A symlink keeps its link, its target being replaced; a dangling one is
// refused.
func (f *File) Save(cfg *AppConfig) error {
	path, mode := f.Path, newConfigMode
	if _, err := os.Lstat(path); err == nil {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return fmt.Errorf("resolve config: %w", err)
		}
	}
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	var buf bytes.Buffer
	buf.WriteString(fileHeader)
	if err := toml.NewEncoder(&buf).Encode(changes(reflect.ValueOf(cfg).Elem(), reflect.ValueOf(f.Defaults).Elem())); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if err := writeAtomic(path, buf.Bytes(), mode); err != nil {
		return fmt.Errorf("replace config %q: %w", path, err)
	}
	return nil
}

// changes returns the keys of the struct v that differ from those of
// defaults, as nested TOML tables.
func changes(v, defaults reflect.Value) map[string]any {
	changed := map[string]any{}
	for i := range v.NumField() {
		key, value, standard := v.Type().Field(i).Tag.Get("toml"), v.Field(i), defaults.Field(i)
		if value.Kind() == reflect.Struct && value.Type() != reflect.TypeFor[netip.Addr]() {
			if table := changes(value, standard); len(table) > 0 {
				changed[key] = table
			}
			continue
		}
		// An unset list or map is the same as an empty one
		empty := (value.Kind() == reflect.Slice || value.Kind() == reflect.Map) && value.Len()+standard.Len() == 0
		if !empty && !reflect.DeepEqual(value.Interface(), standard.Interface()) {
			changed[key] = value.Interface()
		}
	}
	return changed
}
