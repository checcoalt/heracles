import { ToastProvider, TooltipLayer } from '../components';
import { usePageScroll } from '../hooks/usePageScroll';
import { ExternalIcon } from '../icons';
import { DocsRoute } from '../screens/docs/DocsRoute';
import './DocsSite.css';

/** The repository the site documents. */
const REPO_URL = 'https://github.com/checcoalt/heracles';

/** The public site's frame: a top bar with the name and the repository, then the Docs page. */
export function DocsSite() {
  usePageScroll();
  return (
    <ToastProvider>
      <a className="sc-site-skip" href="#sc-site-main">
        Skip to the documentation
      </a>
      <header className="sc-site-bar">
        <p className="sc-site-bar__name">
          Heracles <span className="sc-site-bar__part">Documentation</span>
        </p>
        <a className="sc-site-bar__repo" href={REPO_URL} target="_blank" rel="noopener">
          Source on GitHub
          <ExternalIcon className="hs-icon" aria-hidden />
          <span className="hs-visually-hidden"> (opens in a new tab)</span>
        </a>
      </header>
      <main id="sc-site-main" className="sc-site-main">
        <DocsRoute webLink={false} />
      </main>
      <TooltipLayer />
    </ToastProvider>
  );
}
