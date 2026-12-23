import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import type { PlacedNode, SceneLink } from '../topology/TopologyScene';
import type { Medium } from '../topology/types';
import { linkTarget, targetNote } from './linking';

export interface LinkPickerProps {
  /** The port the link starts from. */
  from: { node: string; iface: string; medium: Medium };
  nodes: readonly PlacedNode[];
  /** The links already drawn: their ports are taken. */
  links: readonly SceneLink[];
  onChoose: (node: string) => void;
  onCancel: () => void;
}

/**
 * The keyboard way to draw a link (L on a node): a filter and the nodes the link can end on, each
 * with its free port or the new one it would get; the nodes that cannot take it stay listed with
 * the reason, and cannot be chosen.
 */
export function LinkPicker({ from, nodes, links, onChoose, onCancel }: LinkPickerProps) {
  const [filter, setFilter] = useState('');
  const [active, setActive] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const rows = nodes
    .filter((n) => n.node.name !== from.node && n.node.name.includes(filter.trim()))
    .map((n) => ({ name: n.node.name, target: linkTarget(from.node, from.medium, n, links) }));
  const choosable = rows.filter((r) => r.target.ok);
  const current = choosable[Math.min(active, choosable.length - 1)];

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    e.stopPropagation();
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const n = choosable.length;
      if (n > 0) setActive((a) => (Math.min(a, n - 1) + (e.key === 'ArrowDown' ? 1 : n - 1)) % n);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (current) onChoose(current.name);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      onCancel();
    }
  };

  return (
    <div className="sc-canvas__picker" role="dialog" aria-label={`Link ${from.node} ${from.iface}`}>
      <p className="sc-canvas__picker-title">
        Link <span className="sc-canvas__mono">{`${from.node} ${from.iface}`}</span> to
      </p>
      <input
        ref={inputRef}
        className="sc-canvas__filter"
        type="search"
        placeholder="Filter nodes"
        aria-label="Filter nodes"
        role="combobox"
        aria-expanded
        aria-controls={listId}
        aria-activedescendant={current ? `${listId}-${current.name}` : undefined}
        value={filter}
        onChange={(e) => {
          setFilter(e.target.value);
          setActive(0);
        }}
        onKeyDown={onKey}
        onBlur={(e) => {
          if (!e.currentTarget.parentElement?.contains(e.relatedTarget)) onCancel();
        }}
      />
      <ul className="sc-canvas__options" role="listbox" id={listId} aria-label="Nodes">
        {rows.map((r) => (
          <li
            key={r.name}
            id={`${listId}-${r.name}`}
            role="option"
            aria-selected={r.name === current?.name}
            aria-disabled={!r.target.ok || undefined}
            className={`sc-canvas__option${r.name === current?.name ? ' is-active' : ''}`}
            onPointerDown={(e) => {
              // Keeps focus in the filter field so blur does not close the picker before click runs.
              e.preventDefault();
            }}
            onClick={() => {
              if (r.target.ok) onChoose(r.name);
            }}
          >
            <span className="sc-canvas__mono">{r.name}</span>
            <span className="sc-canvas__note">{targetNote(r.target)}</span>
          </li>
        ))}
        {rows.length === 0 && <li className="sc-canvas__note">No node matches.</li>}
      </ul>
    </div>
  );
}
