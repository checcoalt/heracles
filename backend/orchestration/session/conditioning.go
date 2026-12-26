package session

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// ConditionLink changes, on the wired link of a running or paused scenario that ends at
// node's iface, what the frames leaving that endpoint (outbound) and arriving at it
// (inbound) are subjected to: nil leaves a direction as it is, and the zero value lifts
// its conditioning. The link keeps the new values until teardown, also when either node
// is stopped and started or reset; the scenario's source is untouched. The run records
// what both directions are subjected to from then on. Values no link takes are refused
// with ErrInvalidConditioning, and a link whose cable is out because one of its nodes is
// down with ErrLinkNotWired.
func (s *Session) ConditionLink(ctx context.Context, node, iface string, outbound, inbound *schema.Conditioning) error {
	for _, d := range []struct {
		name string
		c    *schema.Conditioning
	}{{"outbound", outbound}, {"inbound", inbound}} {
		if d.c == nil {
			continue
		}
		if err := d.c.Validate(); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrInvalidConditioning, d.name, err)
		}
	}
	ctx, mgr, end, err := s.begin(ctx, PhaseRunning, PhasePaused)
	if err != nil {
		return err
	}
	defer end()
	e := schema.Endpoint{Node: node, Iface: iface}
	link, err := s.ethernetMgr.Condition(ctx, e, outbound, inbound, mgr.RunningNamespaces)
	if err != nil {
		return fmt.Errorf("scenario %q: condition %s:%s: %w", s.cfg.ID, node, iface, err)
	}
	at := time.Now()

	s.Emit(slog.LevelInfo, fmt.Sprintf("link %s:%s: conditioning changed", node, iface))
	if s.run != nil {
		change := observer.ConditioningChange{Node: node, Iface: iface, Outbound: observer.LinkConditioning(link.AToB), Inbound: observer.LinkConditioning(link.BToA), At: at}
		if link.B == e {
			change.Outbound, change.Inbound = change.Inbound, change.Outbound
		}
		s.warnObserver(s.run.RecordConditioning(ctx, change))
	}
	return nil
}
