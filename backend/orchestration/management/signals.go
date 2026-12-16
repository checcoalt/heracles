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
	_, err := o.sources.Read(ctx, id, func() error {
		sc, err := o.repo().Load(ctx, id)
		if err != nil {
			return err
		}
		n, ok := findNode(sc.Nodes, node)
		if !ok {
			return fmt.Errorf("scenario %q: %w: %q", id, ErrNodeNotInScenario, node)
		}
		srcDir, err := o.repo().SrcDir(id)
		if err != nil {
			return err
		}
		src := nodesignals.DirSources{Dir: srcDir, MaxBytes: o.cfg.Management.MaxFileBytes, Compile: o.compiler.CompileOpenPLCProject}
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

// findNode returns the node named name.
func findNode(nodes []schema.Node, name string) (schema.Node, bool) {
	for _, n := range nodes {
		if n.Name == name {
			return n, true
		}
	}
	return schema.Node{}, false
}
