package harness

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// testClientID is the GitHub App client ID of a test server: no test talks
// to GitHub, so a placeholder serves every path.
const testClientID = "Iv23liE2ETestClient0"

// writeConfig writes home/config.toml for one server: the checkout's own
// config.toml with the storage directories under home, the listener on a
// free loopback port, the GitHub integration on or off, and the overrides o
// asks for; every other key keeps its shipped value. It creates the storage
// directories and returns the file's path and the listen address.
func writeConfig(root, home string, o options) (path, address string, err error) {
	data, err := os.ReadFile(filepath.Join(root, "config.toml")) // #nosec G304 -- root is this checkout's own path.
	if err != nil {
		return "", "", fmt.Errorf("read template config.toml: %w", err)
	}
	for _, dir := range storageDirs(home) {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return "", "", fmt.Errorf("create %s: %w", dir, err)
		}
	}
	port, err := freePort()
	if err != nil {
		return "", "", fmt.Errorf("allocate port: %w", err)
	}
	address = "127.0.0.1:" + strconv.Itoa(port)
	text, err := patchConfig(string(data), home, address, o)
	if err != nil {
		return "", "", err
	}
	path = filepath.Join(home, "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil { // #nosec G703 -- home is this harness's own temp dir.
		return "", "", fmt.Errorf("write %s: %w", path, err)
	}
	return path, address, nil
}

// storageDirs are the directories under home a server stores into.
func storageDirs(home string) []string {
	return []string{
		filepath.Join(home, "scenarios"),
		filepath.Join(home, "nodes", "custom"),
		filepath.Join(home, "vm"),
		filepath.Join(home, "repositories"),
		filepath.Join(home, "recovery"),
	}
}

// patchConfig returns template with the keys of a test server set: storage
// under home, the listener on address, GitHub on only when o asks for it,
// the tutorial catalog and the editing timings when o names them, then o's
// own text edit. A key
// the template lacks is an error, so a renamed key fails the harness.
func patchConfig(template, home, address string, o options) (string, error) {
	values := [][2]string{
		{"scenarios_dir", filepath.Join(home, "scenarios")},
		{"custom_node_types_dir", filepath.Join(home, "nodes", "custom")},
		{"vm_dir", filepath.Join(home, "vm")},
		{"upload_dir", filepath.Join(home, "uploads")},
		{"recovery_dir", filepath.Join(home, "recovery")},
		{"work_dir", filepath.Join(home, "wireless")},
		{"address", address},
	}
	if o.tutorials != "" {
		values = append(values, [2]string{"tutorials_dir", o.tutorials})
	}
	if o.editing != nil {
		values = append(values,
			[2]string{"unreachable_after", o.editing.unreachableAfter},
			[2]string{"editing_heartbeat", o.editing.heartbeat})
	}
	text := template
	var err error
	for _, kv := range values {
		if text, err = replaceTOMLValue(text, kv[0], kv[1]); err != nil {
			return "", err
		}
	}
	if text, err = replaceTOMLArray(text, "local_repository_roots", []string{filepath.Join(home, "repositories")}); err != nil {
		return "", err
	}
	// GitHub is off unless the test is about it, whatever the template says
	if o.github {
		text, err = enableGitHub(text, testClientID, "http://"+address)
	} else {
		text, err = setGitHubEnabled(text, false)
	}
	if err != nil {
		return "", err
	}
	if o.editConfig != nil {
		text = o.editConfig(text)
	}
	return text, nil
}

// enableGitHub turns the [github] section on with clientID, allows only
// origin, and turns CORS off, as the personal local installation requires.
func enableGitHub(text, clientID, origin string) (string, error) {
	out, err := setGitHubEnabled(text, true)
	if err != nil {
		return "", err
	}
	if out, err = replaceTOMLValue(out, "client_id", clientID); err != nil {
		return "", err
	}
	if out, err = replaceTOMLArray(out, "allowed_origins", []string{origin}); err != nil {
		return "", err
	}
	return replaceTOMLValue(out, "cors_origin", "")
}

// setGitHubEnabled sets the enabled key that opens the [github] section;
// it fails when the section is absent or does not open with that key.
func setGitHubEnabled(text string, enabled bool) (string, error) {
	section := lineValue(text, "[github]\n")
	if section < 0 {
		return "", errors.New("no [github] section in template config.toml")
	}
	head, tail := text[:section], text[section:]
	for _, old := range []string{"enabled = true\n", "enabled = false\n"} {
		if strings.HasPrefix(tail, old) {
			return head + "enabled = " + strconv.FormatBool(enabled) + "\n" + tail[len(old):], nil
		}
	}
	return "", errors.New("[github] does not open with its enabled key in template config.toml")
}

// replaceTOMLValue replaces the value of the first line `key = "..."` of
// text; it fails when no line sets key.
func replaceTOMLValue(text, key, value string) (string, error) {
	start := lineValue(text, key+` = "`)
	if start < 0 {
		return "", fmt.Errorf("key %q not found in template config.toml", key)
	}
	end := strings.IndexByte(text[start:], '"')
	if end < 0 {
		return "", fmt.Errorf("malformed value for key %q in template config.toml", key)
	}
	return text[:start] + value + text[start+end:], nil
}

// replaceTOMLArray replaces the value of the first line `key = [...]` of
// text with a one-line array of quoted strings; it fails when no line sets
// key.
func replaceTOMLArray(text, key string, values []string) (string, error) {
	start := lineValue(text, key+" = [")
	if start < 0 {
		return "", fmt.Errorf("key %q not found in template config.toml", key)
	}
	end := strings.IndexByte(text[start:], ']')
	if end < 0 {
		return "", fmt.Errorf("malformed value for key %q in template config.toml", key)
	}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	return text[:start] + strings.Join(quoted, ", ") + text[start+end:], nil
}

// lineValue returns the offset just past the first occurrence of prefix
// that opens a line of text, or -1: a key never matches inside another key
// (address inside published_port_address).
func lineValue(text, prefix string) int {
	for from := 0; ; {
		i := strings.Index(text[from:], prefix)
		if i < 0 {
			return -1
		}
		i += from
		if i == 0 || text[i-1] == '\n' {
			return i + len(prefix)
		}
		from = i + 1
	}
}

// freePort returns a TCP port free on 127.0.0.1 now, by binding and
// releasing it; another process may take it before the server binds it.
func freePort() (int, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// RepositoriesDir is the one root a test places a local source repository
// under for the server to import from.
func (s *Server) RepositoriesDir() string {
	return filepath.Join(s.home, "repositories")
}

// RecoveryDir is where the server writes the recovery archives of removed
// scenarios.
func (s *Server) RecoveryDir() string {
	return filepath.Join(s.home, "recovery")
}

// ConfigPath is the config.toml the server was started with.
func (s *Server) ConfigPath() string {
	return filepath.Join(s.home, "config.toml")
}
