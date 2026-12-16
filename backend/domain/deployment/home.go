package deployment

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"

	"heracles/backend/adapters/docker"
)

// homeIDLen is how many hex digits of the path digest a home id keeps: 32
// bits, so a host with a handful of homes never sees two share one.
const homeIDLen = 8

// errNoHome refuses a deploy whose manager has no home id: its sweep would
// match every home's containers.
var errNoHome = errors.New("deployment: no home id configured (ManagerConfig.Home)")

// HomeID is the id of the Heracles instance whose scenarios live under
// scenariosDir: the first 8 hex digits of the SHA-256 of the directory's
// absolute, cleaned path. Scenario ids are unique only within that
// directory, so the id tells apart the containers, networks and firewall
// tables of instances sharing a host. It is derived, never stored: the same
// home always gets the same id, also inside the container image, which
// mounts the home at its host path; a moved home, or a changed
// paths.scenarios_dir, gets a new one. A relative path whose working
// directory cannot be read is hashed as it is.
func HomeID(scenariosDir string) string {
	path := scenariosDir
	if abs, err := filepath.Abs(scenariosDir); err == nil {
		path = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return hex.EncodeToString(sum[:])[:homeIDLen]
}

// ownerLabels are the labels that tie a container or network to this
// manager's scenario of this home.
func (m *Manager) ownerLabels() map[string]string {
	return map[string]string{docker.HomeLabel: m.cfg.Home, docker.ScenarioLabel: m.scenarioID}
}

// labelsFor are the labels that tie node's container to this scenario of
// this home.
func (m *Manager) labelsFor(node string) map[string]string {
	labels := m.ownerLabels()
	labels[docker.NodeLabel] = node
	return labels
}

// resourceName is the daemon name of one of this scenario's resources,
// "heracles-<home>-<scenario>-<suffix>": the home id keeps two homes'
// same-named scenarios apart.
func (m *Manager) resourceName(suffix string) string {
	return docker.NamePrefix + "-" + m.cfg.Home + "-" + m.scenarioID + "-" + suffix
}

// networkName is the scenario's management network.
func (m *Manager) networkName() string {
	return m.resourceName("net")
}

// containerName is node's container name.
func (m *Manager) containerName(node string) string {
	return m.resourceName(node)
}
