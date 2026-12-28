import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useClampMark } from '../../hooks/useClampMark';
import type { IconComponent } from '../../icons';
import { isPlainClick } from '../plainClick';
import './SectionNav.css';

export interface SectionNavItem {
  id: string;
  label: string;
  icon?: IconComponent;
  /** A count beside the label, such as unsaved changes; zero or none shows nothing. */
  count?: number;
  /** Heading of the group the item belongs to; consecutive items with one heading share it. */
  group?: string;
  /** The page of the app it opens, as a link; without it the item is a button calling onSelect. */
  href?: string;
}

export interface SectionNavProps {
  /** Names the navigation for screen readers: "Settings sections", "Contents". */
  label: string;
  items: readonly SectionNavItem[];
  /** The id of the item in view; none while, for example, search results replace the sections. */
  current?: string | undefined;
  onSelect?: (id: string) => void;
  /** Words for a count: "2 unsaved". Default: the number alone. */
  countLabel?: (count: number) => string;
  /** Content above the list, such as a search field. */
  header?: ReactNode;
}

interface Group {
  heading: string | undefined;
  items: SectionNavItem[];
}

/** Splits the items into runs that share a heading, keeping their order. */
function groupItems(items: readonly SectionNavItem[]): Group[] {
  const groups: Group[] = [];
  for (const item of items) {
    const last = groups.at(-1);
    if (last && last.heading === item.group) last.items.push(item);
    else groups.push({ heading: item.group, items: [item] });
  }
  return groups;
}

/** An item's name; when it is cut, the whole name is its tooltip. */
function ItemLabel({ text }: { text: string }) {
  const ref = useClampMark<HTMLSpanElement>(text, text);
  return (
    <span className="hs-section-nav__label" ref={ref}>
      {text}
    </span>
  );
}

/** A vertical list of the sections of a page or a document, with the current one marked. */
export function SectionNav({
  label,
  items,
  current,
  onSelect,
  countLabel = String,
  header,
}: SectionNavProps) {
  return (
    <nav className="hs-section-nav" aria-label={label}>
      {header}
      {groupItems(items).map((g, gi) => (
        <div className="hs-section-nav__group" key={g.heading ?? `group-${String(gi)}`}>
          {g.heading && <p className="hs-overline">{g.heading}</p>}
          <ul className="hs-section-nav__list">
            {g.items.map((item) => {
              const Icon = item.icon;
              const isCurrent = item.id === current;
              const body = (
                <>
                  {Icon && <Icon className="hs-icon" aria-hidden />}
                  <ItemLabel text={item.label} />
                  {/* The space keeps the label and the count apart in the accessible name. */}
                  {item.count ? (
                    <>
                      {' '}
                      <span className="hs-section-nav__count">{countLabel(item.count)}</span>
                    </>
                  ) : null}
                </>
              );
              return (
                <li key={item.id}>
                  {item.href ? (
                    <Link
                      className="hs-item hs-section-nav__item"
                      to={item.href}
                      aria-current={isCurrent ? 'page' : undefined}
                      onClick={(e) => {
                        if (isPlainClick(e)) onSelect?.(item.id);
                      }}
                    >
                      {body}
                    </Link>
                  ) : (
                    <button
                      type="button"
                      className="hs-item hs-section-nav__item"
                      aria-current={isCurrent ? 'page' : undefined}
                      onClick={() => onSelect?.(item.id)}
                    >
                      {body}
                    </button>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </nav>
  );
}
