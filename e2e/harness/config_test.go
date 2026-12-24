package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// template is a config.toml shaped like the checkout's: every key the
// harness sets, plus keys a naive substring match would confuse with them.
const template = `[paths]
scenarios_dir = "scenarios"
custom_node_types_dir = "nodes/custom"
vm_dir = "vm"
tutorials_dir = "tutorials"

[api]
address = "127.0.0.1:8080"
cors_origin = "*"
allowed_origins = ["http://localhost:8080"]

[deployment]
published_port_address = "127.0.0.1"

[wireless]
work_dir = "var/wireless"

[management]
upload_dir = "var/uploads"

[vcs]
local_repository_roots = ["repositories"]

[github]
enabled = true
client_id = "Iv23liRealAppId"

[editing]
unreachable_after = "60s"

[observer.model_proxy]
enabled = true
`

// TestPatchConfigSetsTheTestKeys checks every key a test server needs is
// set, the keys that merely contain one of their names are untouched, and
// GitHub follows the option whatever the template says.
func TestPatchConfigSetsTheTestKeys(t *testing.T) {
	home := "/tmp/heracles-e2e-x"
	cases := []struct {
		name    string
		opts    options
		want    []string
		notWant []string
	}{
		{
			name: "default turns GitHub off and keeps the editing policy",
			want: []string{
				`scenarios_dir = "/tmp/heracles-e2e-x/scenarios"`,
				`custom_node_types_dir = "/tmp/heracles-e2e-x/nodes/custom"`,
				`vm_dir = "/tmp/heracles-e2e-x/vm"`,
				`upload_dir = "/tmp/heracles-e2e-x/uploads"`,
				`work_dir = "/tmp/heracles-e2e-x/wireless"`,
				`local_repository_roots = ["/tmp/heracles-e2e-x/repositories"]`,
				"\naddress = \"127.0.0.1:41000\"",
				`published_port_address = "127.0.0.1"`,
				"[github]\nenabled = false\nclient_id = \"Iv23liRealAppId\"",
				"[observer.model_proxy]\nenabled = true",
				`tutorials_dir = "tutorials"`,
				`unreachable_after = "60s"`,
				`cors_origin = "*"`,
			},
		},
		{
			name: "WithGitHub enables it for the server's own origin only",
			opts: options{github: true},
			want: []string{
				"[github]\nenabled = true\nclient_id = \"" + testClientID + "\"",
				`allowed_origins = ["http://127.0.0.1:41000"]`,
				`cors_origin = ""`,
			},
			notWant: []string{"Iv23liRealAppId"},
		},
		{
			name: "WithUnreachableAfter sets the silence",
			opts: options{values: [][2]string{{"unreachable_after", "16s"}}},
			want: []string{`unreachable_after = "16s"`},
		},
		{
			name: "WithTutorials points the catalog at a directory of the checkout",
			opts: options{values: [][2]string{{"tutorials_dir", "e2e/testdata/tutorials"}}},
			want: []string{`tutorials_dir = "e2e/testdata/tutorials"`},
		},
		{
			name:    "FromHome's edit runs last",
			opts:    options{editConfig: func(text string) string { return strings.ReplaceAll(text, "[editing]\n", "") }},
			want:    []string{`vm_dir = "/tmp/heracles-e2e-x/vm"`},
			notWant: []string{"[editing]"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := patchConfig(template, home, "127.0.0.1:41000", c.opts)
			if err != nil {
				t.Fatalf("patchConfig: %v", err)
			}
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("patched config lacks %q:\n%s", w, got)
				}
			}
			for _, w := range c.notWant {
				if strings.Contains(got, w) {
					t.Errorf("patched config still holds %q:\n%s", w, got)
				}
			}
		})
	}
}

// TestPatchConfigRefusesAMissingKey checks a template without a key the
// harness sets, or with a malformed one, fails rather than starting a server
// on a config nobody patched.
func TestPatchConfigRefusesAMissingKey(t *testing.T) {
	cases := []struct {
		name, text, want string
		opts             options
	}{
		{"value key absent", strings.Replace(template, "vm_dir = \"vm\"\n", "", 1), `"vm_dir" not found`, options{}},
		{"key only inside another key", strings.Replace(template, "address = \"127.0.0.1:8080\"\n", "", 1), `"address" not found`, options{}},
		{"array key absent", strings.Replace(template, "local_repository_roots = [\"repositories\"]\n", "", 1), `"local_repository_roots" not found`, options{}},
		{"no github section", strings.Replace(template, "[github]\n", "", 1), "no [github] section", options{}},
		{"github without enabled first", strings.Replace(template, "[github]\nenabled = true\n", "[github]\n", 1), "does not open with its enabled key", options{}},
		{"github enabled without a github section", strings.Replace(template, "[github]\n", "", 1), "no [github] section", options{github: true}},
		{"github enabled without client_id", strings.Replace(template, "client_id = \"Iv23liRealAppId\"\n", "", 1), `"client_id" not found`, options{github: true}},
		{"github enabled without allowed_origins", strings.Replace(template, "allowed_origins = [\"http://localhost:8080\"]\n", "", 1), `"allowed_origins" not found`, options{github: true}},
		{"github enabled without cors_origin", strings.Replace(template, "cors_origin = \"*\"\n", "", 1), `"cors_origin" not found`, options{github: true}},
		{"tutorials key absent", strings.Replace(template, "tutorials_dir = \"tutorials\"\n", "", 1), `"tutorials_dir" not found`, options{values: [][2]string{{"tutorials_dir", "e2e/testdata/tutorials"}}}},
		{"editing key absent", strings.Replace(template, "unreachable_after = \"60s\"\n", "", 1), `"unreachable_after" not found`, options{values: [][2]string{{"unreachable_after", "16s"}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := patchConfig(c.text, "/h", "127.0.0.1:1", c.opts)
			if err == nil {
				t.Fatal("patchConfig succeeded, want an error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("patchConfig error = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

// TestReplaceTOMLValueMalformed checks a value with no closing quote is an
// error, not a silent cut of the rest of the file.
func TestReplaceTOMLValueMalformed(t *testing.T) {
	if _, err := replaceTOMLValue("key = \"open\n", "key", "v"); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Errorf("replaceTOMLValue(unterminated) = %v, want a malformed-value error", err)
	}
	if _, err := replaceTOMLArray("key = [\"open\"\n", "key", nil); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Errorf("replaceTOMLArray(unterminated) = %v, want a malformed-value error", err)
	}
}

// TestLineValueMatchesOnlyALineStart checks a prefix inside another key is
// skipped and the first line-opening occurrence wins.
func TestLineValueMatchesOnlyALineStart(t *testing.T) {
	cases := []struct {
		name, text string
		want       int
	}{
		{"at the start of the text", `address = "a"`, len(`address = "`)},
		{"after a longer key", "published_address = \"p\"\naddress = \"a\"", len("published_address = \"p\"\naddress = \"")},
		{"only inside another key", `published_address = "p"`, -1},
		{"absent", "other = 1", -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := lineValue(c.text, `address = "`); got != c.want {
				t.Errorf("lineValue = %d, want %d", got, c.want)
			}
		})
	}
}

// TestWriteConfigPatchesTheCheckoutTemplate checks the checkout's real
// config.toml still carries every key the harness sets, so a renamed key
// fails here and not on a root-only e2e run, and that the storage
// directories exist under home and the address is the one written.
func TestWriteConfigPatchesTheCheckoutTemplate(t *testing.T) {
	home := t.TempDir()
	path, address, err := writeConfig(RepoRoot(t), home, options{github: true, values: [][2]string{{"unreachable_after", "16s"}}})
	if err != nil {
		t.Fatalf("writeConfig: %v", err)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the file writeConfig just wrote.
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(home, "config.toml") || !strings.Contains(string(data), "\naddress = \""+address+"\"") {
		t.Errorf("writeConfig = %s, %s; want home/config.toml listening on the returned address", path, address)
	}
	for _, dir := range storageDirs(home) {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Errorf("storage directory %s: %v", dir, err)
		}
	}
}

// TestWriteConfigWithoutTemplate checks a checkout without config.toml is
// reported, not mistaken for an empty configuration.
func TestWriteConfigWithoutTemplate(t *testing.T) {
	if _, _, err := writeConfig(t.TempDir(), t.TempDir(), options{}); err == nil || !strings.Contains(err.Error(), "read template config.toml") {
		t.Errorf("writeConfig without a template = %v, want a read error", err)
	}
}

// TestWriteConfigFailures checks a template missing a key, a home that
// cannot hold the storage directories and a config.toml that cannot be
// written all fail writeConfig.
func TestWriteConfigFailures(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("[paths]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := writeConfig(root, t.TempDir(), options{}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("writeConfig with an incomplete template = %v, want a missing-key error", err)
	}
	home := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := writeConfig(RepoRoot(t), home, options{}); err == nil || !strings.Contains(err.Error(), "create ") {
		t.Errorf("writeConfig with a file as home = %v, want a create error", err)
	}
	blocked := t.TempDir()
	if err := os.Mkdir(filepath.Join(blocked, "config.toml"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, _, err := writeConfig(RepoRoot(t), blocked, options{}); err == nil || !strings.Contains(err.Error(), "write ") {
		t.Errorf("writeConfig over a directory named config.toml = %v, want a write error", err)
	}
}

// TestServerPaths checks the paths a test reads the server's state from are
// the ones writeConfig configured.
func TestServerPaths(t *testing.T) {
	s := &Server{home: "/h", BaseURL: "http://127.0.0.1:9"}
	for _, c := range [][2]string{
		{s.RepositoriesDir(), "/h/repositories"},
		{s.ConfigPath(), "/h/config.toml"},
		{s.ShellURL("sc", "n1"), "ws://127.0.0.1:9/ws/scenarios/sc/nodes/n1/shell"},
		{s.DisplayURL("sc", "n1"), "ws://127.0.0.1:9/ws/scenarios/sc/nodes/n1/display"},
	} {
		if c[0] != c[1] {
			t.Errorf("path = %q, want %q", c[0], c[1])
		}
	}
}

// TestHomeID checks the id is the one the backend derives from its scenarios
// directory, so the tests find the Docker resources of their own server.
func TestHomeID(t *testing.T) {
	s := &Server{home: "/srv/heracles"}
	if got := s.HomeID(); got != "b9df9094" {
		t.Fatalf("HomeID = %q", got)
	}
}
