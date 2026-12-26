package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestWriteConfig checks the file of a home sets the address returned, the GitHub
// integration as asked and the settings of the options, and that the storage a test
// writes into is there.
func TestWriteConfig(t *testing.T) {
	home := t.TempDir()
	var o options
	WithTutorials("e2e/x")(&o)
	Setting("signal.max_connections = 3")(&o)
	address, err := writeConfig(home, o)
	if err != nil {
		t.Fatalf("writeConfig: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "config.toml")) // #nosec G304 -- the file writeConfig just wrote.
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`api.address = "` + address + `"`, "github.enabled = false", `paths.tutorials_dir = "e2e/x"`, "signal.max_connections = 3"} {
		if !strings.Contains(string(data), "\n"+want+"\n") {
			t.Errorf("config.toml lacks %s:\n%s", want, data)
		}
	}
	for _, dir := range []string{"nodes/custom", "repositories"} {
		if info, err := os.Stat(filepath.Join(home, dir)); err != nil || !info.IsDir() {
			t.Errorf("storage directory %s: %v", dir, err)
		}
	}
}

// TestBaseConfigNamesEveryImage checks each image of the checkout's config.toml has one
// of its own in baseConfig, so no test replaces the image of a Heracles in use here.
func TestBaseConfigNamesEveryImage(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(RepoRoot(t), "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	tables := regexp.MustCompile(`(?m)^\[(deployment\.images\.\w+)\]$`).FindAllStringSubmatch(string(data), -1)
	if len(tables) == 0 {
		t.Fatal("config.toml has no [deployment.images.<image>] table")
	}
	for _, table := range tables {
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(table[1]) + `\.image = ".+:e2e"$`).MatchString(baseConfig) {
			t.Errorf("baseConfig sets no e2e image for [%s]", table[1])
		}
	}
}

// TestWriteConfigFailures checks a home that cannot hold the storage directories, and a
// config.toml that cannot be written, fail writeConfig.
func TestWriteConfigFailures(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	blocked := t.TempDir()
	if err := os.Mkdir(filepath.Join(blocked, "config.toml"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{file, blocked} {
		if _, err := writeConfig(home, options{}); err == nil {
			t.Errorf("writeConfig(%s) = nil error, want one", home)
		}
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
