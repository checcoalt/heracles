package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"heracles/backend/schema"
)

// modelKeysRel is the legacy store of the actor model-provider keys kept
// out of the source; the secret store supersedes it, and the first save
// removes it.
const modelKeysRel = localRel + "/model-keys.json"

// modelKeys maps a node name to its providers' names and their API keys.
type modelKeys map[string]map[string]string

// fill puts each stored key on the non-exported provider it belongs to, and
// returns how many it put.
func (k modelKeys) fill(nodes []schema.Node) int {
	filled := 0
	for i := range nodes {
		for j := range nodes[i].ModelProviders {
			p := &nodes[i].ModelProviders[j]
			if key, ok := k[nodes[i].Name][p.Name]; ok && !p.ExportKey {
				p.APIKey = key
				filled++
			}
		}
	}
	return filled
}

// readModelKeys reads the legacy keys stored for the scenario rooted at
// dir; a scenario without the legacy store has none.
func readModelKeys(dir string) (modelKeys, error) {
	// #nosec G304 -- dir is a validated scenario directory.
	data, err := os.ReadFile(filepath.Join(dir, modelKeysRel))
	if errors.Is(err, fs.ErrNotExist) {
		return modelKeys{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", modelKeysRel, err)
	}
	keys := modelKeys{}
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, fmt.Errorf("decode %s: %w", modelKeysRel, err)
	}
	return keys, nil
}
