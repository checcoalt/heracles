package scenario

import (
	"errors"
	"fmt"

	"heracles/backend/schema"
)

// validateModelProviders turns an actor's raw provider chain into validated
// providers: each named uniquely, with a base URL that
// ModelProvider.CheckBaseURL accepts and a model.
func validateModelProviders(actor bool, raw []rawModelProvider) ([]schema.ModelProvider, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if !actor {
		return nil, errors.New("model_providers is only valid on an actor")
	}
	out := make([]schema.ModelProvider, len(raw))
	seen := make(map[string]bool, len(raw))
	for i, rp := range raw {
		if rp.Name == "" {
			return nil, fmt.Errorf("model provider %d: name is required", i)
		}
		if seen[rp.Name] {
			return nil, fmt.Errorf("model provider %q is listed twice", rp.Name)
		}
		seen[rp.Name] = true
		p := schema.ModelProvider(rp)
		if err := p.CheckBaseURL(); err != nil {
			return nil, err
		}
		if rp.Model == "" {
			return nil, fmt.Errorf("model provider %q: model is required", rp.Name)
		}
		out[i] = p
	}
	return out, nil
}
