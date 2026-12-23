package management

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/schema"
)

// ListNodeTypes returns every node type in the shared library, resolved the
// way scenarioID's own nodes resolve them when scenarioID is set.
func (o *Library) ListNodeTypes(ctx context.Context, scenarioID string) ([]schema.NodeType, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return o.repo().ListTypes(ctx, scenarioID)
}

// CreateNodeType renders node as the YAML of the new custom type id; the
// write is serialized with every scenario operation, which resolves types.
func (o *Library) CreateNodeType(ctx context.Context, id string, node schema.Node) error {
	err := o.sources.UpdateCatalog(ctx, func() error {
		body, err := scenario.EncodeType(node)
		if err != nil {
			return err
		}
		return o.repo().CreateType(ctx, id, body)
	})
	if errors.Is(err, storage.ErrTypeExists) {
		return fmt.Errorf("node type %q: %w", id, ErrNodeTypeExists)
	}
	return err
}

// UpdateNodeType replaces custom type id with node at expectedRevision and
// returns the revision it wrote.
func (o *Library) UpdateNodeType(ctx context.Context, id, expectedRevision string, node schema.Node) (string, error) {
	var rev string
	err := o.sources.UpdateCatalog(ctx, func() error {
		body, err := scenario.EncodeType(node)
		if err != nil {
			return err
		}
		rev, err = o.repo().UpdateType(ctx, id, expectedRevision, body)
		return err
	})
	return rev, nodeTypeNotFoundError(id, err)
}

// RenderNodeType returns the YAML a CreateNodeType or UpdateNodeType of id
// and node would store, refusing what they refuse as invalid, and writes
// nothing.
func (o *Library) RenderNodeType(ctx context.Context, id string, node schema.Node) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	body, err := scenario.EncodeType(node)
	if err != nil {
		return "", err
	}
	return string(body), scenario.ValidateTypeBody(id, body)
}

// DeleteNodeType removes custom type id at expectedRevision. Scenarios that
// still reference it fail their next load with an unknown-type error.
func (o *Library) DeleteNodeType(ctx context.Context, id, expectedRevision string) error {
	err := o.sources.UpdateCatalog(ctx, func() error { return o.repo().DeleteType(ctx, id, expectedRevision) })
	return nodeTypeNotFoundError(id, err)
}

// nodeTypeNotFoundError maps storage.ErrTypeNotFound to ErrNodeTypeNotFound.
func nodeTypeNotFoundError(id string, err error) error {
	if errors.Is(err, storage.ErrTypeNotFound) {
		return fmt.Errorf("node type %q: %w", id, ErrNodeTypeNotFound)
	}
	return err
}
