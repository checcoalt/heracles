package session

import (
	"context"
	"fmt"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// ConditionLink changes, on the running wired link ending at node's iface,
// what the frames leaving that endpoint (outbound) and arriving at it
// (inbound) are subjected to; a zero value lifts a direction's conditioning.
// The link keeps the new values until teardown, through a rewire of either
// node too; the scenario's source is untouched. The change is recorded in
// the run, and the link's captures follow it. A link whose cable is out
// because one of its nodes is down is refused with ErrLinkNotWired.
func (s *Session) ConditionLink(ctx context.Context, node, iface string, outbound, inbound schema.Conditioning) error {
	ctx, cancel := s.opContext(ctx)
	defer cancel()
	s.ops.Lock()
	defer s.ops.Unlock()
	mgr, ethernetMgr := s.deployed()
	if mgr == nil || ethernetMgr == nil {
		return fmt.Errorf("scenario %q: %w", s.id, ErrNotRunning)
	}

	// Locate the link's two nodes
	link, ok := ethernetMgr.LinkAt(node, iface)
	if !ok {
		return fmt.Errorf("scenario %q endpoint %s:%s: %w", s.id, node, iface, ErrLinkNotFound)
	}
	netns, err := mgr.RunningNamespaces(ctx, []string{link.A.Node, link.B.Node})
	if err != nil {
		return fmt.Errorf("scenario %q: condition %s:%s: %w", s.id, node, iface, err)
	}

	// Apply the change; the medium keeps the link as it was on failure
	changed, err := ethernetMgr.Condition(ctx, node, iface, outbound, inbound, netns)
	if err != nil {
		return fmt.Errorf("scenario %q: condition %s:%s: %w", s.id, node, iface, err)
	}
	at := time.Now()

	// Follow the taps the change made or removed, and record it
	s.recapture(ctx, []schema.Link{changed}, netns)
	s.Emit(events.EventInfo, fmt.Sprintf("link %s:%s: conditioning changed", node, iface))
	if s.run != nil {
		change := observer.ConditioningChange{Node: node, Iface: iface, Outbound: observedConditioning(outbound), Inbound: observedConditioning(inbound), At: at}
		if err := s.run.RecordConditioning(ctx, change); err != nil {
			s.observerWarning(err.Error())
		}
	}
	return nil
}

// observedConditioning is c as the run records it.
func observedConditioning(c schema.Conditioning) observer.LinkConditioning {
	return observer.LinkConditioning{
		Delay:          c.Delay,
		Jitter:         c.Jitter,
		LossPercent:    c.LossPercent,
		CorruptPercent: c.CorruptPercent,
		RateBitsPerSec: c.RateBitsPerSec,
	}
}
