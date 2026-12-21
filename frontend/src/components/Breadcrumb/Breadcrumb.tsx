import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { NextIcon } from '../../icons';
import { Menu } from '../Menu';
import './Breadcrumb.css';

export interface Crumb {
  label: string;
  href: string;
}

export interface BreadcrumbProps {
  /** The levels above the current page, from the top. */
  trail: readonly Crumb[];
  /** The current page: not a link. */
  current: string;
  /** Renders a link inside the app, such as a router Link; a plain anchor otherwise. */
  renderLink?: (link: { href: string; className: string; title: string; children: ReactNode }) => ReactNode;
  /** Runs when a folded crumb is picked from the More menu, for client-side navigation. */
  onNavigate?: (href: string) => void;
}

const Sep = () => <NextIcon className="hs-icon" aria-hidden />;

/**
 * Where a page sits. When the path does not fit, the levels from the second one on move into a
 * More menu, in order; the first level and the current page always stay.
 */
export function Breadcrumb({ trail, current, renderLink, onNavigate }: BreadcrumbProps) {
  const [hidden, setHidden] = useState(0);
  const navRef = useRef<HTMLElement>(null);

  useLayoutEffect(() => {
    const nav = navRef.current;
    const list = nav?.firstElementChild;
    if (!nav || !(list instanceof HTMLElement)) return;
    const measure = () => {
      // Show every level, then hide from the second one on until the path fits.
      const items = [...list.querySelectorAll<HTMLElement>('[data-crumb]')];
      const more = list.querySelector<HTMLElement>('[data-crumb-more]');
      for (const i of items) i.hidden = false;
      if (more) more.hidden = true;
      // While measuring the current page keeps its width, so levels fold before it shrinks.
      list.classList.add('is-measuring');
      let n = 0;
      while (list.scrollWidth > list.clientWidth && n < items.length) {
        const item = items[n];
        if (item) item.hidden = true;
        if (more) more.hidden = false;
        n += 1;
      }
      list.classList.remove('is-measuring');
      // Names longer than their slot fade at the end and keep the full name as a title.
      for (const el of list.querySelectorAll<HTMLElement>('.hs-crumbs__link, .hs-crumbs__current')) {
        el.classList.toggle('is-long', el.scrollWidth > el.clientWidth + 1);
      }
      setHidden(n);
    };
    const ro = new ResizeObserver(measure);
    ro.observe(nav);
    measure();
    return () => {
      ro.disconnect();
    };
  }, [trail, current]);

  const [first, ...rest] = trail;
  const folded = rest.slice(0, hidden);
  const link = (c: Crumb) =>
    renderLink ? (
      renderLink({ href: c.href, className: 'hs-crumbs__link', title: c.label, children: c.label })
    ) : (
      <a className="hs-crumbs__link" href={c.href} title={c.label}>
        {c.label}
      </a>
    );
  return (
    <nav className="hs-crumbs" aria-label="Breadcrumb" ref={navRef}>
      <ol className="hs-crumbs__list">
        {first && (
          <li className="hs-crumbs__item">
            {link(first)}
            <Sep />
          </li>
        )}
        <li className="hs-crumbs__item" data-crumb-more hidden={folded.length === 0}>
          <Menu
            label="Show more levels"
            iconOnly
            variant="ghost"
            size="sm"
            entries={folded.map((c) =>
              onNavigate
                ? {
                    kind: 'item' as const,
                    label: c.label,
                    onSelect: () => {
                      onNavigate(c.href);
                    },
                  }
                : { kind: 'item' as const, label: c.label, href: c.href },
            )}
          />
          <Sep />
        </li>
        {rest.map((c, i) => (
          <li
            key={`${c.href}-${c.label}-${String(i)}`}
            className="hs-crumbs__item"
            data-crumb
            hidden={i < hidden}
          >
            {link(c)}
            <Sep />
          </li>
        ))}
        <li className="hs-crumbs__item">
          <span className="hs-crumbs__current" aria-current="page" title={current}>
            {current}
          </span>
        </li>
      </ol>
    </nav>
  );
}
