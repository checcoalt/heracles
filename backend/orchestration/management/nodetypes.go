package management

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/orchestration/events"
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

// WatchNodeTypes streams every shared-library type change plus, when
// scenarioID is set, that scenario's local ones. The channel closes once ctx
// is done or the Library closes.
func (o *Library) WatchNodeTypes(ctx context.Context, scenarioID string) (<-chan storage.TypeChangedEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bus, err := o.typeEventBus()
	if err != nil {
		return nil, err
	}
	in, unsubscribe := bus.Subscribe()
	out := make(chan storage.TypeChangedEvent, 1)
	go func() {
		defer close(out)
		defer unsubscribe()
		forwardTypeEvents(ctx, in, out, scenarioID)
	}()
	return out, nil
}

// typeEventBus starts the shared TypeWatcher and its fan-out bus on first
// use and returns the bus; a closed Library refuses.
func (o *Library) typeEventBus() (*events.EventBus[storage.TypeChangedEvent], error) {
	o.watchMu.Lock()
	defer o.watchMu.Unlock()
	if o.closed {
		return nil, errClosed
	}
	if o.typeEvents != nil {
		return o.typeEvents, nil
	}
	paths, size := o.cfg.Paths, o.cfg.Orchestration.EventBufferSize
	w, err := storage.NewTypeWatcher(paths.NodeTypesDir, paths.CustomNodeTypesDir, paths.ScenariosDir, size, o.logger)
	if err != nil {
		return nil, fmt.Errorf("start node-type watcher: %w", err)
	}
	bus := events.NewEventBus[storage.TypeChangedEvent](size)
	go func() {
		for ev := range w.Events() {
			bus.Publish(ev)
		}
		bus.Close()
	}()
	o.watcher, o.typeEvents = w, bus
	return bus, nil
}

// forwardTypeEvents copies the events of in relevant to scenarioID to out
// until ctx is done or in closes.
func forwardTypeEvents(ctx context.Context, in <-chan storage.TypeChangedEvent, out chan<- storage.TypeChangedEvent, scenarioID string) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-in:
			if !ok {
				return
			}
			if ev.ScenarioID != "" && ev.ScenarioID != scenarioID {
				continue
			}
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}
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
	out, err := o.repo().RenderType(ctx, id, body)
	return string(out), err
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
