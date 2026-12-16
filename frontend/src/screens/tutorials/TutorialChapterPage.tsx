import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import {
  Breadcrumb,
  Button,
  EmptyState,
  PageHeader,
  Pager,
  Prose,
  Skeleton,
  TableOfContents,
  Tag,
  parseMarkdown,
  useCurrentHeading,
  useToast,
  type ProseDocument,
} from '../../components';
import { CheckIcon, TutorialsIcon } from '../../icons';
import { flattenCatalog, readingMinutes, readingState, templateIds } from './catalog';
import { ChapterDiagram } from './ChapterDiagram';
import { useTutorialProgress, type ProgressStorage } from './progress';
import { TryItCard } from './TryItCard';
import { TryItDialog } from './TryItDialog';
import type { CatalogChapter, ChapterContent, TutorialSectionMeta, TutorialTemplate } from './types';
import { LoadFailed } from '../../features/loading/LoadFailed';
import { useResource } from '../../hooks/useResource';
import './TutorialsPage.css';

/** The fence a diagram image becomes, so Prose hands it to renderCode. */
const DIAGRAM_LANG = 'tutorial-diagram';

/**
 * Turns each `![alt](file.svg)` into a fenced block carrying the file and the text, so the
 * diagram is placed inline (its colors follow the theme) rather than as an image file.
 */
function inlineDiagrams(markdown: string): string {
  return markdown.replace(
    /^!\[([^\]]*)\]\(([\w.-]+\.svg)\)$/gm,
    (_m, alt: string, file: string) => `\`\`\`${DIAGRAM_LANG}\n${file}\n${alt}\n\`\`\``,
  );
}

export interface TutorialChapterPageProps {
  /** The chapter; the route's :slug by default. */
  slug?: string;
  /** Loads the catalog (TutorialService.ListTutorials). */
  loadCatalog: () => Promise<TutorialSectionMeta[]>;
  /** One chapter's Markdown and the diagrams it cites (GetChapterImages). */
  loadChapter: (sectionId: string, slug: string) => Promise<ChapterContent>;
  /** What a Try it card shows of a template (TutorialService.GetTemplate). */
  loadTemplate: (id: string) => Promise<TutorialTemplate>;
  /** Creates a scenario from a template (CreateScenario with a template); rejects with the reason. */
  create: (s: { id: string; name: string; templateId: string }) => Promise<void>;
  /** Ids of the user's scenarios, so Try it proposes a free one. */
  taken: ReadonlySet<string>;
  storage?: ProgressStorage;
}

interface Loaded {
  chapter: CatalogChapter;
  content: ChapterContent;
  doc: ProseDocument;
}

/**
 * One chapter: the Markdown as prose with its diagrams and Try it cards, and on wide windows a
 * side panel with the scenario and the contents. Opening it marks it opened; the end of the page
 * marks it done and leads to the next chapter.
 */
export function TutorialChapterPage(props: TutorialChapterPageProps) {
  const params = useParams();
  const slug = props.slug ?? params.slug ?? '';
  // Keyed by the chapter, so moving to the next one starts from its own loading state.
  return <Chapter key={slug} {...props} slug={slug} />;
}

/** One chapter, loaded and shown; a new chapter is a new instance. */
function Chapter({
  slug,
  loadCatalog,
  loadChapter,
  loadTemplate,
  create,
  taken,
  storage,
}: TutorialChapterPageProps & { slug: string }) {
  const [trying, setTrying] = useState<TutorialTemplate>();
  const progress = useTutorialProgress(storage);
  const { markOpened } = progress;
  const navigate = useNavigate();
  const toast = useToast();

  // undefined: the catalog has no such chapter.
  const load = useCallback(async (): Promise<Loaded | undefined> => {
    const chapter = flattenCatalog(await loadCatalog()).find((c) => c.slug === slug);
    if (!chapter) return undefined;
    const content = await loadChapter(chapter.sectionId, slug);
    return { chapter, content, doc: parseMarkdown(inlineDiagrams(content.markdown)) };
  }, [slug, loadCatalog, loadChapter]);
  const state = useResource(load);

  // Opening a chapter is what moves it to In progress.
  const ready = state.status === 'ready' && state.data !== undefined;
  useEffect(() => {
    if (ready) markOpened(slug);
  }, [ready, slug, markOpened]);

  const crumbs = [{ label: 'Tutorials', href: '/tutorials' }];
  if (state.status === 'loading') {
    return (
      <div className="hs-page" role="status" aria-busy="true" aria-label="Loading the chapter">
        <Skeleton width={0.2} />
        <Skeleton width={0.5} />
        <Skeleton width={1} />
        <Skeleton width={0.9} />
        <Skeleton width={0.95} />
      </div>
    );
  }
  if (state.status === 'ready' && !state.data) {
    return (
      <div className="hs-page">
        <Breadcrumb trail={crumbs} current="Chapter not found" />
        <PageHeader title="Chapter not found" />
        <EmptyState
          icon={TutorialsIcon}
          title={`There is no chapter called ${slug}`}
          actions={<Button label="All tutorials" onClick={() => void navigate('/tutorials')} />}
        >
          It may have been renamed in a newer version of the tutorials.
        </EmptyState>
      </div>
    );
  }
  if (state.status === 'failed') {
    return (
      <div className="hs-page">
        <Breadcrumb trail={crumbs} current="Chapter" />
        <PageHeader title="Could not open the chapter" />
        <LoadFailed what="the chapter" reason={state.failure} onRetry={state.reload} />
      </div>
    );
  }

  if (!state.data) return null;
  const { chapter, content, doc } = state.data;
  const done = readingState(progress.chapters[chapter.slug]) === 'done';
  const setDone = (value: boolean) => {
    progress.setDone(chapter.slug, value);
    if (value) {
      toast({
        tone: 'success',
        text: `${chapter.title} marked as done`,
        action: {
          label: 'Undo',
          onClick: () => {
            progress.setDone(chapter.slug, false);
          },
        },
      });
    }
  };

  return (
    <div className="hs-page">
      <Breadcrumb trail={crumbs} current={chapter.title} />
      <PageHeader
        title={chapter.title}
        summary={`${chapter.sectionTitle}, chapter ${String(chapter.number)} of ${String(chapter.ofTotal)}. ${String(readingMinutes(content.markdown))} min read.`}
        actions={done ? <Tag label="Done" tone="success" icon={CheckIcon} /> : undefined}
      />
      <p className="sc-tut-subtitle">{chapter.subtitle}</p>
      {!progress.available && (
        <p className="sc-tut-note">
          Progress is not saved in this browser: it lasts until you close this tab.
        </p>
      )}
      <ChapterBody doc={doc} images={content.images} loadTemplate={loadTemplate} onTry={setTrying} />
      <ChapterEnd chapter={chapter} done={done} onDone={setDone} />
      {trying && (
        <TryItDialog
          open
          template={trying}
          taken={taken}
          create={create}
          onClose={() => {
            setTrying(undefined);
          }}
          onCreated={(id) => {
            setTrying(undefined);
            void navigate(`/scenarios/${id}`, {
              state: { from: { label: chapter.title, href: `/tutorials/${chapter.slug}` } },
            });
          }}
        />
      )}
    </div>
  );
}

interface ChapterBodyProps {
  doc: ProseDocument;
  images: Readonly<Record<string, string>>;
  loadTemplate: (id: string) => Promise<TutorialTemplate>;
  onTry: (t: TutorialTemplate) => void;
}

/** The prose column and, when there is room, the side panel with the scenario and the contents. */
function ChapterBody({ doc, images, loadTemplate, onTry }: ChapterBodyProps) {
  const toc = useMemo(() => doc.headings.filter((h) => h.depth === 2), [doc]);
  const current = useCurrentHeading(toc.map((h) => h.id));
  const firstTemplate = useMemo(() => {
    const block = doc.blocks.find((b) => b.type === 'code' && b.lang === 'heracles-scenario');
    return block?.type === 'code'
      ? templateIds(`\`\`\`heracles-scenario\n${block.value}\n\`\`\`\n`)[0]
      : undefined;
  }, [doc]);

  const renderCode = (lang: string, code: string) => {
    if (lang === 'heracles-scenario') {
      const id = templateIds(`\`\`\`heracles-scenario\n${code}\n\`\`\`\n`)[0];
      return id ? <TryItCard templateId={id} loadTemplate={loadTemplate} onTry={onTry} /> : undefined;
    }
    if (lang === DIAGRAM_LANG) {
      const [file = '', alt = 'Diagram'] = code.split('\n');
      const svg = images[file];
      return svg ? (
        <ChapterDiagram svg={svg} alt={alt} />
      ) : (
        <p className="sc-tut-note">Diagram {file} is missing.</p>
      );
    }
    return undefined;
  };

  return (
    <div className="sc-tut-chapter">
      <div className="sc-tut-chapter__grid">
        {/* Narrow: the contents as a closed disclosure above the prose. */}
        <div className="sc-tut-chapter__toc-narrow">
          <TableOfContents items={toc} current={current} collapsible />
        </div>
        <article className="sc-tut-chapter__prose">
          <Prose
            blocks={doc.blocks}
            anchors
            renderCode={renderCode}
            renderLink={({ href, children }) => <Link to={href}>{children}</Link>}
          />
        </article>
        {/* Wide: the scenario repeated short, then the contents following the scroll. */}
        <aside className="sc-tut-chapter__side" aria-label="Chapter tools">
          {firstTemplate && (
            <TryItCard compact templateId={firstTemplate} loadTemplate={loadTemplate} onTry={onTry} />
          )}
          <TableOfContents items={toc} current={current} />
        </aside>
      </div>
    </div>
  );
}

interface ChapterEndProps {
  chapter: CatalogChapter;
  done: boolean;
  onDone: (done: boolean) => void;
}

/** The end of a chapter: mark it done (or not), then the chapters before and after. */
function ChapterEnd({ chapter, done, onDone }: ChapterEndProps) {
  return (
    <footer className="sc-tut-end">
      <div className="sc-tut-end__done">
        {done ? (
          <>
            <span className="sc-tut-end__state">
              <CheckIcon className="hs-icon" aria-hidden /> You finished this chapter.
            </span>
            <Button
              label="Mark as not done"
              variant="ghost"
              onClick={() => {
                onDone(false);
              }}
            />
          </>
        ) : (
          <Button
            label="Mark as done"
            variant="primary"
            icon={CheckIcon}
            onClick={() => {
              onDone(true);
            }}
          />
        )}
      </div>
      <Pager
        label="Other chapters"
        previous={chapter.prev && { href: `/tutorials/${chapter.prev.slug}`, label: chapter.prev.title }}
        next={chapter.next && { href: `/tutorials/${chapter.next.slug}`, label: chapter.next.title }}
        renderLink={({ href, className, children }) => (
          <Link className={className} to={href}>
            {children}
          </Link>
        )}
      />
    </footer>
  );
}
