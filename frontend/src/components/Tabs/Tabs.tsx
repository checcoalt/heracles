import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { Menu } from '../Menu';
import './Tabs.css';

export interface TabItem {
  id: string;
  label: string;
  /** A number after the label, such as open problems. */
  count?: number;
  countTone?: 'neutral' | 'danger';
  /** Shown and focusable, but not selectable; the reason is its tooltip. */
  disabledReason?: string;
  panel: ReactNode;
}

export interface TabsProps {
  /** Names the tab list for screen readers. */
  label: string;
  tabs: readonly TabItem[];
  selected: string;
  onSelect: (id: string) => void;
  /** Buttons at the end of the tab bar that act on the whole set, such as Download or Maximize. */
  actions?: ReactNode;
}

/**
 * Views of one object at the same level. One Tab stop; the arrows move and select, Home and End
 * jump. Tabs that do not fit move, in order, into a More menu; the selected tab always stays.
 */
export function Tabs({ label, tabs, selected, onSelect, actions }: TabsProps) {
  const base = useId();
  const listRef = useRef<HTMLDivElement>(null);
  const moreRef = useRef<HTMLDivElement>(null);
  const [overflow, setOverflow] = useState<readonly string[]>([]);

  useEffect(() => {
    const list = listRef.current;
    const more = moreRef.current;
    if (!list || !more) return;
    const measure = () => {
      const buttons = [...list.querySelectorAll<HTMLElement>('[role="tab"]')];
      for (const b of buttons) b.hidden = false;
      more.hidden = false;
      const gap = Number.parseFloat(getComputedStyle(list).columnGap) || 0;
      const widths = buttons.map((b) => b.getBoundingClientRect().width + gap);
      const total = widths.reduce((a, b) => a + b, 0);
      // The bar holds the tablist and, outside it, the More menu (a tablist only owns tabs).
      const bar = list.parentElement ?? list;
      // The actions keep their room; the tabs share what is left.
      const width =
        bar.clientWidth - (bar.querySelector('.hs-tabs__actions')?.getBoundingClientRect().width ?? 0);
      let hidden: string[] = [];
      if (total > width) {
        const room = width - more.getBoundingClientRect().width;
        let used = 0;
        const keep = new Set<string>();
        tabs.forEach((t, i) => {
          used += widths[i] ?? 0;
          if (used <= room) keep.add(t.id);
        });
        // The selected tab stays: it replaces the last kept tabs until it fits.
        if (!keep.has(selected)) {
          const selIndex = tabs.findIndex((t) => t.id === selected);
          const need = widths[selIndex] ?? 0;
          const kept = tabs.filter((t) => keep.has(t.id));
          let free = room - kept.reduce((a, t) => a + (widths[tabs.indexOf(t)] ?? 0), 0);
          while (free < need && kept.length) {
            const last = kept.pop();
            if (last) {
              keep.delete(last.id);
              free += widths[tabs.indexOf(last)] ?? 0;
            }
          }
          keep.add(selected);
        }
        hidden = tabs.filter((t) => !keep.has(t.id)).map((t) => t.id);
      }
      // Put the DOM back as React will render it, in case the state does not change.
      buttons.forEach((b, i) => {
        b.hidden = hidden.includes(tabs[i]?.id ?? '');
      });
      more.hidden = hidden.length === 0;
      setOverflow((prev) => (prev.join() === hidden.join() ? prev : hidden));
    };
    const ro = new ResizeObserver(measure);
    ro.observe(list.parentElement ?? list);
    measure();
    return () => {
      ro.disconnect();
    };
  }, [tabs, selected]);

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const visible = tabs.filter((t) => !overflow.includes(t.id));
    if (visible.length === 0) return;
    const focused = visible.findIndex((t) => `${base}-tab-${t.id}` === document.activeElement?.id);
    const at = focused >= 0 ? focused : visible.findIndex((t) => t.id === selected);
    let next: TabItem | undefined;
    if (e.key === 'ArrowRight') next = visible[(at + 1) % visible.length];
    else if (e.key === 'ArrowLeft') next = visible[(at - 1 + visible.length) % visible.length];
    else if (e.key === 'Home') next = visible[0];
    else if (e.key === 'End') next = visible.at(-1);
    if (!next) return;
    e.preventDefault();
    // Disabled tabs stay focusable so keyboard and AT users can read why they are unavailable.
    if (next.disabledReason === undefined) onSelect(next.id);
    document.getElementById(`${base}-tab-${next.id}`)?.focus();
  };

  const current = tabs.find((t) => t.id === selected);
  return (
    <div className="hs-tabs">
      <div className="hs-tabs__bar">
        <div className="hs-tabs__list" role="tablist" aria-label={label} ref={listRef} onKeyDown={onKey}>
          {tabs.map((t) => {
            const isSel = t.id === selected;
            const unavailable = t.disabledReason !== undefined;
            const reasonId = `${base}-tab-${t.id}-reason`;
            return (
              <button
                key={t.id}
                type="button"
                role="tab"
                id={`${base}-tab-${t.id}`}
                className="hs-tab"
                aria-selected={isSel}
                aria-controls={`${base}-panel`}
                aria-disabled={unavailable ? true : undefined}
                aria-describedby={unavailable ? reasonId : undefined}
                tabIndex={isSel ? 0 : -1}
                hidden={overflow.includes(t.id)}
                data-tip={t.disabledReason}
                onClick={() => {
                  if (!unavailable) onSelect(t.id);
                }}
              >
                {t.label}
                {t.count !== undefined && (
                  <span
                    className={
                      t.countTone === 'danger' ? 'hs-tab__count hs-tab__count--danger' : 'hs-tab__count'
                    }
                  >
                    {t.count}
                  </span>
                )}
              </button>
            );
          })}
        </div>
        {tabs.map(
          (t) =>
            t.disabledReason !== undefined && (
              <span key={`${t.id}-reason`} id={`${base}-tab-${t.id}-reason`} className="hs-visually-hidden">
                {t.disabledReason}
              </span>
            ),
        )}
        <div className="hs-tabs__more" ref={moreRef} hidden={overflow.length === 0}>
          <Menu
            label={`More tabs (${String(overflow.length)})`}
            variant="ghost"
            size="sm"
            iconOnly
            entries={tabs
              .filter((t) => overflow.includes(t.id))
              .map((t) => ({
                kind: 'item' as const,
                label: t.count === undefined ? t.label : `${t.label} (${String(t.count)})`,
                ...(t.disabledReason !== undefined && { disabledReason: t.disabledReason }),
                onSelect: () => {
                  onSelect(t.id);
                },
              }))}
          />
        </div>
        {actions && <div className="hs-tabs__actions">{actions}</div>}
      </div>
      <div
        className="hs-tabs__panel"
        role="tabpanel"
        id={`${base}-panel`}
        aria-labelledby={`${base}-tab-${selected}`}
        tabIndex={0}
      >
        {current?.panel}
      </div>
    </div>
  );
}
