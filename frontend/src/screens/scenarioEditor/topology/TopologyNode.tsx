import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { Button, StatusBadge, colorCategory, type Status } from '../../../components';
import {
  AssistantIcon,
  ExternalIcon,
  LogIcon,
  RestoreIcon,
  SnapshotIcon,
  PlayIcon,
  StopIcon,
  SettingsIcon,
  TerminalIcon,
} from '../../../icons';
import { edgeCapacity, edgeSlots, visiblePins } from './geometry';
import { interfaceFacts, mediumLabel, signalFacts } from './interfaceFacts';
import { NodePin, type PinTarget } from './NodePin';
import type { Edge, NodeInterface, NodeZoom, SignalGroup, TopologyNodeData } from './types';
import './Topology.css';

/** How long the actions stay after the pointer leaves the node, so it can reach them. */
const HOVER_GRACE_MS = 300;
/** Distance between the node edge and its fanned signal list, and viewport inset when clamping. */
const FAN_GAP = 24;
const FAN_PAD = 8;

/**
 * Fanned signal labels rendered in the top layer so neither the scene's clip nor neighboring nodes
 * or the Node Library pane ever obscure them.
 */
function SignalFan({
  side,
  group,
  anchor,
  actionsBelow,
  onPointerEnter,
  onPointerLeave,
}: {
  side: 'start' | 'end';
  group: SignalGroup;
  anchor: RefObject<HTMLDivElement | null>;
  actionsBelow: boolean;
  onPointerEnter: () => void;
  onPointerLeave: () => void;
}) {
  const ref = useRef<HTMLUListElement>(null);
  const linked = group.signals.filter((s) => s.peer).slice(0, 4);
  const rest = group.total - linked.length;

  useLayoutEffect(() => {
    const fan = ref.current;
    const node = anchor.current;
    if (!fan || !node) return;
    if (!fan.matches(':popover-open')) fan.showPopover();
    const nr = node.getBoundingClientRect();
    const fr = fan.getBoundingClientRect();
    const bounds = node.closest('.sc-canvas')?.getBoundingClientRect() ?? {
      left: 0,
      top: 0,
      right: innerWidth,
      bottom: innerHeight,
    };
    let left: number;
    let top = nr.top + nr.height / 2 - fr.height / 2;
    const altTop = actionsBelow ? nr.top - fr.height - FAN_PAD : nr.bottom + FAN_PAD;
    if (side === 'start') {
      const preferred = nr.left - FAN_GAP - fr.width;
      if (preferred >= bounds.left + FAN_PAD) {
        left = preferred;
      } else {
        left = Math.max(bounds.left + FAN_PAD, nr.left);
        top = altTop;
      }
    } else {
      const preferred = nr.right + FAN_GAP;
      if (preferred + fr.width <= bounds.right - FAN_PAD) {
        left = preferred;
      } else {
        left = Math.min(bounds.right - fr.width - FAN_PAD, nr.right - fr.width);
        top = altTop;
      }
    }
    const clampedTop = Math.min(
      Math.max(bounds.top + FAN_PAD, top),
      Math.max(bounds.top + FAN_PAD, bounds.bottom - fr.height - FAN_PAD),
    );
    fan.style.left = `${String(Math.round(left))}px`;
    fan.style.top = `${String(Math.round(clampedTop))}px`;
    return () => {
      if (fan.matches(':popover-open')) fan.hidePopover();
    };
  }, [anchor, side, actionsBelow, linked.length, rest]);

  return (
    <ul
      ref={ref}
      className={`sc-topo-node__fan sc-topo-node__fan--${side}`}
      popover="manual"
      aria-hidden
      onPointerEnter={onPointerEnter}
      onPointerLeave={onPointerLeave}
    >
      {linked.map((s) => (
        <li key={s.name}>
          {s.name}
          <span className="sc-topo-mark sc-topo-mark--signal is-linked sc-topo-node__fan-mark" />
        </li>
      ))}
      {rest > 0 && <li className="sc-topo-node__fan-rest">+{rest} more</li>}
    </ul>
  );
}

const NO_LINKS: ReadonlyMap<string, string> = new Map();

export interface TopologyNodeProps {
  node: TopologyNodeData;
  zoom: NodeZoom;
  /** What each linked interface of the scene ends on, as `farEnds` reads it from the links. */
  farEnds?: ReadonlyMap<string, string>;
  /** The node's run state while the scenario is deployed; absent when it is stopped. */
  status?: Status;
  selected?: boolean;
  /** Puts the action bar under the node, when the view has no room above it. */
  actionsBelow?: boolean;
  /**
   * Whether Tab stops on the node. A canvas makes one of its items the stop and reaches the others
   * with its own keys; alone, a node is a stop.
   */
  tabStop?: boolean;
  /** While a link is dragged: which interfaces can take it, by name. */
  targets?: Readonly<Record<string, PinTarget>>;
  onSelect?: () => void;
  /** Double click, Enter or Configure: open the node's configuration. */
  onOpen?: () => void;
  /** Double click or Enter on a pin: open that interface's configuration. */
  onOpenInterface?: (name: string) => void;
  onLogs?: () => void;
  onShell?: () => void;
  onTranscript?: () => void;
  /** Stop a running node, or start a stopped one, while the scenario keeps running. */
  onStop?: () => void;
  onStart?: () => void;
  /** A running VM: take or restore a snapshot. */
  onSnapshot?: () => void;
  onRestore?: () => void;
  /** Why the node's logs or shell cannot open, such as "Its logs are the QEMU console." */
  logsUnavailable?: string | undefined;
  shellUnavailable?: string | undefined;
}

/** "eth1, Ethernet, linked to sw-1 eth1", "eth2, Ethernet, free". */
function pinLabel(iface: NodeInterface, linkedTo: string | undefined): string {
  const state = linkedTo ? `linked to ${linkedTo}` : iface.role === 'monitor' ? 'capture only' : 'free';
  return `${iface.name}, ${mediumLabel(iface)}, ${state}`;
}

/** "Inputs, 12 signals, 4 linked". */
function groupLabel(side: 'Inputs' | 'Outputs', g: SignalGroup): string {
  return `${side}, ${String(g.total)} signals, ${String(g.signals.filter((s) => s.peer).length)} linked`;
}

/**
 * A node of the topology at a given zoom. Far away it is the symbol, the icon tile at twice its
 * size, with the name under it; up close the wide card, dark, with the icon tile, the name and the
 * type or run state. Interface pins can sit on any of the four edges, while signal groups sit on
 * the sides; hovering or selecting the node fans the groups out and shows its actions.
 */
export function TopologyNode({
  node,
  zoom,
  farEnds = NO_LINKS,
  status,
  selected = false,
  actionsBelow = false,
  tabStop = true,
  targets = {},
  onSelect,
  onOpen,
  onOpenInterface,
  onLogs,
  onShell,
  onTranscript,
  onStop,
  onStart,
  onSnapshot,
  onRestore,
  logsUnavailable,
  shellUnavailable,
}: TopologyNodeProps) {
  const [hover, setHover] = useState(false);
  const nodeRef = useRef<HTMLDivElement>(null);
  const leaveTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  // No timer outlives the node.
  useEffect(
    () => () => {
      clearTimeout(leaveTimer.current);
    },
    [],
  );
  const enterHover = () => {
    clearTimeout(leaveTimer.current);
    setHover(true);
  };
  const leaveHover = () => {
    // A short grace, so the pointer can cross the gap to the action bar without losing it.
    leaveTimer.current = setTimeout(() => {
      setHover(false);
    }, HOVER_GRACE_MS);
  };
  const [focus, setFocus] = useState(false);
  const card = zoom === 'card';
  const deployed = status !== undefined;
  // A node whose container runs, so its shell opens and it can be stopped.
  const live = status === 'running' || status === 'degraded';
  const Icon = node.icon;
  // Keyboard users get what the pointer gets: focus inside the node counts as hover.
  const active = hover || focus || selected;
  const showActions = card && active;
  const fanned = card && active;

  const hasSignal = (edge: Edge) =>
    (edge === 'left' && node.inputs !== undefined) || (edge === 'right' && node.outputs !== undefined);

  const edgePins = (edge: Edge) => {
    const all = node.interfaces.filter((i) => i.edge === edge);
    const signal = hasSignal(edge);
    const { shown, more } = visiblePins(all, zoom, edgeCapacity(edge, zoom, signal));
    const slots = edgeSlots(shown.length + (more > 0 ? 1 : 0), edge, zoom, signal);
    return { shown, more, slots };
  };

  const pins = (edge: Edge) => {
    const { shown, more, slots } = edgePins(edge);
    const last = slots.at(-1);
    return (
      <>
        {shown.map((iface, i) => {
          const target = targets[iface.name];
          const slot = slots[i];
          const linkedTo = farEnds.get(`${node.name} ${iface.name}`);
          return (
            <NodePin
              key={iface.name}
              medium={iface.medium}
              {...(iface.role ? { role: iface.role } : {})}
              linked={linkedTo !== undefined || iface.medium === 'can'}
              name={iface.name}
              label={pinLabel(iface, linkedTo)}
              facts={interfaceFacts(iface, linkedTo)}
              placement={edge === 'bottom' ? 'below' : 'above'}
              {...(target ? { target } : {})}
              style={{ left: `${String(slot?.x ?? 0)}px`, top: `${String(slot?.y ?? 0)}px` }}
              onOpen={() => onOpenInterface?.(iface.name)}
            />
          );
        })}
        {more > 0 && (
          <span
            className="sc-topo-node__more"
            style={{ left: `${String(last?.x ?? 0)}px`, top: `${String(last?.y ?? 0)}px` }}
          >
            +{more}
          </span>
        )}
      </>
    );
  };

  const group = (side: 'Inputs' | 'Outputs', g: SignalGroup | undefined) =>
    g && (
      <NodePin
        medium="signal"
        linked={g.signals.some((s) => s.peer)}
        name={side}
        label={groupLabel(side, g)}
        facts={signalFacts(side, g, deployed)}
        placement="above"
        count={g.total}
        countSide={side === 'Inputs' ? 'start' : 'end'}
        style={{ left: side === 'Inputs' ? '0' : '100%', top: '50%' }}
        {...(onOpen ? { onOpen } : {})}
      />
    );

  const fan = (side: 'Inputs' | 'Outputs', g: SignalGroup | undefined) => {
    if (!g || !fanned) return null;
    return (
      <SignalFan
        side={side === 'Inputs' ? 'start' : 'end'}
        group={g}
        anchor={nodeRef}
        actionsBelow={actionsBelow}
        onPointerEnter={enterHover}
        onPointerLeave={leaveHover}
      />
    );
  };

  const word = status ? (
    <StatusBadge status={status} plain />
  ) : (
    <span className="sc-topo-node__type">{node.type}</span>
  );
  const classes = [
    'sc-topo-node',
    `sc-topo-node--${zoom}`,
    `sc-topo-cat--${colorCategory(node.category)}`,
    selected && 'is-selected',
    actionsBelow && 'sc-topo-node--actions-below',
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <div
      ref={nodeRef}
      className={classes}
      role="group"
      aria-label={`${node.name}, ${node.type}`}
      onPointerEnter={enterHover}
      onPointerLeave={leaveHover}
      onFocus={() => {
        setFocus(true);
      }}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setFocus(false);
      }}
    >
      {/* The body selects on click and opens on double click or Enter */}
      <button
        type="button"
        className="sc-topo-node__body"
        tabIndex={tabStop ? 0 : -1}
        aria-pressed={selected}
        // A card is named by what it shows, so a spoken command can use the words on screen; a
        // symbol shows no text and takes its name from here.
        {...(!card && { 'aria-label': `${node.name}, ${node.type}${status ? `, ${status}` : ''}` })}
        onClick={onSelect}
        onDoubleClick={onOpen}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            onOpen?.();
          }
        }}
      >
        <span className="sc-topo-node__tile">
          <Icon className="sc-topo-node__icon" aria-hidden />
          {node.config.draft.image.actor && (
            <span className="sc-topo-node__actor">
              <AssistantIcon className="hs-icon" aria-hidden />
            </span>
          )}
        </span>
        {card && (
          <span className="sc-topo-node__text">
            <span className="sc-topo-node__name">{node.name}</span>
            {/* The type is read even when the status takes its place on the card. */}
            <span className="hs-visually-hidden">{status ? `, ${node.type}, ` : ', '}</span>
            {word}
          </span>
        )}
      </button>

      {pins('top')}
      {pins('right')}
      {pins('bottom')}
      {pins('left')}
      {group('Inputs', node.inputs)}
      {group('Outputs', node.outputs)}
      {fan('Inputs', node.inputs)}
      {fan('Outputs', node.outputs)}

      {/* Far away the name and state sit under the symbol */}
      {!card && (
        <span className="sc-topo-node__label" aria-hidden>
          <span className="sc-topo-node__name">{node.name}</span>
          {word}
        </span>
      )}

      {/* Actions of the node, on hover or selection. They repeat the node's menu for the pointer, so
          they are not Tab stops: the keyboard opens the menu on the node itself. */}
      {showActions && (
        <div className="sc-topo-node__actions" role="group" aria-label={`${node.name} actions`}>
          {deployed && node.config.draft.image.actor && onTranscript && (
            <Button
              tabIndex={-1}
              label="Transcript"
              icon={AssistantIcon}
              iconOnly
              variant="ghost"
              size="sm"
              onClick={onTranscript}
            />
          )}
          {deployed && onShell && (
            <Button
              tabIndex={-1}
              label="Shell"
              icon={TerminalIcon}
              iconOnly
              variant="ghost"
              size="sm"
              {...(shellUnavailable || !live
                ? {
                    disabledReason:
                      shellUnavailable ??
                      (status === 'paused'
                        ? 'Resume the scenario to open a shell.'
                        : 'Start the node to open a shell.'),
                  }
                : {})}
              onClick={onShell}
            />
          )}
          {deployed && onLogs && (
            <Button
              tabIndex={-1}
              label="Logs"
              icon={LogIcon}
              iconOnly
              variant="ghost"
              size="sm"
              {...(logsUnavailable ? { disabledReason: logsUnavailable } : {})}
              onClick={onLogs}
            />
          )}
          {live && node.config.url && (
            <Button
              tabIndex={-1}
              label="Open web GUI"
              icon={ExternalIcon}
              iconOnly
              variant="ghost"
              size="sm"
              onClick={() => {
                window.open(node.config.url, '_blank', 'noopener');
              }}
            />
          )}
          {live && node.config.runtime === 'vm' && onSnapshot && (
            <Button
              tabIndex={-1}
              label="Snapshot"
              icon={SnapshotIcon}
              iconOnly
              variant="ghost"
              size="sm"
              onClick={onSnapshot}
            />
          )}
          {live && node.config.runtime === 'vm' && onRestore && (
            <Button
              tabIndex={-1}
              label="Restore snapshot"
              icon={RestoreIcon}
              iconOnly
              variant="ghost"
              size="sm"
              onClick={onRestore}
            />
          )}
          {live && onStop && (
            <Button
              tabIndex={-1}
              label={`Stop ${node.name}`}
              icon={StopIcon}
              iconOnly
              variant="ghost"
              size="sm"
              onClick={onStop}
            />
          )}
          {(status === 'stopped' || status === 'failed') && onStart && (
            <Button
              tabIndex={-1}
              label={`Start ${node.name}`}
              icon={PlayIcon}
              iconOnly
              variant="ghost"
              size="sm"
              onClick={onStart}
            />
          )}
          {onOpen && (
            <Button
              tabIndex={-1}
              label="Configure"
              icon={SettingsIcon}
              iconOnly
              variant="ghost"
              size="sm"
              onClick={onOpen}
            />
          )}
        </div>
      )}
    </div>
  );
}
