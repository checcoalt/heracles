package scenario

import (
	"fmt"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// EncodeType renders a node as the YAML body of a node type, dropping its id,
// name and type reference (each placed node has its own) and writing only the
// fields that are set. It returns an error when marshalling fails.
func EncodeType(n schema.Node) ([]byte, error) {
	raw := nodeToRaw(n)
	raw.ID = ""
	raw.Name = ""
	raw.Type = ""
	out, err := yaml.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode node type: %w", err)
	}
	return out, nil
}
