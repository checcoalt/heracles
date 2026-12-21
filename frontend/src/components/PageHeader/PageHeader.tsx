import { type ReactNode } from 'react';
import './PageHeader.css';
import { usePageTitle } from '../../hooks/usePageTitle';

export interface PageHeaderProps {
  /** The page's one h1, and the browser tab's title ("Scenarios - Heracles"). */
  title: string;
  /** Prepends "Error: " to the browser tab title after a failed submission. */
  hasError?: boolean;
  /** One line under the title that sums up the page: "47 scenarios, 2 running". */
  summary?: ReactNode;
  /** The page's actions, primary last; they wrap under the title when room runs out. */
  actions?: ReactNode;
}

/** The top of a page: its title, a one-line summary and its actions. */
export function PageHeader({ title, hasError = false, summary, actions }: PageHeaderProps) {
  usePageTitle(hasError ? `Error: ${title}` : title);
  return (
    <header className="hs-page-header">
      <div className="hs-page-header__text">
        <h1 className="hs-page-header__title">{title}</h1>
        {summary && <p className="hs-page-header__summary">{summary}</p>}
      </div>
      {actions && <div className="hs-page-header__actions">{actions}</div>}
    </header>
  );
}
