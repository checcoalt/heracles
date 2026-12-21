import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, Navigate, useLocation, useNavigate, useParams } from 'react-router-dom';
import {
  Banner,
  Breadcrumb,
  Button,
  Drawer,
  EmptyState,
  InlineCode,
  Pager,
  MermaidDiagram,
  Prose,
  SearchResults,
  SectionNav,
  TableOfContents,
  TextField,
  useCurrentHeading,
  useToast,
  type SearchResultGroup,
} from '../../components';
import { CloseIcon, CopyIcon, DocsIcon, ExternalIcon, SearchIcon } from '../../icons';
import type { GuideIndex, GuidePageBody, GuidePageMeta, SearchSection } from '../../../build/guide/types';
import { hitCount, searchGuide, MIN_QUERY } from './search';
import './DocsPage.css';
import { usePageTitle } from '../../hooks/usePageTitle';
import { savedSingleKeyShortcuts } from '../../hooks/useSingleKeyShortcuts';
import { NoMatches } from '../../features/lists/NoMatches';

export interface DocsPageProps {
  guide: GuideIndex;
  /** Loads a page's text when it opens; each page is its own chunk. */
  loadPage: (slug: string) => Promise<GuidePageBody>;
  /** Loads the search sections, on the first search. */
  loadSearch: () => Promise<SearchSection[]>;
  /** Offers "Open on the web"; off on the public site itself. */
  webLink?: boolean;
}

/** Container widths, in rem, where the layout gains the contents column and the On this page column. */
const WITH_CONTENTS_REM = 48;
const WITH_TOC_REM = 72;
/** Search waits this long after the last key, and shows "Loading search" only after this delay. */
const DEBOUNCE_MS = 150;
const LOADING_NOTE_MS = 300;

type Layout = 'narrow' | 'medium' | 'wide';
type SearchStatus = 'idle' | 'loading' | 'ready' | 'failed';

/**
 * The layout for the width of an element, and the ref that names it: narrow (contents in a drawer),
 * medium, or wide. The ref is a callback, so the measuring starts when the element mounts, which
 * is after the first render when the route first redirects to a page.
 */
function useLayout(): [Layout, (el: HTMLElement | null) => void] {
  const [layout, setLayout] = useState<Layout>('wide');
  const [el, setEl] = useState<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (!el || typeof ResizeObserver === 'undefined') return;
    const measure = () => {
      // Zero before the first layout: keep the last layout rather than flash the narrow one.
      if (el.clientWidth === 0) return;
      // Read at each measure: the root size changes with the browser's text zoom.
      const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
      const w = el.clientWidth / rem;
      setLayout(w >= WITH_TOC_REM ? 'wide' : w >= WITH_CONTENTS_REM ? 'medium' : 'narrow');
    };
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    measure();
    return () => {
      observer.disconnect();
    };
  }, [el]);
  return [layout, setEl];
}

/** A router link with the given class, for Prose, Pager and SearchResults. */
const routerLink = ({
  href,
  className,
  children,
}: {
  href: string;
  className?: string;
  children: ReactNode;
}) => (
  <Link to={href} className={className}>
    {children}
  </Link>
);

/** Whether a key press comes from a place that takes text. */
const isEditable = (target: EventTarget | null) =>
  target instanceof HTMLElement &&
  (target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName));

type PageState =
  | { status: 'loading'; slug: string }
  | { status: 'ready'; slug: string; body: GuidePageBody }
  | { status: 'failed'; slug: string };

/**
 * The text of the page at `slug`, loaded once and kept for the visit, so going back shows it at
 * once. `retry` loads it again after a failure.
 */
function usePageBody(slug: string | undefined, loadPage: (slug: string) => Promise<GuidePageBody>) {
  const [bodies, setBodies] = useState<ReadonlyMap<string, GuidePageBody>>(new Map());
  // The failed load, by slug and attempt: a retry starts a new attempt, which shows as loading.
  const [failed, setFailed] = useState<{ slug: string; attempt: number } | null>(null);
  const [attempt, setAttempt] = useState(0);
  const loaded = slug ? bodies.get(slug) : undefined;
  useEffect(() => {
    if (!slug || loaded) return;
    let live = true;
    loadPage(slug).then(
      (body) => {
        setBodies((m) => new Map(m).set(slug, body));
      },
      () => {
        if (live) setFailed({ slug, attempt });
      },
    );
    return () => {
      live = false;
    };
  }, [slug, loaded, loadPage, attempt]);
  const retry = useCallback(() => {
    setAttempt((a) => a + 1);
  }, []);
  const state: PageState | null = !slug
    ? null
    : loaded
      ? { status: 'ready', slug, body: loaded }
      : failed?.slug === slug && failed.attempt === attempt
        ? { status: 'failed', slug }
        : { status: 'loading', slug };
  return [state, retry] as const;
}

/** Draws the documentation's `mermaid` code blocks; other languages stay code. */
const renderDiagrams = (lang: string, code: string) =>
  lang === 'mermaid' ? <MermaidDiagram source={code} /> : undefined;

/**
 * The documentation: contents by section, the page with its sections, and full-text search. It is
 * in the bundle, so the page works offline and with the backend down. The same component is the
 * public documentation site (see build/guide/site).
 */
export function DocsPage({ guide, loadPage, loadSearch, webLink = true }: DocsPageProps) {
  const params = useParams();
  // The page's address after /docs/: "modules/backend/api"; the static site may add a final "/".
  const slug = (params['*'] ?? params.slug ?? '').replace(/\/+$/, '') || undefined;
  const { hash } = useLocation();
  const navigate = useNavigate();
  const toast = useToast();
  const rootRef = useRef<HTMLDivElement>(null);
  const [layout, measureRoot] = useLayout();

  const order = useMemo(
    () => guide.sections.flatMap((s) => s.chapters.flatMap((c) => c.pages.map((p) => p.slug))),
    [guide],
  );
  const first = order[0];
  const page: GuidePageMeta | undefined = slug ? guide.pages[slug] : undefined;
  const [pageState, retryPage] = usePageBody(page ? slug : undefined, loadPage);
  const body = pageState?.status === 'ready' ? pageState.body : undefined;
  // "Loading the page" only when loading is slow: the slug that has waited past the delay.
  const [slowSlug, setSlowSlug] = useState<string | null>(null);
  const loadingSlug = pageState?.status === 'loading' ? pageState.slug : null;
  useEffect(() => {
    if (!loadingSlug) return;
    const t = window.setTimeout(() => {
      setSlowSlug(loadingSlug);
    }, LOADING_NOTE_MS);
    return () => {
      window.clearTimeout(t);
    };
  }, [loadingSlug]);
  const slowPage = loadingSlug !== null && slowSlug === loadingSlug;

  const [query, setQuery] = useState('');
  const [debounced, setDebounced] = useState('');
  const [status, setStatus] = useState<SearchStatus>('idle');
  const [sections, setSections] = useState<SearchSection[]>([]);
  const [slow, setSlow] = useState(false);
  const [contentsOpen, setContentsOpen] = useState(false);
  // The section the contents show: the current page's, until the reader picks another.
  const [pickedSection, setPickedSection] = useState<{ slug: string | undefined; title: string } | null>(
    null,
  );
  const savedScroll = useRef(0);
  const searching = debounced.trim().length >= MIN_QUERY;

  const fetchSearch = useCallback(() => {
    setStatus('loading');
    setSlow(false);
    loadSearch().then(
      (s) => {
        setSections(s);
        setStatus('ready');
      },
      () => {
        setStatus('failed');
      },
    );
  }, [loadSearch]);
  // Loads the index once; after a failure only Retry loads it again.
  const startSearch = useCallback(() => {
    if (status === 'idle') fetchSearch();
  }, [fetchSearch, status]);

  // Debounces the query.
  useEffect(() => {
    const t = window.setTimeout(() => {
      setDebounced(query);
    }, DEBOUNCE_MS);
    return () => {
      window.clearTimeout(t);
    };
  }, [query]);

  // "Loading search" only when loading is slow.
  useEffect(() => {
    if (status !== 'loading') return;
    const t = window.setTimeout(() => {
      setSlow(true);
    }, LOADING_NOTE_MS);
    return () => {
      window.clearTimeout(t);
    };
  }, [status]);

  // Remembers where the reader was when results replace the page, and returns there after.
  const wasSearching = useRef(false);
  useLayoutEffect(() => {
    if (searching && !wasSearching.current) savedScroll.current = window.scrollY;
    if (!searching && wasSearching.current) window.scrollTo(0, savedScroll.current);
    wasSearching.current = searching;
  }, [searching]);

  // "/" focuses the search from anywhere on the page unless single-key shortcuts are off.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        !savedSingleKeyShortcuts() ||
        e.key !== '/' ||
        e.ctrlKey ||
        e.metaKey ||
        e.altKey ||
        isEditable(e.target)
      )
        return;
      e.preventDefault();
      rootRef.current?.querySelector<HTMLInputElement>('input[type="search"]')?.focus();
    };
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
    };
  }, []);

  // Opens a page at its top, or at the section the address names. After a move inside the
  // guide, focus follows: on the title or the section, so keyboard and screen reader users start there.
  const firstOpen = useRef(true);
  useEffect(() => {
    // The headings exist once the text is in; until then the page waits at its top.
    if (searching || !body) return;
    const id = decodeURIComponent(hash.slice(1));
    const target = (id ? document.getElementById(id) : null) ?? document.getElementById('sc-docs-title');
    if (id && target) target.scrollIntoView();
    else window.scrollTo(0, 0);
    // Arriving is not a move inside the guide, and /docs redirecting to its first page is still
    // arriving: focus stays where the browser put it, so the skip link and the navigation come first.
    if (firstOpen.current) {
      if (slug) firstOpen.current = false;
      return;
    }
    if (target && !target.contains(document.activeElement)) {
      if (!target.hasAttribute('tabindex')) target.setAttribute('tabindex', '-1');
      target.focus({ preventScroll: true });
    }
  }, [slug, hash, searching, body]);

  usePageTitle(page?.title ?? '', 'Docs');

  const current = useCurrentHeading(
    useMemo(() => body?.headings.filter((h) => h.depth <= 3).map((h) => h.id) ?? [], [body]),
  );

  const clearSearch = () => {
    setQuery('');
    setDebounced('');
  };

  if (!slug && first) return <Navigate to={`/docs/${first}`} replace />;

  const pageSection = page?.section ?? guide.sections[0]?.title ?? '';
  const shownSection = pickedSection && pickedSection.slug === slug ? pickedSection.title : pageSection;
  const contentsItems = (guide.sections.find((s) => s.title === shownSection)?.chapters ?? []).flatMap((c) =>
    c.pages.map((p) => ({ id: p.slug, label: p.label, group: c.title })),
  );
  const openPage = (id: string) => {
    clearSearch();
    setContentsOpen(false);
    void navigate(`/docs/${id}`);
  };
  const contents = (
    <SectionNav
      label="Documentation contents"
      items={contentsItems}
      current={searching ? undefined : page?.slug}
      onSelect={openPage}
      header={
        guide.sections.length > 1 && (
          // The parts of the documentation, one per line so long names never truncate; the pressed
          // one is the part whose chapters the list below shows.
          <div className="sc-docs-parts" role="group" aria-label="Part of the documentation">
            {guide.sections.map((s) => (
              <button
                key={s.title}
                type="button"
                className="sc-docs-parts__item"
                aria-pressed={s.title === shownSection}
                onClick={() => {
                  setPickedSection({ slug, title: s.title });
                }}
              >
                {s.title}
              </button>
            ))}
          </div>
        )
      }
    />
  );

  const searchField = (
    <TextField
      label="Search the docs"
      type="search"
      autoComplete="off"
      placeholder="Words in titles and text"
      hint="Press / to search from anywhere on this page."
      prefix={<SearchIcon className="hs-icon" aria-hidden />}
      value={query}
      onFocus={startSearch}
      onChange={(e) => {
        setQuery(e.target.value);
        // The first character loads the index.
        if (e.target.value.trim() !== '') startSearch();
      }}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && query !== '') {
          e.preventDefault();
          clearSearch();
        }
      }}
    />
  );

  const results = searching ? searchGuide(sections, debounced) : [];
  const groups: SearchResultGroup[] = results.map((g) => ({
    id: g.slug,
    title: g.pageTitle,
    context: `in ${g.section}, ${g.chapter}`,
    hits: g.hits.map((h) => ({
      id: h.section.id ?? 'top',
      href: `/docs/${g.slug}${h.section.id ? `#${h.section.id}` : ''}`,
      heading: h.heading,
      snippet: h.snippet,
    })),
  }));
  const resultLink = ({
    href,
    className,
    children,
  }: {
    href: string;
    className: string;
    children: ReactNode;
  }) => (
    <Link to={href} className={className} onClick={clearSearch}>
      {children}
    </Link>
  );

  const searchView = (
    <div className="sc-docs-results">
      {status === 'failed' ? (
        <Banner
          tone="danger"
          title="Search is not available."
          live
          actions={<Button label="Retry" size="sm" onClick={fetchSearch} />}
        >
          The search index did not load. Reading and the contents still work.
        </Banner>
      ) : status !== 'ready' ? (
        <p className="sc-docs-note" role="status">
          {slow ? 'Loading search' : ''}
        </p>
      ) : groups.length === 0 ? (
        <NoMatches what="pages" query={debounced} onClear={clearSearch}>
          Check the spelling or try other words, such as the name of a page or a setting. Search covers the
          titles and the text of every page.
        </NoMatches>
      ) : (
        <>
          <div className="sc-docs-results__head">
            <h1 className="sc-docs-results__title">Results for &quot;{debounced.trim()}&quot;</h1>
            <p className="sc-docs-note" role="status">
              {`${String(hitCount(results))} ${hitCount(results) === 1 ? 'result' : 'results'} in ${String(groups.length)} ${groups.length === 1 ? 'page' : 'pages'}`}
            </p>
            <Button
              label={page ? `Back to ${page.title}` : 'Clear search'}
              variant="ghost"
              size="sm"
              onClick={clearSearch}
            />
          </div>
          <SearchResults groups={groups} renderLink={resultLink} />
        </>
      )}
    </div>
  );

  const index = page ? order.indexOf(page.slug) : -1;
  const target = (s: string | undefined) =>
    s && guide.pages[s] ? { href: `/docs/${s}`, label: guide.pages[s].title } : undefined;
  const sectionOf = (title: string) => guide.sections.find((s) => s.title === title);
  const sectionStart = (title: string) => sectionOf(title)?.chapters[0]?.pages[0]?.slug ?? '';
  const chapterStart = (section: string, title: string) =>
    sectionOf(section)?.chapters.find((c) => c.title === title)?.pages[0]?.slug ?? '';
  const toc = body?.headings.map((h) => ({ id: h.id, text: h.text, depth: h.depth })) ?? [];

  const crumbLink = ({
    href,
    className,
    title,
    children,
  }: {
    href: string;
    className: string;
    title: string;
    children: ReactNode;
  }) => (
    <Link to={href} className={className} title={title}>
      {children}
    </Link>
  );

  const crumbTrail = page
    ? [
        { label: 'Docs', href: '/docs' },
        ...(page.section !== page.title
          ? [{ label: page.section, href: `/docs/${sectionStart(page.section)}` }]
          : []),
        ...(page.chapter !== page.section && page.chapter !== page.title
          ? [{ label: page.chapter, href: `/docs/${chapterStart(page.section, page.chapter)}` }]
          : []),
      ]
    : [];

  const article = page ? (
    <article className="sc-docs-article" aria-labelledby="sc-docs-title">
      <Breadcrumb
        trail={crumbTrail}
        current={page.title}
        renderLink={crumbLink}
        onNavigate={(href) => {
          void navigate(href);
        }}
      />
      <h1 id="sc-docs-title" className="sc-docs-article__title" tabIndex={-1}>
        {page.title}
      </h1>
      {pageState?.status === 'failed' ? (
        <Banner
          tone="danger"
          title="This page did not load."
          live
          actions={<Button label="Retry" size="sm" onClick={retryPage} />}
        >
          The contents and the search still work.
        </Banner>
      ) : !body ? (
        <p className="sc-docs-note" role="status">
          {slowPage ? 'Loading the page' : ''}
        </p>
      ) : (
        <>
          {layout !== 'wide' && <TableOfContents items={toc} current={current} collapsible />}
          <Prose blocks={body.blocks} anchors renderLink={routerLink} renderCode={renderDiagrams} />
        </>
      )}
      <Pager previous={target(order[index - 1])} next={target(order[index + 1])} renderLink={routerLink} />
    </article>
  ) : (
    <>
      {/* The page keeps a level-1 heading for screen reader navigation. */}
      <h1 className="hs-visually-hidden">Docs</h1>
      <EmptyState
        icon={DocsIcon}
        title="This page is not in the documentation"
        actions={
          first ? (
            <Button
              label={`Go to ${guide.pages[first]?.title ?? 'the guide'}`}
              variant="primary"
              onClick={() => {
                openPage(first);
              }}
            />
          ) : undefined
        }
      >
        There is no page at <InlineCode>/docs/{slug}</InlineCode>. It may have been renamed. Search the docs
        or pick a page in the contents.
      </EmptyState>
    </>
  );

  return (
    <div
      ref={(el) => {
        rootRef.current = el;
        measureRoot(el);
      }}
      className={`sc-docs sc-docs--${layout}`}
    >
      <div className="sc-docs-bar">
        {layout === 'narrow' && (
          <Button
            label="Contents"
            icon={DocsIcon}
            className="sc-docs-bar__contents"
            aria-expanded={contentsOpen}
            onClick={() => {
              setContentsOpen(true);
            }}
          />
        )}
        <div className="sc-docs-bar__search" role="search" aria-label="Documentation">
          {searchField}
          {query !== '' && (
            <Button
              label="Clear search"
              variant="ghost"
              iconOnly
              icon={CloseIcon}
              className="sc-docs-bar__clear"
              onClick={clearSearch}
            />
          )}
        </div>
        {page && (
          <div className="sc-docs-bar__actions">
            <Button
              label="Copy link"
              variant="ghost"
              icon={CopyIcon}
              onClick={() => {
                navigator.clipboard.writeText(window.location.href).then(
                  () => {
                    toast({ tone: 'success', text: 'Link copied.' });
                  },
                  () => {
                    toast({
                      tone: 'danger',
                      text: 'Copying is blocked.',
                      detail: 'Copy the address from the browser bar.',
                    });
                  },
                );
              }}
            />
            {webLink && (
              <>
                <Button
                  label="Open on the web"
                  icon={ExternalIcon}
                  aria-describedby="sc-docs-web-note"
                  onClick={() => {
                    window.open(page.webUrl, '_blank', 'noopener');
                  }}
                />
                <span id="sc-docs-web-note" className="hs-visually-hidden">
                  Opens the documentation site in a new tab; needs internet.
                </span>
              </>
            )}
          </div>
        )}
      </div>
      <div className="sc-docs-body">
        {layout !== 'narrow' && <div className="sc-docs-contents">{contents}</div>}
        <div className="sc-docs-main">{searching ? searchView : article}</div>
        {layout === 'wide' && page && !searching && (
          <div className="sc-docs-toc">
            <TableOfContents items={toc} current={current} />
          </div>
        )}
      </div>
      {layout === 'narrow' && (
        <Drawer
          open={contentsOpen}
          title="Contents"
          onClose={() => {
            setContentsOpen(false);
          }}
          footer={(close) => <Button label="Close" onClick={close} />}
        >
          {contents}
        </Drawer>
      )}
    </div>
  );
}
