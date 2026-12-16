package management

import (
	"context"
	"slices"

	"heracles/backend/schema"
)

// keepScenarioSecrets puts back in next, the topology about to be written
// to scenario id, the stored value of every secret sent as
// schema.RedactedSecret. It reads the stored topology only when next holds
// a placeholder.
func (o *Library) keepScenarioSecrets(ctx context.Context, id string, next *schema.Topology) error {
	if !hasPlaceholder(next) {
		return nil
	}
	sc, err := o.repo().Load(ctx, id)
	if err != nil {
		return err
	}
	types, err := o.repo().ListTypes(ctx, id)
	if err != nil {
		return err
	}
	return keepSecrets(next, sc.Topology(), types)
}

// keepTypeSecrets puts back in node, the body about to be written as node
// type id, the stored value of every secret sent as the placeholder: the
// value type id has, or for a new type the value of the type node was
// placed from.
func (o *Library) keepTypeSecrets(ctx context.Context, id string, node *schema.Node) error {
	next := schema.Topology{Nodes: []schema.Node{*node}}
	if !hasPlaceholder(&next) {
		return nil
	}
	types, err := o.repo().ListTypes(ctx, "")
	if err != nil {
		return err
	}
	var current schema.Topology
	if stored, ok := typeNode(types, id, node.Name); ok {
		current.Nodes = []schema.Node{stored}
	}
	if err := keepSecrets(&next, current, types); err != nil {
		return err
	}
	*node = next.Nodes[0]
	return nil
}

// keepSecrets restores every placeholder of next from current; a node
// current lacks takes its values from its type. A placeholder that stands
// for no value is an error, so it is never written.
func keepSecrets(next *schema.Topology, current schema.Topology, types []schema.NodeType) error {
	current.Nodes = slices.Clone(current.Nodes)
	for _, n := range next.Nodes {
		if slices.ContainsFunc(current.Nodes, func(c schema.Node) bool { return c.Name == n.Name }) {
			continue
		}
		if stored, ok := typeNode(types, n.Type, n.Name); ok {
			current.Nodes = append(current.Nodes, stored)
		}
	}
	return schema.RestoreSecrets(next, current)
}

// typeNode returns the body of type id among types, named name so it
// stands for the node of that name.
func typeNode(types []schema.NodeType, id, name string) (schema.Node, bool) {
	i := slices.IndexFunc(types, func(t schema.NodeType) bool { return t.ID == id })
	if i < 0 {
		return schema.Node{}, false
	}
	n := types[i].Node
	n.Name = name
	return n, true
}

// hasPlaceholder reports whether t sends any secret as the placeholder:
// restoring from an empty topology fails exactly then, and changes nothing.
func hasPlaceholder(t *schema.Topology) bool {
	return schema.RestoreSecrets(t, schema.Topology{}) != nil
}
