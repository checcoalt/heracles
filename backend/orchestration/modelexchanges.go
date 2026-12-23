package orchestration

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/orchestration/observer/modelproxy"
)

var (
	// ErrModelProxyDisabled refuses watching model calls while the
	// observer's model proxy is off.
	ErrModelProxyDisabled = errors.New("observer model proxy is disabled")
	// ErrNotAnActor refuses watching the model calls of a node that is not
	// an actor of the running scenario.
	ErrNotAnActor = errors.New("node is not an actor of the running scenario")
	// ErrModelWatchOverflow ends a model-call watcher that fell behind; it
	// resubscribes for a fresh replay.
	ErrModelWatchOverflow = modelproxy.ErrWatcherOverflow
)

// ModelExchangeEvent aliases modelproxy.Event: one step of one model call.
type ModelExchangeEvent = modelproxy.Event

// ModelExchangeEventKind aliases modelproxy.EventKind.
type ModelExchangeEventKind = modelproxy.EventKind

// The steps of a model call, re-exported from modelproxy.
const (
	ModelExchangeStarted  = modelproxy.ExchangeStarted
	ModelRequestBytes     = modelproxy.RequestBytes
	ModelResponseStarted  = modelproxy.ResponseStarted
	ModelResponseBytes    = modelproxy.ResponseBytes
	ModelExchangeFinished = modelproxy.ExchangeFinished
)

// WatchModelExchanges sends emit the model calls actor node of running
// scenario scenarioID makes, in its current run: those already recorded,
// then the live ones, body bytes in slices of at most chunkBytes. It
// returns nil once the run closes, ctx's error once ctx ends, and
// ErrModelWatchOverflow when the watcher falls behind.
func (o *Orchestrator) WatchModelExchanges(ctx context.Context, scenarioID, node string, chunkBytes int, emit func(ModelExchangeEvent) error) error {
	if o.exchanges == nil {
		return ErrModelProxyDisabled
	}
	run := o.CurrentRun(scenarioID)
	if run == nil {
		return fmt.Errorf("scenario %q: %w", scenarioID, ErrNotRunning)
	}
	// Only a node holding an identity token reaches the proxy
	if !o.actors.Issued(modelproxy.Caller{Scenario: scenarioID, Node: node}) {
		return fmt.Errorf("scenario %q node %q: %w", scenarioID, node, ErrNotAnActor)
	}
	return o.exchanges.Watch(ctx, run, node, chunkBytes, emit)
}
