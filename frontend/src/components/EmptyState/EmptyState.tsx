import type { ReactNode } from 'react';
import type { IconComponent } from '../../icons';
import './EmptyState.css';

export interface EmptyStateProps {
  icon: IconComponent;
  title: string;
  /** Why it is empty and what to do. */
  children?: ReactNode;
  /** The way forward: a primary action on first use, Clear filter on no results, Retry on error. */
  actions?: ReactNode;
  tone?: 'neutral' | 'danger';
  /** A smaller form, inside a table, a panel or a card. */
  compact?: boolean;
}

/**
 * One message in place of content that is missing (first use), filtered out (no results) or
 * failed (error). It always says what to do next.
 */
export function EmptyState({
  icon: Icon,
  title,
  children,
  actions,
  tone = 'neutral',
  compact = false,
}: EmptyStateProps) {
  const classes = ['hs-empty', compact && 'hs-empty--compact', tone === 'danger' && 'hs-empty--danger']
    .filter(Boolean)
    .join(' ');
  return (
    <div className={classes}>
      <Icon className="hs-icon" aria-hidden />
      <p className="hs-empty__title">{title}</p>
      {children && <p>{children}</p>}
      {actions && <div className="hs-empty__actions">{actions}</div>}
    </div>
  );
}

export interface SkeletonProps {
  /** Width as a share of the container, from 0 to 1. */
  width?: number;
}

/** A placeholder shape, shown only when content takes longer than about a second. */
export function Skeleton({ width = 1 }: SkeletonProps) {
  const share = Number.isFinite(width) ? Math.min(1, Math.max(0, width)) : 1;
  return (
    <span className="hs-skeleton" style={{ width: `${String(Math.round(share * 100))}%` }} aria-hidden />
  );
}
