import guide, { loaders } from 'virtual:heracles-guide';
import type { GuidePageBody } from '../../../build/guide/types';
import { DocsPage } from './DocsPage';

/** Loads the search sections on demand, so the page itself stays small. */
const loadSearch = () => import('virtual:heracles-guide-search').then((m) => m.default);

/** Loads a page's text: each page is its own chunk. */
const loadPage = async (slug: string): Promise<GuidePageBody> => {
  const load = loaders[slug];
  if (!load) throw new Error(`no page ${slug}`);
  return (await load()).default;
};

export interface DocsRouteProps {
  /** Offers "Open on the web"; off on the public site itself. */
  webLink?: boolean;
}

/** The /docs route: the documentation compiled into the bundle, read without the backend. */
export function DocsRoute({ webLink = true }: DocsRouteProps) {
  return <DocsPage guide={guide} loadPage={loadPage} loadSearch={loadSearch} webLink={webLink} />;
}
