import {
  createElement,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from 'react';
import { placeLayer, useAnchoredLayer } from '../../hooks/useAnchoredLayer';
import {
  BRAND_PREFIX,
  ChevronDownIcon,
  SearchIcon,
  loadIconCatalog,
  loadedIconEntry,
  useNamedIcon,
  type CatalogIcon,
} from '../../icons';
import { SegmentedControl } from '../SegmentedControl';
import { Progress } from '../Progress';
import './IconPicker.css';

/** The most icons the grid shows at once; a search narrows the rest. */
export const ICON_LIMIT = 240;

export interface IconPickerProps {
  label: string;
  /** The chosen icon: a Lucide name ("GlassWater") or a logo ("si:docker"); empty for the default. */
  value: string;
  onChange: (name: string) => void;
  hint?: string;
}

/** The name shown for a stored icon: "GlassWater" gives "Glass water", "si:docker" gives "Docker". */
export function iconLabel(name: string): string {
  const entry = loadedIconEntry(name);
  if (entry) return entry.label;
  const bare = name.startsWith(BRAND_PREFIX) ? name.slice(BRAND_PREFIX.length) : name;
  const w = bare
    .replace(/([a-z])([A-Z0-9])/g, '$1 $2')
    .replace(/([0-9])([A-Z])/g, '$1 $2')
    .toLowerCase();
  return w.charAt(0).toUpperCase() + w.slice(1);
}

/** The icons whose name or aliases contain every word of `query`. */
export function searchIcons(all: readonly CatalogIcon[], query: string): CatalogIcon[] {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  return terms.length === 0 ? [...all] : all.filter((i) => terms.every((t) => i.words.includes(t)));
}

/** Where the grid starts: on the chosen icon when the unfiltered grid shows it, else the first. */
function startAt(list: readonly CatalogIcon[], value: string): number {
  const i = list.findIndex((icon) => icon.name === value);
  return i >= 0 && i < ICON_LIMIT ? i : 0;
}

/** How many grid columns there are: the options that share the first one's top edge. */
function columns(list: HTMLElement | null): number {
  const items = list ? [...list.querySelectorAll<HTMLElement>('[role="option"]')] : [];
  const top = items[0]?.offsetTop;
  return Math.max(1, items.filter((i) => i.offsetTop === top).length);
}

/**
 * One icon chosen from the whole Lucide set. Collapsed, it shows the chosen icon and its name; open,
 * a search field and a grid of matching icons. Focus stays in the search field: the arrow keys move
 * through the grid, Enter chooses, Esc closes. The set loads on first open.
 */
export function IconPicker({ label, value, onChange, hint }: IconPickerProps) {
  const labelId = useId();
  const layerId = useId();
  const hintId = useId();
  const anchor = useRef<HTMLSpanElement>(null);
  const layer = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [all, setAll] = useState<readonly CatalogIcon[] | null>(null);
  const [kind, setKind] = useState<'all' | CatalogIcon['kind']>('all');
  const [active, setActive] = useState(0);
  const Current = useNamedIcon(value);

  const close = (reason?: 'escape' | 'outside' | 'scroll') => {
    setOpen(false);
    if (reason === 'escape') trigger.current?.focus();
  };
  useAnchoredLayer(open, anchor, layer, close);

  useEffect(() => {
    if (open) search.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    let live = true;
    void loadIconCatalog().then((m) => {
      if (!live) return;
      const list = [...m.ICON_CATALOG, ...m.LOGO_CATALOG];
      setAll(list);
      setActive(startAt(kind === 'all' ? list : list.filter((i) => i.kind === kind), value));
    });
    return () => {
      live = false;
    };
  }, [open, kind, value]);

  const matches = useMemo(
    () => (all ? searchIcons(kind === 'all' ? all : all.filter((i) => i.kind === kind), query) : []),
    [all, query, kind],
  );
  const shown = matches.slice(0, ICON_LIMIT);
  const optionId = (i: number) => `${layerId}-${String(i)}`;

  // The layer's height changes when the icons load and as the search narrows: place it again.
  useLayoutEffect(() => {
    if (open && anchor.current && layer.current) placeLayer(anchor.current, layer.current);
  }, [open, all, shown.length]);

  useEffect(() => {
    document.getElementById(optionId(active))?.scrollIntoView({ block: 'nearest' });
  });

  const choose = (name: string) => {
    onChange(name);
    setOpen(false);
    setQuery('');
    trigger.current?.focus();
  };
  const onKey = (e: KeyboardEvent) => {
    const step = {
      ArrowRight: 1,
      ArrowLeft: -1,
      ArrowDown: columns(list.current),
      ArrowUp: -columns(list.current),
    }[e.key];
    if (step !== undefined && shown.length > 0) {
      e.preventDefault();
      setActive((a) => Math.min(shown.length - 1, Math.max(0, a + step)));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const icon = shown[active];
      if (icon) choose(icon.name);
    }
  };

  const count = !all
    ? undefined
    : matches.length === 0
      ? `No icon matches "${query}".`
      : matches.length > ICON_LIMIT
        ? `Showing ${String(ICON_LIMIT)} of ${String(matches.length)} icons. Type more to narrow them.`
        : `${String(matches.length)} ${matches.length === 1 ? 'icon' : 'icons'}`;

  return (
    <div className="hs-field">
      <span className="hs-field__label" id={labelId}>
        {label}
      </span>
      <span className="hs-iconpicker" ref={anchor}>
        <button
          ref={trigger}
          type="button"
          className="hs-control hs-iconpicker__trigger"
          aria-labelledby={`${labelId} ${labelId}-value`}
          aria-describedby={hint ? hintId : undefined}
          aria-haspopup="dialog"
          aria-expanded={open}
          aria-controls={layerId}
          onClick={() => {
            setOpen((o) => !o);
          }}
        >
          {createElement(Current, { className: 'hs-icon hs-iconpicker__current', 'aria-hidden': true })}
          <span id={`${labelId}-value`} className="hs-iconpicker__name">
            {value ? iconLabel(value) : 'Default'}
          </span>
          <ChevronDownIcon className="hs-icon" aria-hidden />
        </button>
      </span>
      {hint && (
        <p className="hs-field__hint" id={hintId}>
          {hint}
        </p>
      )}
      <div
        ref={layer}
        id={layerId}
        popover="manual"
        role="dialog"
        aria-label={`Choose the ${label.toLowerCase()}`}
        className="hs-iconpicker__layer"
      >
        <div className="hs-control">
          <span className="hs-control__affix">
            <SearchIcon className="hs-icon" aria-hidden />
          </span>
          <input
            ref={search}
            type="search"
            role="combobox"
            aria-label="Search icons"
            aria-expanded
            aria-controls={`${layerId}-grid`}
            aria-activedescendant={shown.length > 0 ? optionId(active) : undefined}
            autoComplete="off"
            placeholder="Search icons: water, plc, docker"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActive(0);
            }}
            onKeyDown={onKey}
          />
        </div>
        <SegmentedControl
          label="Show"
          hideLabel
          segments={[
            { value: 'all', label: 'All' },
            { value: 'symbol', label: 'Symbols' },
            { value: 'logo', label: 'Logos' },
          ]}
          value={kind}
          onChange={(v) => {
            setKind(v as typeof kind);
            setActive(0);
          }}
        />
        {!all ? (
          <Progress label="Loading icons" />
        ) : (
          <>
            <p className="hs-iconpicker__count" aria-live="polite">
              {count}
            </p>
            <div
              ref={list}
              id={`${layerId}-grid`}
              role="listbox"
              aria-label="Icons"
              className="hs-iconpicker__grid"
            >
              {shown.map(({ name, label: text, icon: Icon }, i) => (
                <div
                  key={name}
                  id={optionId(i)}
                  role="option"
                  aria-selected={name === value}
                  aria-label={text}
                  data-tip={text}
                  className={i === active ? 'hs-iconpicker__option is-active' : 'hs-iconpicker__option'}
                  onPointerDown={(e) => {
                    e.preventDefault();
                  }}
                  onClick={() => {
                    choose(name);
                  }}
                >
                  <Icon className="hs-icon" aria-hidden />
                </div>
              ))}
            </div>
          </>
        )}
      </div>
    </div>
  );
}
