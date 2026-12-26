package management

import (
	"context"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// ListNodeTypes returns every node type in the shared library.
func (o *Library) ListNodeTypes(ctx context.Context) ([]schema.NodeType, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return o.repo().ListTypes(ctx)
}

// CreateNodeType renders node as the YAML of the new custom type id and returns
// its revision.
func (o *Library) CreateNodeType(ctx context.Context, id string, node schema.Node) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	body, err := scenario.EncodeType(node)
	if err != nil {
		return "", err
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
	return o.repo().UpdateType(ctx, id, expectedRevision, body)
}

// NodeTypeFile returns the path and the text of custom type id's file.
func (o *Library) NodeTypeFile(ctx context.Context, id string) (path string, text []byte, err error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	return o.repo().TypeFile(ctx, id)
}

// DeleteNodeType removes custom type id at expectedRevision. The nodes placed
// from it stay as they are.
func (o *Library) DeleteNodeType(ctx context.Context, id, expectedRevision string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	o.types.Lock()
	defer o.types.Unlock()
	return o.repo().DeleteType(ctx, id, expectedRevision)
}

// ProtocolTypes returns every protocol descriptor of the shared library, sorted
// by id.
func (o *Library) ProtocolTypes() []schema.ProtocolType {
	return o.repo().Protocols()
}
