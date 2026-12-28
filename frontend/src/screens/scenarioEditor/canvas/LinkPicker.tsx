import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { ControlBox } from '../../../components';
import { SearchIcon } from '../../../icons';
import type { PlacedNode, SceneLink } from '../topology/TopologyScene';
import { linkBetween, linkEnds, type LinkStart } from './linking';

export interface LinkPickerProps {
  /** The node the link starts from. */
  from: PlacedNode;
  nodes: readonly PlacedNode[];
  /** The links already drawn: their ports are taken. */
  links: readonly SceneLink[];
  /** The port the link starts from, and the node it ends on. */
  onChoose: (start: LinkStart, to: string) => void;
  onCancel: () => void;
}

/**
 * Draws a link from a node without the pointer (L, or Link to... in its menu): a filter and the other
 * nodes, each with the two ports the link would join, free or new.
 */
export function LinkPicker({ from, nodes, links, onChoose, onCancel }: LinkPickerProps) {
  const [filter, setFilter] = useState('');
  const [active, setActive] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const { name } = from.node;
  const rows = nodes
    .filter((n) => n.node.name !== name && n.node.name.toLowerCase().includes(filter.trim().toLowerCase()))
    .flatMap((n) => {
      const link = linkBetween({ nodes, links }, from, n);
      return link.ok ? [link] : [];
    });
  const current = rows[Math.min(active, rows.length - 1)];
  const choose = ({ start, node }: (typeof rows)[number]) => {
    onChoose({ node: name, iface: start.name, medium: start.medium }, node);
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    e.stopPropagation();
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const n = rows.length;
      if (n > 0) setActive((a) => (Math.min(a, n - 1) + (e.key === 'ArrowDown' ? 1 : n - 1)) % n);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (current) choose(current);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      onCancel();
    }
  };

  return (
    <div
      className="sc-canvas__picker"
      role="dialog"
      aria-label={`Link ${name}`}
      onMouseDown={(e) => {
        // A press beside the field leaves it the focus: losing it closes the list.
        if (e.target !== inputRef.current) e.preventDefault();
      }}
    >
      <p className="sc-canvas__picker-title">
        Link <span className="sc-canvas__mono">{name}</span> to
      </p>
      <ControlBox size="sm">
        <span className="hs-control__affix">
          <SearchIcon className="hs-icon" aria-hidden />
        </span>
        <input
          ref={inputRef}
          type="search"
          placeholder="Filter nodes"
          aria-label="Filter nodes"
          role="combobox"
          aria-expanded
          aria-controls={listId}
          aria-activedescendant={current ? `${listId}-${current.node}` : undefined}
          value={filter}
          onChange={(e) => {
            setFilter(e.target.value);
            setActive(0);
          }}
          onKeyDown={onKey}
          onBlur={(e) => {
            if (!e.currentTarget.closest('[role="dialog"]')?.contains(e.relatedTarget)) onCancel();
          }}
        />
      </ControlBox>
      <ul className="sc-canvas__options" role="listbox" id={listId} aria-label="Nodes">
        {rows.map((r) => (
          <li
            key={r.node}
            id={`${listId}-${r.node}`}
            role="option"
            aria-selected={r.node === current?.node}
            className={`hs-option hs-option--plain${r.node === current?.node ? ' is-active' : ''}`}
            onClick={() => {
              choose(r);
            }}
          >
            <span className="hs-option__label">{r.node}</span>
            <span className="hs-option__meta">{linkEnds(r)}</span>
          </li>
        ))}
        {rows.length === 0 && <li className="hs-listbox__note">No node matches.</li>}
      </ul>
    </div>
  );
}
