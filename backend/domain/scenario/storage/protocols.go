package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// ReadProtocols reads the protocol library under dir
// (paths.protocol_types_dir): the descriptor <id>.yaml of every protocol a
// binding may name, sorted by id. A missing or invalid one is an error.
func ReadProtocols(ctx context.Context, dir string) ([]schema.ProtocolType, error) {
	logging.Trace(ctx, nil, "read protocol library", "dir", dir)
	ids := scenario.ProtocolIDs()
	protocols := make([]schema.ProtocolType, len(ids))
	for i, id := range ids {
		// #nosec G304 -- dir is backend config and id one of the known protocols.
		data, err := os.ReadFile(filepath.Join(dir, id+".yaml"))
		if err == nil {
			protocols[i], err = scenario.DecodeProtocolType(data, id)
		}
		if err != nil {
			return nil, fmt.Errorf("protocol library (paths.protocol_types_dir): %w", err)
		}
	}
	return protocols, nil
}
