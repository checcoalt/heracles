import { useEffect, useState } from 'react';
import { ChevronDownIcon } from '../../icons';
import './TableOfContents.css';

export interface TocItem {
  id: string;
  text: string;
  /** 2 for a section, 3 and 4 for the parts inside it. */
  depth: 2 | 3 | 4;
}

export interface TableOfContentsProps {
  items: readonly TocItem[];
  /** The id of the section in view. */
  current?: string | undefined;
  /** "On this page" by default. */
  label?: string;
  /** A disclosure, closed at first, for a narrow column. */
  collapsible?: boolean;
  /** Shows sections down to this depth. */
  maxDepth?: 2 | 3 | 4;
}

/** The sections of a long page as links, the one in view marked; a disclosure where room is short. */
export function TableOfContents({
  items,
  current,
  label = 'On this page',
  collapsible = false,
  maxDepth = 3,
}: TableOfContentsProps) {
  const shown = items.filter((i) => i.depth <= maxDepth);
  if (shown.length === 0) return null;
  const list = (
    <ul className="hs-toc__list">
      {shown.map((item) => (
        <li key={item.id} className={`hs-toc__item hs-toc__item--${String(item.depth)}`}>
          <a
            className="hs-toc__link"
            href={`#${item.id}`}
            aria-current={item.id === current ? 'location' : undefined}
          >
            {item.text}
          </a>
        </li>
      ))}
    </ul>
  );
  if (collapsible) {
    return (
      <details className="hs-toc hs-toc--collapsible">
        <summary className="hs-toc__summary">
          {label}
          <ChevronDownIcon className="hs-icon hs-toc__chevron" aria-hidden />
        </summary>
        <nav aria-label={label}>{list}</nav>
      </details>
    );
  }
  return (
    <nav className="hs-toc" aria-label={label}>
      <p className="hs-toc__heading">{label}</p>
      {list}
    </nav>
  );
}

/**
 * The id of the last heading that has scrolled past the top quarter of the window; the first one
 * before any has. Undefined without IntersectionObserver.
 */
export function useCurrentHeading(ids: readonly string[]): string | undefined {
  const [current, setCurrent] = useState<string | undefined>(ids[0]);
  const key = ids.join(' ');
  useEffect(() => {
    if (typeof IntersectionObserver === 'undefined') return;
    const list = key === '' ? [] : key.split(' ');
    const elements = list
      .map((id) => document.getElementById(id))
      .filter((e): e is HTMLElement => e !== null);
    if (elements.length === 0) return;
    const pick = () => {
      const limit = window.innerHeight / 4;
      let found = list[0];
      for (const el of elements) if (el.getBoundingClientRect().top <= limit) found = el.id;
      setCurrent(found);
    };
    const observer = new IntersectionObserver(pick, { rootMargin: '0px 0px -75% 0px' });
    for (const el of elements) observer.observe(el);
    pick();
    return () => {
      observer.disconnect();
    };
  }, [key]);
  return current;
}
