package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// canonicalKey is a value of the canonical config.toml that every
// configuration is expected to have: a key in a plain table, never a table
// itself nor anything inside an array of tables.
type canonicalKey struct {
	// table is the enclosing table's dotted path.
	table string
	// key is the key's name within table.
	key string
}

// String names the key as "table.key".
func (k canonicalKey) String() string { return k.table + "." + k.key }

// tablePath is the enclosing table as the TOML metadata addresses it.
func (k canonicalKey) tablePath() []string { return strings.Split(k.table, ".") }

// path is the key as the TOML metadata addresses it.
func (k canonicalKey) path() []string { return append(k.tablePath(), k.key) }

// errConfigChanged reports that the configuration changed on disk between
// a migration's read and its replacement; nothing was written.
var errConfigChanged = errors.New("the configuration changed while it was being migrated")

// Migration is what Migrate did to one configuration.
type Migration struct {
	// Path is the configuration migrated.
	Path string
	// Added lists the keys written, each as "table.key = value"; empty when
	// the configuration already had every key.
	Added []string
	// Replaced lists the lines rewritten, each as "table.key = value": a
	// retired key renamed, or an old default replaced.
	Replaced []string
	// Backup is the copy of the original kept next to it; empty when nothing
	// was written.
	Backup string
}

// Applied reports whether Migrate changed the file.
func (m Migration) Applied() bool { return len(m.Added) > 0 || len(m.Replaced) > 0 }

// MissingKeys returns, as "table.key", the keys of the canonical config.toml
// at canonical that the TOML document in data lacks, whatever the values of
// those it has.
func MissingKeys(data []byte, canonical string) ([]string, error) {
	keys, _, err := canonicalKeys(canonical, nil)
	if err != nil {
		return nil, err
	}
	missing, _, err := missingKeys(data, keys)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(missing))
	for _, k := range missing {
		names = append(names, k.String())
	}
	return names, nil
}

// missingKeys returns which of keys the document in data lacks, in order,
// and the document's metadata.
func missingKeys(data []byte, keys []canonicalKey) ([]canonicalKey, toml.MetaData, error) {
	var raw map[string]any
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, md, fmt.Errorf("parse config: %w", err)
	}
	var missing []canonicalKey
	for _, k := range keys {
		if !md.IsDefined(k.path()...) {
			missing = append(missing, k)
		}
	}
	return missing, md, nil
}

// Migrate adds to the configuration at path the keys of the canonical
// config.toml at canonical it lacks, with the canonical values, renames
// retired keys and replaces known old defaults, leaving every other line as
// it is. A configuration that needs nothing is not written. Otherwise the
// candidate must validate, a verified backup is kept next to the file, and
// the file is replaced atomically unless it changed meanwhile. The whole
// step holds the sidecar lock: a concurrent writer gets errConfigBusy.
func Migrate(path, canonical string) (Migration, error) {
	lock, err := lockConfig(path)
	if err != nil {
		return Migration{}, err
	}
	defer func() { _ = lock.file.Close() }()
	migration, err := migrateLocked(lock.path, canonical, nil)
	migration.Path = path
	return migration, err
}

// migrateLocked migrates the configuration at path while the caller holds
// its lock. values maps each key's canonical value to the one to add; nil
// keeps the canonical values.
func migrateLocked(path, canonical string, values func(canonicalKey, any) any) (Migration, error) {
	// #nosec G304 -- path is the backend's own config.toml, named by the operator.
	orig, err := os.ReadFile(path)
	if err != nil {
		return Migration{}, fmt.Errorf("read config %q: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return Migration{}, fmt.Errorf("stat config %q: %w", path, err)
	}
	keys, lines, err := canonicalKeys(canonical, values)
	if err != nil {
		return Migration{}, err
	}
	candidate, added, replaced, err := migratedText(orig, canonical, keys, lines)
	if err != nil {
		return Migration{}, fmt.Errorf("config %q: %w", path, err)
	}
	if len(added) == 0 && len(replaced) == 0 {
		return Migration{Path: path}, nil
	}
	if err := checkMigrated(candidate, keys); err != nil {
		changed := strings.Join(append(append([]string(nil), added...), replaced...), ", ")
		return Migration{}, fmt.Errorf("config %q: setting %s from %q: %w; nothing was changed", path, changed, canonical, err)
	}
	backup, err := writeBackup(path, orig, info.Mode().Perm())
	if err != nil {
		return Migration{}, fmt.Errorf("config %q: keep a backup before migrating: %w", path, err)
	}
	if err := replaceFile(path, orig, candidate, info.Mode().Perm()); err != nil {
		// Nothing was applied, so the backup would only mislead
		// #nosec G703 -- backup is the file writeBackup just created next to path.
		_ = os.Remove(backup)
		return Migration{}, fmt.Errorf("config %q: %w", path, err)
	}
	return Migration{Path: path, Added: added, Replaced: replaced, Backup: backup}, nil
}

// migratedText returns orig with its retired keys renamed, its old defaults
// replaced and its missing keys inserted, with the lines added and those
// replaced as "table.key = value".
func migratedText(orig []byte, canonical string, keys []canonicalKey, lines map[canonicalKey]string) (text []byte, added, replaced []string, err error) {
	// Renamed keys keep their value, so they are not added from canonical
	current, replaced := renameRetiredKeys(orig)
	missing, md, err := missingKeys(current, keys)
	if err != nil {
		return nil, nil, nil, err
	}
	// Each adoption replaces one kind of old default on its own line
	text = current
	for _, adopt := range []func([]byte) ([]byte, []string, error){
		func(b []byte) ([]byte, []string, error) { return adoptDefaultApp(b, lines) },
		func(b []byte) ([]byte, []string, error) { return adoptBuiltOpenPLC(b, lines) },
		func(b []byte) ([]byte, []string, error) { return adoptHomeDirs(b, canonical, keys, lines) },
	} {
		var rewritten []string
		if text, rewritten, err = adopt(text); err != nil {
			return nil, nil, nil, err
		}
		replaced = append(replaced, rewritten...)
	}
	if text, err = insertKeys(text, md, missing, lines); err != nil {
		return nil, nil, nil, err
	}
	for _, k := range missing {
		added = append(added, k.table+"."+lines[k])
	}
	return text, added, replaced, nil
}

// checkMigrated refuses a migrated document that is not a valid
// configuration or still lacks one of keys.
func checkMigrated(candidate []byte, keys []canonicalKey) error {
	if _, err := Parse(candidate); err != nil {
		return fmt.Errorf("the result is not a valid configuration (%w); correct the setting named in the file, then start again", err)
	}
	still, _, err := missingKeys(candidate, keys)
	if err != nil {
		return fmt.Errorf("reread the migrated document: %w", err)
	}
	if len(still) != 0 {
		return fmt.Errorf("the migrated document still lacks %v", still)
	}
	return nil
}

// defaultAppKeys are the [github] keys a configuration that names no GitHub
// App takes from the framework: the client ID of the App published with
// Heracles and whether the integration is enabled.
var defaultAppKeys = []canonicalKey{{table: "github", key: "client_id"}, {table: "github", key: "enabled"}}

// adoptDefaultApp replaces the lines of defaultAppKeys in data with the
// canonical ones when data sets github.client_id empty and the canonical
// file does not, returning the new text and the lines replaced. A line not
// directly under a [github] header is left alone.
func adoptDefaultApp(data []byte, lines map[canonicalKey]string) ([]byte, []string, error) {
	var doc struct {
		GitHub struct {
			ClientID *string `toml:"client_id"`
		} `toml:"github"`
	}
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return nil, nil, fmt.Errorf("parse config: %w", err)
	}
	id := defaultAppKeys[0]
	framework, ok := lines[id]
	if doc.GitHub.ClientID == nil || *doc.GitHub.ClientID != "" || !ok || framework == id.key+` = ""` {
		return data, nil, nil
	}
	text := strings.SplitAfter(string(data), "\n")
	var replaced []string
	for _, k := range defaultAppKeys {
		if line, ok := lines[k]; ok && replaceKeyLine(text, k, line) {
			replaced = append(replaced, k.table+"."+line)
		}
	}
	return []byte(strings.Join(text, "")), replaced, nil
}

// replaceKeyLine replaces, in the document lines text, the line setting k
// under its table's header with line, keeping the line ending, and reports
// whether there was one.
func replaceKeyLine(text []string, k canonicalKey, line string) bool {
	start, end := tableRange(text, k.table)
	if start < 0 {
		return false
	}
	set := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(k.key) + `\s*=`)
	for i := start + 1; i < end; i++ {
		if set.MatchString(text[i]) {
			text[i] = line + text[i][len(strings.TrimRight(text[i], "\r\n")):]
			return true
		}
	}
	return false
}

// keyRename is a millisecond key a later version replaced by a duration.
type keyRename struct{ table, from, to string }

// retiredKeys are the renamed keys a migration carries over with their value.
var retiredKeys = []keyRename{
	{table: "hardware", from: "handshake_timeout_ms", to: "handshake_timeout"},
	{table: "logging", from: "io_snapshot_interval_ms", to: "io_snapshot_interval"},
	{table: "can", from: "restart_ms", to: "restart"},
}

// renameRetiredKeys rewrites each retired key's line under its table as the
// new key with the same value, `x_ms = 5000` becoming `x = "5000ms"`, unless
// the table already sets the new key, and returns the new lines as
// "table.key = value". A document that is not TOML is returned as it is.
func renameRetiredKeys(data []byte) ([]byte, []string) {
	var raw map[string]any
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return data, nil
	}
	text := strings.SplitAfter(string(data), "\n")
	var renamed []string
	for _, r := range retiredKeys {
		start, end := tableRange(text, r.table)
		if start < 0 || md.IsDefined(append(strings.Split(r.table, "."), r.to)...) {
			continue
		}
		set := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(r.from) + `\s*=\s*(\d+)\s*(#.*)?$`)
		for i := start + 1; i < end; i++ {
			line := strings.TrimRight(text[i], "\r\n")
			if m := set.FindStringSubmatch(line); m != nil {
				next := fmt.Sprintf("%s = %q", r.to, m[1]+"ms")
				text[i] = next + text[i][len(line):]
				renamed = append(renamed, r.table+"."+next)
				break
			}
		}
	}
	return []byte(strings.Join(text, "")), renamed
}

// openplcImageKey is the key naming the image every openplc node runs.
var openplcImageKey = canonicalKey{table: "deployment", key: "openplc_image"}

// upstreamOpenPLCImage is the upstream OpenPLC runtime image repository, an
// old default of deployment.openplc_image.
const upstreamOpenPLCImage = "ghcr.io/autonomy-logic/openplc-runtime"

// adoptBuiltOpenPLC replaces data's deployment.openplc_image line with the
// canonical one when data names the upstream OpenPLC image and the canonical
// file does not, returning the new text and the line replaced.
func adoptBuiltOpenPLC(data []byte, lines map[canonicalKey]string) ([]byte, []string, error) {
	var doc struct {
		Deployment struct {
			OpenPLCImage *string `toml:"openplc_image"`
		} `toml:"deployment"`
	}
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return nil, nil, fmt.Errorf("parse config: %w", err)
	}
	framework, ok := lines[openplcImageKey]
	if doc.Deployment.OpenPLCImage == nil || !ok ||
		!strings.HasPrefix(*doc.Deployment.OpenPLCImage, upstreamOpenPLCImage) ||
		strings.Contains(framework, upstreamOpenPLCImage) {
		return data, nil, nil
	}
	text := strings.SplitAfter(string(data), "\n")
	if !replaceKeyLine(text, openplcImageKey, framework) {
		return data, nil, nil
	}
	return []byte(strings.Join(text, "")), []string{openplcImageKey.table + "." + framework}, nil
}

// adoptHomeDirs replaces each string key of data still set to the
// canonical relative value with the line a new home gets (lines), when the
// two differ, returning the new text and the lines replaced. A customized
// or absolute value is kept; with canonical lines nothing differs.
func adoptHomeDirs(data []byte, canonical string, keys []canonicalKey, lines map[canonicalKey]string) ([]byte, []string, error) {
	_, canonicalLines, err := canonicalKeys(canonical, nil)
	if err != nil {
		return nil, nil, err
	}
	var raw map[string]any
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return nil, nil, fmt.Errorf("parse config: %w", err)
	}
	text := strings.SplitAfter(string(data), "\n")
	var replaced []string
	for _, k := range keys {
		// Only a home directory still at its canonical relative text moves:
		// a new home resolves it to an absolute path, while any other key
		// may only be spelled otherwise ("60s" against "1m0s")
		home, canon := lines[k], canonicalLines[k]
		if home == canon || !absoluteLine(k, home) {
			continue
		}
		current, ok := valueAt(raw, toml.Key(k.path())).(string)
		if !ok || filepath.IsAbs(current) {
			continue
		}
		if line, err := keyLine(k, current); err != nil || line != canon {
			continue
		}
		if replaceKeyLine(text, k, home) {
			replaced = append(replaced, k.table+"."+home)
		}
	}
	return []byte(strings.Join(text, "")), replaced, nil
}

// canonicalKeys reads the canonical config.toml at canonical and returns
// its keys in document order, each with the "key = value" line setting it,
// the value passed through values when given. A key outside any table is
// refused.
func canonicalKeys(canonical string, values func(canonicalKey, any) any) ([]canonicalKey, map[canonicalKey]string, error) {
	// #nosec G304 G703 -- canonical is the framework's own versioned config.toml, named by the composition root from its working directory, never by a request.
	data, err := os.ReadFile(canonical)
	if err != nil {
		return nil, nil, fmt.Errorf("read framework config %q: %w", canonical, err)
	}
	var raw map[string]any
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, nil, fmt.Errorf("parse framework config %q: %w", canonical, err)
	}
	var keys []canonicalKey
	lines := make(map[canonicalKey]string)
	// Every plain value becomes a key and its encoded line
	for _, key := range md.Keys() {
		if !isValue(md, key) {
			continue
		}
		if len(key) < 2 {
			return nil, nil, fmt.Errorf("framework config %q has %q outside any table", canonical, key[0])
		}
		k := canonicalKey{table: strings.Join(key[:len(key)-1], "."), key: key[len(key)-1]}
		value := valueAt(raw, key)
		if values != nil {
			value = values(k, value)
		}
		line, err := keyLine(k, value)
		if err != nil {
			return nil, nil, err
		}
		keys = append(keys, k)
		lines[k] = line
	}
	return keys, lines, nil
}

// absoluteLine reports whether line, a "key = value" line of key k, sets k
// to an absolute path.
func absoluteLine(k canonicalKey, line string) bool {
	var raw map[string]any
	if _, err := toml.Decode(line, &raw); err != nil {
		return false
	}
	value, ok := raw[k.key].(string)
	return ok && filepath.IsAbs(value)
}

// keyLine is the TOML line "key = value" setting k to value.
func keyLine(k canonicalKey, value any) (string, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(map[string]any{k.key: value}); err != nil {
		return "", fmt.Errorf("encode %s: %w", k, err)
	}
	return strings.TrimRight(buf.String(), "\r\n"), nil
}

// isValue reports whether key names a value reached through plain tables
// only: not a table, not an array of tables, and not inside one.
func isValue(md toml.MetaData, key toml.Key) bool {
	for i := 1; i <= len(key); i++ {
		switch md.Type(key[:i]...) {
		case "ArrayHash":
			return false
		case "Hash":
			if i == len(key) {
				return false
			}
		}
	}
	return true
}

// valueAt returns the value key names in a document decoded into nested
// maps; key must have been reached through plain tables only.
func valueAt(raw map[string]any, key toml.Key) any {
	table := raw
	for _, part := range key[:len(key)-1] {
		table, _ = table[part].(map[string]any)
	}
	return table[key[len(key)-1]]
}

// anyHeader matches a line that opens a table or an array of tables.
var anyHeader = regexp.MustCompile(`^\s*\[`)

// blankOrComment matches a line that carries no key.
var blankOrComment = regexp.MustCompile(`^\s*(#.*)?\s*$`)

// headerOf matches the line that opens the table at the dotted path table.
func headerOf(table string) *regexp.Regexp {
	parts := strings.Split(table, ".")
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	return regexp.MustCompile(`^\s*\[\s*` + strings.Join(parts, `\s*\.\s*`) + `\s*\]\s*(#.*)?\s*$`)
}

// insertKeys returns data with the line of each of keys added at the end of
// its table's header section, or in a new table at the end of the document.
// A table defined only by its nested tables' headers gets a header of its
// own; one defined by dotted keys or inline is refused. Line endings are kept.
func insertKeys(data []byte, md toml.MetaData, keys []canonicalKey, lines map[canonicalKey]string) ([]byte, error) {
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	doc := strings.SplitAfter(string(data), "\n")
	if len(doc) > 0 && doc[len(doc)-1] == "" {
		doc = doc[:len(doc)-1]
	}
	for _, k := range keys {
		// A table without a header is appended under a new one
		start, end := tableRange(doc, k.table)
		if start < 0 {
			if md.IsDefined(k.tablePath()...) && !onlyNestedHeaders(md, doc, k.table) {
				return nil, fmt.Errorf("the [%s] table is not opened by a [%s] header, so %s cannot be added to it: add it by hand", k.table, k.table, k)
			}
			if n := len(doc); n > 0 {
				doc[n-1] = withEOL(doc[n-1], eol)
				doc = append(doc, eol)
			}
			doc = append(doc, "["+k.table+"]"+eol, lines[k]+eol)
			continue
		}
		// The line goes after the table's last key
		at := start + 1
		for i := end - 1; i > start; i-- {
			if !blankOrComment.MatchString(doc[i]) {
				at = i + 1
				break
			}
		}
		doc[at-1] = withEOL(doc[at-1], eol)
		doc = append(doc[:at], append([]string{lines[k] + eol}, doc[at:]...)...)
	}
	return []byte(strings.Join(doc, "")), nil
}

// onlyNestedHeaders reports whether every key md defines under table sits
// in a nested table opened by a header in doc, so that table itself was
// never defined and may get a header of its own.
func onlyNestedHeaders(md toml.MetaData, doc []string, table string) bool {
	path := strings.Split(table, ".")
	for _, key := range md.Keys() {
		if len(key) < len(path) || !slices.Equal(key[:len(path)], path) {
			continue
		}
		if len(key) == len(path) || !underNestedHeader(doc, key, len(path)) {
			return false
		}
	}
	return true
}

// underNestedHeader reports whether a prefix of key longer than depth names a
// table opened by a header in doc.
func underNestedHeader(doc []string, key toml.Key, depth int) bool {
	for n := depth + 1; n <= len(key); n++ {
		if start, _ := tableRange(doc, strings.Join(key[:n], ".")); start >= 0 {
			return true
		}
	}
	return false
}

// tableRange returns the index of doc's line opening table with a header,
// or -1, and the index of the next header or of the end of doc.
func tableRange(doc []string, table string) (start, end int) {
	header := headerOf(table)
	start = -1
	for i, line := range doc {
		if header.MatchString(line) {
			start = i
			break
		}
	}
	if start < 0 {
		return -1, len(doc)
	}
	end = len(doc)
	for i := start + 1; i < len(doc); i++ {
		if anyHeader.MatchString(doc[i]) {
			end = i
			break
		}
	}
	return start, end
}

// withEOL returns line ending with eol.
func withEOL(line, eol string) string {
	if strings.HasSuffix(line, "\n") {
		return line
	}
	return line + eol
}

// backupTimeFormat names a backup by the UTC time it was taken.
const backupTimeFormat = "20060102T150405Z"

// writeBackup writes orig, the content of path, to a new file next to it,
// path.bak-<UTC time>[-n], with mode, and returns its name once read back
// equal to orig.
func writeBackup(path string, orig []byte, mode os.FileMode) (string, error) {
	// The first free name, suffixed when a backup of the same second exists
	base := path + ".bak-" + time.Now().UTC().Format(backupTimeFormat)
	name := base
	for i := 1; ; i++ {
		if _, err := os.Lstat(name); os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", fmt.Errorf("stat backup %q: %w", name, err)
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	if err := writeAtomic(name, orig, mode); err != nil {
		return "", err
	}
	// #nosec G304 -- name is the backup this function just wrote.
	back, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(back, orig) {
		_ = os.Remove(name)
		if err == nil {
			err = errors.New("the copy read back differs from the original")
		}
		return "", fmt.Errorf("verify backup %q: %w", name, err)
	}
	return name, nil
}

// replaceFile atomically replaces path, read earlier as orig, with next,
// unless path no longer holds orig (errConfigChanged).
func replaceFile(path string, orig, next []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".migrate-*")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }() // no-op once the rename succeeds
	if err := writeAndSync(tmp, next, mode); err != nil {
		return err
	}
	// #nosec G304 -- path is the file being migrated.
	current, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("re-read config: %w", err)
	}
	if !bytes.Equal(current, orig) {
		return errConfigChanged
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// writeAtomic writes data to a new file at path through a temporary file in
// the same directory, renamed into place once synced.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := writeAndSync(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename %q into place: %w", tmpPath, err)
	}
	return nil
}

// writeAndSync writes data to f with mode, syncs and closes it.
func writeAndSync(f *os.File, data []byte, mode os.FileMode) error {
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return fmt.Errorf("set mode of %q: %w", f.Name(), err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %q: %w", f.Name(), err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync %q: %w", f.Name(), err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %q: %w", f.Name(), err)
	}
	return nil
}
