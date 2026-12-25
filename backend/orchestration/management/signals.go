package management

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/nodesignals"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// NodeSignals is the signals one node declares in its code, or the problem
// that keeps its code from saying.
type NodeSignals struct {
	Node    string
	Signals []nodesignals.Signal
	Problem string
}

// ListNodeSignals returns, in order, the signals each node of scenario id
// declares in its code (nodesignals.Of), or those of node alone when it is not
// empty. The code is read from the sources at rest, under the scenario's lock,
// so no running scenario is needed; an OpenPLC project is compiled after the
// lock is released. A node of no such name is ErrNodeNotInScenario, and a
// failure of the host the error of the whole call.
func (o *Library) ListNodeSignals(ctx context.Context, id, node string) ([]NodeSignals, error) {
	var (
		nodes []schema.Node
		code  nodesignals.Code
	)
	if _, err := o.sources.Read(ctx, id, func() error {
		sc, err := o.repo().Load(ctx, id)
		if err != nil {
			return err
		}
		nodes = sc.Nodes
		if node != "" {
			n, ok := schema.FindNode(sc.Nodes, node)
			if !ok {
				return fmt.Errorf("scenario %q: %w: %q", id, ErrNodeNotInScenario, node)
			}
			nodes = []schema.Node{n}
		}
		srcDir, err := o.repo().SrcDir(id)
		if err != nil {
			return err
		}
		code, err = nodesignals.ReadCode(ctx, srcDir, nodes, o.cfg.Management.NodeCodeMaxBytes, o.compiler.OpenPLCProgram)
		return err
	}); err != nil {
		return nil, err
	}
	out := make([]NodeSignals, len(nodes))
	for i, n := range nodes {
		signals, err := nodesignals.Of(ctx, n, code)
		var problem scenario.Problem
		if err != nil && !errors.As(err, &problem) {
			return nil, err
		}
		out[i] = NodeSignals{Node: n.Name, Signals: signals}
		if err != nil {
			out[i].Problem = problem.Error()
		}
	}
	return out, nil
}
