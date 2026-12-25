package management

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/schema"
)

// ListNodeTypes returns every node type in the shared library.
func (o *Library) ListNodeTypes(ctx context.Context) ([]schema.NodeType, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return o.repo().ListTypes(ctx)
}

// CreateNodeType renders node as the YAML of the new custom type id.
func (o *Library) CreateNodeType(ctx context.Context, id string, node schema.Node) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := scenario.EncodeType(node)
	if err != nil {
		return err
	}
	o.types.Lock()
	defer o.types.Unlock()
	return o.repo().CreateType(ctx, id, body)
}

// UpdateNodeType replaces custom type id with node at expectedRevision and
// returns the revision it wrote. The nodes already placed from it stay as
// they are.
func (o *Library) UpdateNodeType(ctx context.Context, id, expectedRevision string, node schema.Node) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	body, err := scenario.EncodeType(node)
	if err != nil {
		return "", err
	}
	o.types.Lock()
	defer o.types.Unlock()
	rev, err := o.repo().UpdateType(ctx, id, expectedRevision, body)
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

// DeleteNodeType removes custom type id at expectedRevision. The nodes placed
// from it stay as they are.
func (o *Library) DeleteNodeType(ctx context.Context, id, expectedRevision string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	o.types.Lock()
	defer o.types.Unlock()
	return nodeTypeNotFoundError(id, o.repo().DeleteType(ctx, id, expectedRevision))
}

// nodeTypeNotFoundError maps storage.ErrTypeNotFound to ErrNodeTypeNotFound.
func nodeTypeNotFoundError(id string, err error) error {
	if errors.Is(err, storage.ErrTypeNotFound) {
		return fmt.Errorf("node type %q: %w", id, ErrNodeTypeNotFound)
	}
	return err
}

// ProtocolTypes returns every protocol descriptor of the shared library, sorted
// by id.
func (o *Library) ProtocolTypes() []schema.ProtocolType {
	return o.repo().Protocols()
}
