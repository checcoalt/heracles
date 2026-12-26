import { useLayoutEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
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
}

const Sep = () => <NextIcon className="hs-icon" aria-hidden />;

/**
 * Where a page sits. When the path does not fit, the levels from the second one on move into a
 * More menu, in order; the first level and the current page always stay.
 */
export function Breadcrumb({ trail, current }: BreadcrumbProps) {
  const navigate = useNavigate();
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
      // Names longer than their slot fade at the end, with the full name as their tooltip.
      for (const el of list.querySelectorAll<HTMLElement>('.hs-crumbs__link, .hs-crumbs__current')) {
        const long = el.scrollWidth > el.clientWidth + 1;
        el.classList.toggle('is-long', long);
        if (long) el.dataset.tip = el.textContent;
        else delete el.dataset.tip;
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
  const link = (c: Crumb) => (
    <Link className="hs-crumbs__link" to={c.href}>
      {c.label}
    </Link>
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
            entries={folded.map((c) => ({
              kind: 'item' as const,
              label: c.label,
              onSelect: () => {
                void navigate(c.href);
              },
            }))}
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
          <span className="hs-crumbs__current" aria-current="page">
            {current}
          </span>
        </li>
      </ol>
    </nav>
  );
}
