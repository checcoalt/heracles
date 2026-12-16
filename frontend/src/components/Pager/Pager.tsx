import type { ReactNode } from 'react';
import { NextIcon, PrevIcon } from '../../icons';
import './Pager.css';

export interface PagerTarget {
  href: string;
  label: string;
}

export interface PagerProps {
  previous?: PagerTarget | undefined;
  next?: PagerTarget | undefined;
  /** Renders a link inside the app, such as a router Link; a plain anchor otherwise. */
  renderLink?: (link: { href: string; className: string; children: ReactNode }) => ReactNode;
  /** Names the navigation: "Previous and next page". */
  label?: string;
}

/** Links to the page before and the page after, at the end of a page in a sequence. */
export function Pager({ previous, next, renderLink, label = 'Previous and next page' }: PagerProps) {
  if (!previous && !next) return null;
  const link = (target: PagerTarget, kind: 'previous' | 'next') => {
    const Icon = kind === 'previous' ? PrevIcon : NextIcon;
    const children = (
      <>
        <span className="hs-pager__kind">
          {kind === 'previous' && <Icon className="hs-icon" aria-hidden />}
          {kind === 'previous' ? 'Previous' : 'Next'}
          {kind === 'next' && <Icon className="hs-icon" aria-hidden />}
        </span>{' '}
        <span className="hs-pager__label">{target.label}</span>
      </>
    );
    const className = `hs-pager__link hs-pager__link--${kind}`;
    return renderLink ? (
      renderLink({ href: target.href, className, children })
    ) : (
      <a href={target.href} className={className}>
        {children}
      </a>
    );
  };
  return (
    <nav className="hs-pager" aria-label={label}>
      {previous ? link(previous, 'previous') : <span />}
      {next ? link(next, 'next') : <span />}
    </nav>
  );
}
