import { useCallback, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import {
  Accordion,
  Pane,
  TextField,
  categoryLabel,
  colorCategory,
  compareCategories,
} from '../../components';
import { BoxesIcon, SearchIcon } from '../../icons';
import { TypeCard } from './TypeCard';
import type { LibraryType } from './types';
import { STORAGE_KEYS } from '../../storage/keys';
import { NoMatches } from '../../features/lists/NoMatches';

/** The drag data type that carries a library type id onto the canvas. */
export const NODE_TYPE_DRAG = 'application/x-heracles-node-type';
export interface NodeLibraryProps {
  types: readonly LibraryType[];
  /** Why no type can be added now; the types and their cards still show. */
  locked?: string | undefined;
  /** The names of the nodes already on the canvas, per type id. */
  usage?: Readonly<Record<string, readonly string[]>>;
  onClose: () => void;
  /** Add to canvas on a type's card: a node of the type at the middle of the view. */
  onPlace: (type: LibraryType) => void;
}

const NO_NODES: readonly string[] = [];

const OPEN_KEY = STORAGE_KEYS.libraryClosedGroups;

/** The categories the user closed, saved in this browser; none when storage is unavailable. */
function savedClosed(): readonly string[] {
  try {
    const raw = localStorage.getItem(OPEN_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : [];
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : [];
  } catch {
    return [];
  }
}

/** The group a type sits in: its category, or My nodes for custom types. */
function groupOf(type: LibraryType): string {
  return colorCategory(type.category) === 'custom' ? 'custom' : type.category;
}

/** The heading of a group. */
function groupTitle(group: string): string {
  return group === 'custom' ? 'My nodes' : categoryLabel(group);
}

/**
 * The node types to drag onto the canvas, grouped by category in the library's order with My
 * nodes last. Every group opens and closes, and the closed ones are remembered; a search shows its
 * matches in every group, closed ones included. A click or Enter on a type opens its card; a drag
 * carries the type id onto the canvas.
 */
export function NodeLibrary({ types, locked, usage = {}, onClose, onPlace }: NodeLibraryProps) {
  const cardBase = useId();
  const anchor = useRef<HTMLButtonElement>(null);
  const [openId, setOpenId] = useState<string>();
  const [query, setQuery] = useState('');
  const [closed, setClosed] = useState<readonly string[]>(savedClosed);
  const q = query.trim().toLowerCase();

  const groups = useMemo(() => {
    const byGroup = new Map<string, LibraryType[]>();
    for (const t of types) {
      if (q && !t.name.toLowerCase().includes(q) && !t.category.toLowerCase().includes(q)) continue;
      const g = groupOf(t);
      byGroup.set(g, [...(byGroup.get(g) ?? []), t]);
    }
    return [...byGroup.entries()].sort(([a], [b]) => compareCategories(a, b));
  }, [types, q]);

  const ids = groups.map(([g]) => g);
  const open = q ? ids : ids.filter((g) => !closed.includes(g));
  const onOpenChange = (next: string[]) => {
    if (q) return;
    const nowClosed = [...closed.filter((g) => !ids.includes(g)), ...ids.filter((g) => !next.includes(g))];
    setClosed(nowClosed);
    try {
      localStorage.setItem(OPEN_KEY, JSON.stringify(nowClosed));
    } catch {
      // A browser without storage still closes the group, for this visit only.
    }
  };

  const closeCard = useCallback((returnFocus: boolean) => {
    setOpenId(undefined);
    if (returnFocus) anchor.current?.focus();
  }, []);
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== 'Escape' || openId === undefined) return;
    // The card goes first; the editor leaves an Esc that was used alone.
    e.preventDefault();
    closeCard(true);
  };
  const add = (t: LibraryType) => {
    // Focus lands on the row first, so the screen can move it on to the new node.
    closeCard(true);
    onPlace(t);
  };
  const cardId = (t: LibraryType) => `${cardBase}-${t.id}`;

  return (
    <Pane title="Node library" icon={BoxesIcon} side="start" size="narrow" onClose={onClose}>
      <div className="sc-ed-library" onKeyDown={onKeyDown}>
        <TextField
          label="Search node types"
          hideLabel
          size="sm"
          type="search"
          prefix={<SearchIcon className="hs-icon" aria-hidden />}
          placeholder="Filter by name or category"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
          }}
        />
        {groups.length === 0 ? (
          <NoMatches
            what="node types"
            query={query}
            compact
            onClear={() => {
              setQuery('');
            }}
          />
        ) : (
          <Accordion
            variant="compact"
            open={open}
            onOpenChange={onOpenChange}
            sections={groups.map(([g, list]) => ({
              id: g,
              title: groupTitle(g),
              aside: String(list.length),
              children: (
                <ul className="sc-ed-library__types">
                  {list.map((t) => (
                    <li key={t.id}>
                      <button
                        ref={t.id === openId ? anchor : undefined}
                        type="button"
                        className="sc-ed-type"
                        draggable={!locked}
                        aria-expanded={t.id === openId}
                        aria-controls={t.id === openId ? cardId(t) : undefined}
                        onClick={() => {
                          setOpenId(t.id === openId ? undefined : t.id);
                        }}
                        onDragStart={(e) => {
                          e.dataTransfer.setData(NODE_TYPE_DRAG, t.id);
                          e.dataTransfer.effectAllowed = 'copy';
                        }}
                      >
                        <span className={`sc-ed-type__tile sc-ed-type__tile--${colorCategory(t.category)}`}>
                          <t.icon className="hs-icon" aria-hidden />
                        </span>
                        {t.name}
                      </button>
                      {t.id === openId && (
                        <TypeCard
                          id={cardId(t)}
                          type={t}
                          usage={usage[t.id] ?? NO_NODES}
                          locked={locked}
                          anchor={anchor}
                          onClose={closeCard}
                          onAdd={() => {
                            add(t);
                          }}
                        />
                      )}
                    </li>
                  ))}
                </ul>
              ),
            }))}
          />
        )}
      </div>
    </Pane>
  );
}
