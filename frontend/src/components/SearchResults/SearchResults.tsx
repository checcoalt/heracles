import type { ReactNode } from 'react';
import './SearchResults.css';

/** A run of text, marked when it matches the search. */
export interface TextRun {
  text: string;
  mark: boolean;
}

export interface SearchResultHit {
  id: string;
  href: string;
  heading: readonly TextRun[];
  snippet: readonly TextRun[];
}

/** The hits inside one place, such as one page of a guide. */
export interface SearchResultGroup {
  id: string;
  title: string;
  /** Where the place sits: "in Running". */
  context?: string;
  hits: readonly SearchResultHit[];
}

export interface SearchResultsProps {
  groups: readonly SearchResultGroup[];
  /** Renders a link inside the app, such as a router Link; a plain anchor otherwise. */
  renderLink?: (link: { href: string; className: string; children: ReactNode }) => ReactNode;
}

/** Text with its matches marked. */
function Runs({ runs }: { runs: readonly TextRun[] }) {
  return (
    <>
      {runs.map((r, i) =>
        r.mark ? (
          <mark key={i} className="hs-results__mark">
            {r.text}
          </mark>
        ) : (
          r.text
        ),
      )}
    </>
  );
}

/** Search results grouped by where they are, each a link with its heading and a snippet, matches marked. */
export function SearchResults({ groups, renderLink }: SearchResultsProps) {
  return (
    <div className="hs-results">
      {groups.map((g) => (
        <section key={g.id} className="hs-results__group" aria-labelledby={`hs-results-${g.id}`}>
          <h2 id={`hs-results-${g.id}`} className="hs-results__title">
            {g.title}
            {g.context && (
              <>
                {' '}
                <span className="hs-results__context">{g.context}</span>
              </>
            )}
          </h2>
          <ul className="hs-results__list">
            {g.hits.map((h) => {
              const className = 'hs-item hs-results__hit';
              const children = (
                <>
                  <span className="hs-results__heading">
                    <Runs runs={h.heading} />
                  </span>{' '}
                  {h.snippet.length > 0 && (
                    <span className="hs-results__snippet">
                      <Runs runs={h.snippet} />
                    </span>
                  )}
                </>
              );
              return (
                <li key={h.id}>
                  {renderLink ? (
                    renderLink({ href: h.href, className, children })
                  ) : (
                    <a href={h.href} className={className}>
                      {children}
                    </a>
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      ))}
    </div>
  );
}
