import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import {
  Accordion,
  Banner,
  Button,
  Dialog,
  EmptyState,
  FilterBar,
  Menu,
  MultiCombobox,
  PageHeader,
  Progress,
  SegmentedControl,
  Skeleton,
  Steps,
  useToast,
  type AccordionSection,
  type ActiveFilter,
  type StepItem,
} from '../../components';
import { RestoreIcon, TutorialsIcon } from '../../icons';
import { countDone, nextChapter, readingState } from './catalog';
import { allTopics, filterChapters, isUnfiltered, type ProgressFilter } from './filterChapters';
import { useTutorialProgress, type ProgressStorage } from './progress';
import type { ChapterProgress, TutorialSectionMeta } from './types';
import { useResource } from '../../hooks/useResource';
import './TutorialsPage.css';
import { joinList, splitList, useQueryFilters } from '../../hooks/useQueryFilters';
import { LoadFailed } from '../../features/loading/LoadFailed';
import { NoMatches } from '../../features/lists/NoMatches';

const PROGRESS_FILTERS: readonly { value: ProgressFilter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'not-done', label: 'Not done' },
  { value: 'done', label: 'Done' },
];

export interface TutorialsPageProps {
  /** Loads the catalog (TutorialService.ListTutorials). */
  load: () => Promise<TutorialSectionMeta[]>;
  /** Where progress is kept; the browser's localStorage by default. */
  storage?: ProgressStorage;
}

/** The filters as the address holds them, and the values the progress control accepts. */
const NO_FILTERS = { q: '', topics: '', progress: 'all' };
const ALLOWED = { progress: ['all', 'not-done', 'done'] };

/**
 * The tutorials landing: every section as a drop-down holding its chapters as a path. The section
 * of the chapter in progress opens on arrival; a search or a filter opens the sections it matches.
 */
export function TutorialsPage({ load, storage }: TutorialsPageProps) {
  const catalog = useResource(load);
  const sections = catalog.data;
  const failure = catalog.status === 'failed' ? catalog.failure : undefined;
  const progress = useTutorialProgress(storage);
  // The filters live in the address, so a reload, Back or a shared link shows the same list.
  const [query, setQuery] = useQueryFilters(NO_FILTERS, ALLOWED);
  const search = query.q;
  const topics = useMemo(() => splitList(query.topics), [query.topics]);
  const progressFilter = query.progress as ProgressFilter;
  const setSearch = (q: string) => {
    setQuery({ q });
  };
  const setTopics = (next: readonly string[]) => {
    setQuery({ topics: joinList(next) });
  };
  const setProgressFilter = (next: ProgressFilter) => {
    setQuery({ progress: next });
  };
  const [confirmReset, setConfirmReset] = useState(false);
  const toast = useToast();

  const filter = { search, topics, progress: progressFilter };
  const filtered = sections ? filterChapters(sections, filter, progress.chapters) : [];
  const total = sections?.reduce((n, s) => n + s.chapters.length, 0) ?? 0;

  const clearAll = () => {
    setQuery(NO_FILTERS);
  };
  const active: ActiveFilter[] = [
    ...topics.map((t) => ({
      id: `topic-${t}`,
      kind: 'Topic',
      label: t,
      onRemove: () => {
        setTopics(topics.filter((x) => x !== t));
      },
    })),
    ...(progressFilter === 'all'
      ? []
      : [
          {
            id: 'progress',
            kind: 'Progress',
            label: PROGRESS_FILTERS.find((p) => p.value === progressFilter)?.label ?? '',
            onRemove: () => {
              setProgressFilter('all');
            },
          },
        ]),
  ];

  const reset = () => {
    progress.reset();
    setConfirmReset(false);
    toast({ tone: 'success', text: 'Progress reset', detail: 'Every chapter reads Not started again.' });
  };

  return (
    <div className="hs-page">
      <PageHeader
        title="Tutorials"
        summary={
          sections
            ? `${String(total)} chapters in ${String(sections.length)} sections. Most come with a scenario you can try yourself.`
            : undefined
        }
        actions={
          sections && (
            <Menu
              label="More actions"
              iconOnly
              entries={[
                {
                  kind: 'item',
                  label: 'Reset progress',
                  icon: RestoreIcon,
                  danger: true,
                  description: 'Forget which chapters you opened and finished.',
                  onSelect: () => {
                    setConfirmReset(true);
                  },
                },
              ]}
            />
          )
        }
      />

      {/* Storage blocked or corrupt: the pages work, progress only lasts for this visit. */}
      {!progress.available && (
        <Banner tone="info" title="Progress is not saved in this browser">
          The browser blocks local storage, or what it held could not be read. Chapters you open or finish are
          remembered until you close this tab.
        </Banner>
      )}

      {failure && <LoadFailed what="the tutorials" reason={failure} onRetry={catalog.reload} />}

      {!failure && !sections && <LandingSkeleton />}

      {sections?.length === 0 && (
        <EmptyState icon={TutorialsIcon} title="No tutorials installed">
          The tutorials folder has no chapters. Reinstall Heracles, or check the tutorials path in
          config.toml.
        </EmptyState>
      )}

      {sections && sections.length > 0 && (
        <>
          <FilterBar
            label="Filter chapters"
            search={search}
            onSearch={setSearch}
            searchLabel="Search chapters"
            searchPlaceholder="Search titles and topics"
            filters={
              <>
                <MultiCombobox
                  label="Topics"
                  noun="topic"
                  options={allTopics(sections).map((t) => ({ id: t, label: t }))}
                  values={topics}
                  onChange={setTopics}
                  showChosen={false}
                />
                <SegmentedControl
                  label="Progress"
                  segments={PROGRESS_FILTERS}
                  value={progressFilter}
                  onChange={(v) => {
                    setProgressFilter(v as ProgressFilter);
                  }}
                />
              </>
            }
            active={active}
            onClearAll={clearAll}
            shown={filtered.reduce((n, s) => n + s.chapters.length, 0)}
            total={total}
            noun="chapter"
          />
          <Overall sections={sections} progress={progress.chapters} />
          {filtered.length === 0 ? (
            <NoMatches what="chapters" onClear={clearAll} />
          ) : (
            <SectionList
              sections={filtered}
              all={sections}
              filtered={!isUnfiltered(filter)}
              progress={progress.chapters}
              openSections={progress.openSections}
              onOpenChange={progress.setOpenSections}
            />
          )}
        </>
      )}

      <Dialog
        open={confirmReset}
        onClose={() => {
          setConfirmReset(false);
        }}
        title="Reset your progress?"
        size="sm"
        footer={(close) => (
          <>
            <Button label="Cancel" variant="ghost" onClick={close} />
            <Button label="Reset progress" variant="danger" onClick={reset} />
          </>
        )}
      >
        <p>
          Every chapter goes back to Not started, in this browser only. Scenarios you created from the
          chapters stay.
        </p>
      </Dialog>
    </div>
  );
}

/** The bar of chapters done across the whole catalog. */
function Overall({
  sections,
  progress,
}: {
  sections: readonly TutorialSectionMeta[];
  progress: Readonly<Record<string, ChapterProgress>>;
}) {
  const chapters = sections.flatMap((s) => s.chapters);
  const done = countDone(chapters, progress);
  return (
    <div className="sc-tut-overall">
      <Progress
        label="Your progress"
        value={done / chapters.length}
        valueText={`${String(done)} of ${String(chapters.length)} chapters done`}
        tone={done === chapters.length ? 'success' : 'neutral'}
      />
    </div>
  );
}

interface SectionListProps {
  /** The sections to show, with only the chapters that match. */
  sections: readonly TutorialSectionMeta[];
  /** The whole catalog, for the section counts and the chapter to continue. */
  all: readonly TutorialSectionMeta[];
  /** A search or filter is in effect: every section shown is open. */
  filtered: boolean;
  progress: Readonly<Record<string, ChapterProgress>>;
  openSections: readonly string[] | undefined;
  onOpenChange: (ids: string[]) => void;
}

/** The sections as one accordion, each holding its chapters as a path. */
function SectionList({ sections, all, filtered, progress, openSections, onOpenChange }: SectionListProps) {
  const navigate = useNavigate();
  // On arrival: the sections the reader left open, else the one with the chapter to continue.
  const continueIn =
    all.find((s) => s.chapters.some((c) => readingState(progress[c.slug]) === 'current')) ??
    all.find((s) => countDone(s.chapters, progress) < s.chapters.length) ??
    all[0];
  const remembered = openSections ?? (continueIn ? [continueIn.id] : []);
  const open = filtered ? sections.map((s) => s.id) : remembered;

  const items: AccordionSection[] = sections.map((s) => {
    const full = all.find((x) => x.id === s.id) ?? s;
    const done = countDone(full.chapters, progress);
    const next = nextChapter(full.chapters, progress);
    const started = next !== undefined && progress[next.slug]?.opened !== undefined;
    const steps: StepItem[] = s.chapters.map((c) => {
      const number = full.chapters.findIndex((x) => x.slug === c.slug) + 1;
      const state = readingState(progress[c.slug]);
      const isNext = c.slug === next?.slug;
      return {
        id: c.slug,
        title: (
          <Link className="sc-tut-step-link" to={`/tutorials/${c.slug}`}>
            {number}. {c.title}
          </Link>
        ),
        state,
        detail: c.subtitle,
        ...(c.minutes !== undefined && { time: `${String(c.minutes)} min` }),
        // Only the chapter in progress offers a way back in; the titles are the way to start.
        ...(isNext &&
          state === 'current' && {
            actions: (
              <Button
                label="Continue this chapter"
                size="sm"
                variant="primary"
                onClick={() => {
                  void navigate(`/tutorials/${c.slug}`);
                }}
              />
            ),
          }),
      };
    });
    return {
      id: s.id,
      title: s.title,
      description: (
        <>
          <span className="sc-tut-section-text">{s.description}</span>
          <span className="sc-tut-section-next">
            {!next ? 'All chapters done' : `${started ? 'In progress' : 'Next'}: ${next.title}`}
          </span>
        </>
      ),
      aside: (
        <span className="sc-tut-section-count">
          <Progress
            compact
            label={`${s.title} progress`}
            value={done / full.chapters.length}
            valueText={`${String(done)} of ${String(full.chapters.length)} done`}
            tone="success"
          />
        </span>
      ),
      children: <Steps label={`${s.title} chapters`} variant="path" steps={steps} />,
    };
  });

  // While a search decides what is open, the reader's own choice is not overwritten.
  return filtered ? (
    <Accordion variant="section" sections={items} open={open} />
  ) : (
    <Accordion variant="section" sections={items} open={open} onOpenChange={onOpenChange} />
  );
}

/** Placeholders shaped like the bar, the filters and five closed sections. */
function LandingSkeleton() {
  return (
    <div className="sc-tut-skeleton" role="status" aria-busy="true" aria-label="Loading the tutorials">
      <Skeleton width={0.4} />
      <Skeleton width={1} />
      {[0.5, 0.35, 0.45, 0.3, 0.4].map((w, i) => (
        <div key={i} className="sc-tut-skeleton__section">
          <Skeleton width={w} />
          <Skeleton width={0.8} />
        </div>
      ))}
    </div>
  );
}
