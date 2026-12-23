package management

import (
	"context"
	"fmt"

	"heracles/backend/domain/nodesignals"
	"heracles/backend/schema"
)

// ListNodeSignals returns the signals node of scenario id declares in its
// code, read from the scenario's sources at rest (nodesignals.Of): no
// running scenario is needed. A missing node is ErrNodeNotInScenario; code that
// does not say (no constants, a malformed literal, an unreadable FMU or
// program, a legacy list that disagrees) is ErrNodeSignals wrapping why.
func (o *Library) ListNodeSignals(ctx context.Context, id, node string) ([]nodesignals.Signal, error) {
	var signals []nodesignals.Signal
	err := o.readNodes(ctx, id, func(nodes []schema.Node, src nodesignals.Sources) error {
		n, ok := findNode(nodes, node)
		if !ok {
			return fmt.Errorf("scenario %q: %w: %q", id, ErrNodeNotInScenario, node)
		}
		var err error
		if signals, err = nodesignals.Of(ctx, n, src); err != nil {
			return fmt.Errorf("node %q: %w: %w", node, ErrNodeSignals, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return signals, nil
}

// NodeSignals is the signals one node declares, or why its code does not
// say.
type NodeSignals struct {
	Node    string
	Signals []nodesignals.Signal
	Err     error
}

// ListAllSignals returns the signals of every node of scenario id from one
// read of it, as ListNodeSignals does for one; a node that declares none is
// left out.
func (o *Library) ListAllSignals(ctx context.Context, id string) ([]NodeSignals, error) {
	var out []NodeSignals
	err := o.readNodes(ctx, id, func(nodes []schema.Node, src nodesignals.Sources) error {
		for _, n := range nodes {
			signals, err := nodesignals.Of(ctx, n, src)
			if len(signals) > 0 || err != nil {
				out = append(out, NodeSignals{Node: n.Name, Signals: signals, Err: err})
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// readNodes runs fn over scenario id's nodes and the sources of their code,
// under the scenario's lock.
func (o *Library) readNodes(ctx context.Context, id string, fn func([]schema.Node, nodesignals.Sources) error) error {
	_, err := o.sources.Read(ctx, id, func() error {
		sc, err := o.repo().Load(ctx, id)
		if err != nil {
			return err
		}
		srcDir, err := o.repo().SrcDir(id)
		if err != nil {
			return err
		}
		return fn(sc.Nodes, nodesignals.DirSources{Dir: srcDir, MaxBytes: o.cfg.Management.MaxFileBytes, Compile: o.compiler.CompileOpenPLCProject})
	})
	return err
}

// findNode returns the node named name.
func findNode(nodes []schema.Node, name string) (schema.Node, bool) {
	for _, n := range nodes {
		if n.Name == name {
			return n, true
		}
	}
	return schema.Node{}, false
}
