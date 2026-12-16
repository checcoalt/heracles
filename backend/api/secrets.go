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

// redactSecrets returns a copy of v, read from the scenario sources, with
// every authored secret replaced by schema.RedactedSecret, protocol binding
// credentials included: secrets are write-only on the wire. It fails, and
// returns nothing, when the protocol library cannot be read.
func redactSecrets[T any](ctx context.Context, protocols protocolLister, v T) (T, error) {
	var zero T
	types, err := protocols.ListProtocolTypes(ctx)
	if err != nil {
		return zero, fmt.Errorf("read protocol types to redact secrets: %w", err)
	}
	out, err := schema.RedactSecrets(v, schema.SecretConfigKeysOf(types))
	if err != nil {
		return zero, err
	}
	return out, nil
}
