package api

import (
	"context"
	"fmt"

	"heracles/backend/schema"
)

// protocolLister reads the protocol library, whose descriptors name the
// binding config keys that hold credentials.
type protocolLister interface {
	ListProtocolTypes(ctx context.Context) ([]schema.ProtocolType, error)
}

// redactSecrets returns a copy of t, read from the scenario sources, with
// every authored secret replaced by schema.RedactedSecret, protocol binding
// credentials included: secrets are write-only on the wire. It fails, and
// returns nothing, when the protocol library cannot be read.
func redactSecrets(ctx context.Context, protocols protocolLister, t schema.Topology) (schema.Topology, error) {
	types, err := protocols.ListProtocolTypes(ctx)
	if err != nil {
		return schema.Topology{}, fmt.Errorf("read protocol types to redact secrets: %w", err)
	}
	return schema.RedactSecrets(t, schema.SecretConfigKeysOf(types))
}
