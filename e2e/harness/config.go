package harness

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// baseConfig is what the config.toml of every test server sets: images of its own, so
// the tests never replace those of a Heracles in use here, and a GitHub App client ID
// that names no App, since no test talks to GitHub.
const baseConfig = `deployment.images.runner.image = "heracles/node-runner:e2e"
deployment.images.qemu.image = "heracles/qemu-runner:e2e"
deployment.images.network.image = "heracles/network:e2e"
deployment.images.openplc.image = "heracles/openplc-runner:e2e"
github.client_id = "Iv23liE2ETestClient0"
`

// writeConfig writes home/config.toml for one server: baseConfig, a free loopback port,
// the GitHub integration on or off, and the settings o adds; every other key has the
// checkout's default. It creates the storage directories that the server creates only
// with the file, and returns the listen address.
func writeConfig(home string, o options) (address string, err error) {
	for _, dir := range []string{"nodes/custom", "repositories"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o750); err != nil {
			return "", fmt.Errorf("create the home: %w", err)
		}
	}
	port, err := freePort()
	if err != nil {
		return "", fmt.Errorf("allocate port: %w", err)
	}
	address = "127.0.0.1:" + strconv.Itoa(port)
	text := fmt.Sprintf("%sapi.address = %q\ngithub.enabled = %t\n%s\n", baseConfig, address, o.github, strings.Join(o.settings, "\n"))
	return address, os.WriteFile(filepath.Join(home, "config.toml"), []byte(text), 0o600) // #nosec G703 -- home is this harness's own temp dir.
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

// ConfigPath is the config.toml of the server's home.
func (s *Server) ConfigPath() string {
	return filepath.Join(s.home, "config.toml")
}
