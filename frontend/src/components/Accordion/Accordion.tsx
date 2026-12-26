import { useState, type ReactNode } from 'react';
import { AlertIcon, NextIcon } from '../../icons';
import { Button } from '../Button';
import './Accordion.css';

export interface AccordionSection {
  id: string;
  title: string;
  /** A line under the title that says what the section holds; it stays visible when closed. */
  description?: ReactNode;
  /** A short summary at the end of the header: "2 interfaces". */
  aside?: ReactNode;
  /** A short kind label after the title, such as "Ethernet" or "server"; card variant only. */
  tag?: ReactNode;
  /** Errors inside the section after submit; the header counts them in place of the summary. */
  errors?: number;
  children: ReactNode;
}

export interface AccordionProps {
  sections: readonly AccordionSection[];
  /** Sections open at first. */
  defaultOpen?: readonly string[];
  /**
   * The open sections, for an owner that keeps them (remembered between visits, opened by a
   * search). With it the accordion is controlled: opening on errors is left to the owner too.
   */
  open?: readonly string[];
  /** Called with every open section's id when the user opens or closes one. */
  onOpenChange?: (ids: string[]) => void;
  /** A section added after the first draw opens by itself: one the user just made. */
  openAdded?: boolean;
  /** Shows Expand all, which turns into Collapse all when every section is open. */
  expandAll?: boolean;
  /**
   * plain: sections between dividers, inside a form or a panel. card: one framed card per
   * section with a single compact header row (title, tag, summary), for lists of configured
   * items such as interfaces or protocols. section: one framed card per section with a heading,
   * its description under it and the summary on the right, for a page made of sections such as
   * the tutorials catalog. compact: small titles and tight rows, for a narrow tool panel such as
   * a library of node types.
   */
  variant?: 'plain' | 'card' | 'section' | 'compact';
}

/**
 * Sections the user opens and closes, on native details: the browser's find in page opens them.
 * Several can be open at once. A section that gets errors opens by itself.
 */
export function Accordion({
  sections,
  defaultOpen = [],
  open: controlled,
  onOpenChange,
  openAdded = false,
  expandAll = false,
  variant = 'plain',
}: AccordionProps) {
  const [inner, setInner] = useState<ReadonlySet<string>>(new Set(defaultOpen));
  const [seen, setSeen] = useState<Readonly<Record<string, number>>>(() =>
    Object.fromEntries(sections.map((s) => [s.id, 0])),
  );
  const open: ReadonlySet<string> = controlled ? new Set(controlled) : inner;
  const setOpen = (next: ReadonlySet<string>) => {
    if (!controlled) setInner(next);
    onOpenChange?.(sections.filter((s) => next.has(s.id)).map((s) => s.id));
  };
  // A section whose error count rises opens, so the user sees what to fix; so does an added one, if asked.
  const now = Object.fromEntries(sections.map((s) => [s.id, s.errors ?? 0]));
  if (sections.length !== Object.keys(seen).length || sections.some((s) => now[s.id] !== seen[s.id])) {
    setSeen(now);
    const opening = sections.filter((s) => (s.errors ?? 0) > (seen[s.id] ?? (openAdded ? -1 : 0)));
    if (opening.length > 0 && !controlled) setInner(new Set([...inner, ...opening.map((s) => s.id)]));
  }
  const allOpen = sections.every((s) => open.has(s.id));
  const card = variant === 'card';
  if (sections.length === 0) return null;

  return (
    <div className="hs-accordion-block">
      {expandAll && (
        <div className="hs-accordion__tools">
          <Button
            label={allOpen ? 'Collapse all' : 'Expand all'}
            variant="ghost"
            size="sm"
            onClick={() => {
              setOpen(allOpen ? new Set() : new Set(sections.map((s) => s.id)));
            }}
          />
        </div>
      )}
      <div className={variant === 'plain' ? 'hs-accordion' : `hs-accordion hs-accordion--${variant}`}>
        {sections.map((s) => (
          <details
            key={s.id}
            className="hs-accordion__item"
            open={open.has(s.id)}
            onToggle={(e) => {
              const isOpen = e.currentTarget.open;
              if (isOpen === open.has(s.id)) return;
              const next = new Set(open);
              if (isOpen) next.add(s.id);
              else next.delete(s.id);
              setOpen(next);
            }}
          >
            <summary className="hs-accordion__summary">
              <NextIcon className="hs-icon hs-accordion__chevron" aria-hidden />
              <span className="hs-accordion__title">{s.title}</span>
              {card && s.tag && <span className="hs-accordion__tag">{s.tag}</span>}
              {(s.errors ?? 0) > 0 ? (
                <span className="hs-accordion__aside">
                  <span className="is-danger">
                    <AlertIcon className="hs-icon" aria-hidden />
                    {s.errors} {s.errors === 1 ? 'error' : 'errors'}
                  </span>
                </span>
              ) : card ? (
                (s.aside ?? s.description) && (
                  <span className="hs-accordion__aside">
                    {s.aside}
                    {s.aside && s.description && <span className="hs-accordion__sep" aria-hidden />}
                    {s.description}
                  </span>
                )
              ) : (
                s.aside && <span className="hs-accordion__aside">{s.aside}</span>
              )}
              {!card && s.description && <span className="hs-accordion__description">{s.description}</span>}
            </summary>
            <div className="hs-accordion__body">{s.children}</div>
          </details>
        ))}
      </div>
    </div>
  );
}
