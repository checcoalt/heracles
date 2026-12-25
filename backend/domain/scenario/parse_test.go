package scenario

import "heracles/backend/schema"

// Parse decodes and validates a descriptor whose nodes name no type; unknown
// fields are refused.
func Parse(data []byte) (*schema.Scenario, error) {
	d, err := DecodeDescriptor(data, nil)
	if err != nil {
		return nil, err
	}
	return d.Scenario()
}
