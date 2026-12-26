import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { Accordion, Banner, Button, CheckList, PageHeader, Skeleton } from '../../components';
import { RerunIcon } from '../../icons';
import { cpuStreak, HIGH_CPU_SAMPLES, split, toItem, verdictOf } from './diagnosis';
import { HostSection } from './HostSection';
import type { CheckResult } from '../../features/diagnostics/types';
import { useSampled, type Sample } from '../../hooks/useSampled';
import type { HostUsage } from '../../features/hostUsage/types';
import './DiagnosticsPage.css';
import { errorMessage } from '../../format/errorMessage';
import { clock } from '../../format/clock';
import { LoadFailed } from '../../features/loading/LoadFailed';

/** The backend calls of the page; the route passes the real ones, stories and tests their own. */
export interface DiagnosticsPageProps {
  /** Runs every host check (DiagnosticsService.RunAll). */
  runAll: () => Promise<readonly CheckResult[]>;
  /** Takes one host usage sample (HostUsageService.Sample); it blocks for the sample window. */
  sampleHost: Sample<HostUsage>;
}

/** Placeholders show only when the first run takes longer than this. */
const SKELETON_AFTER_MS = 1000;
const ANCHOR = 'check-';
const PASSING = 'passing';

type Phase = 'loading' | 'ready' | 'backend';

/**
 * The Diagnostics page: whether this host can run scenarios, what blocks a deploy and the commands
 * that fix it, the host's CPU, memory and disk, and every check that passed.
 */
export function DiagnosticsPage({ runAll, sampleHost }: DiagnosticsPageProps) {
  const { hash } = useLocation();
  const [results, setResults] = useState<readonly CheckResult[] | null>(null);
  const [phase, setPhase] = useState<Phase>('loading');
  const [failure, setFailure] = useState('');
  const [checkedAt, setCheckedAt] = useState<Date | null>(null);
  const [runFailed, setRunFailed] = useState<{ reason: string; asOf: Date }>();
  const [runningAll, setRunningAll] = useState(true);
  const [announce, setAnnounce] = useState('');
  const [skeleton, setSkeleton] = useState(false);
  const [cpuHighFor, setCpuHighFor] = useState(0);

  const lastRun = useRef(0);
  const resultsRef = useRef(results);
  const checkedAtRef = useRef(checkedAt);
  useEffect(() => {
    resultsRef.current = results;
    checkedAtRef.current = checkedAt;
  }, [results, checkedAt]);
  const linked = useRef(false);

  /**
   * Runs every check; only the newest run is applied, so a slow one never wins. The caller marks
   * the run as started (`startRun`), so the first run needs no state change of its own.
   */
  const runAllChecks = useCallback(async () => {
    lastRun.current += 1;
    const mine = lastRun.current;
    try {
      const next = await runAll();
      if (mine !== lastRun.current) return;
      setResults(next);
      setPhase('ready');
      setCheckedAt(new Date());
      setAnnounce(verdictOf(next).title);
    } catch (e) {
      if (mine !== lastRun.current) return;
      const asOf = checkedAtRef.current;
      if (resultsRef.current !== null && asOf) setRunFailed({ reason: errorMessage(e), asOf });
      else {
        setFailure(errorMessage(e));
        setPhase('backend');
      }
    } finally {
      if (mine === lastRun.current) setRunningAll(false);
    }
  }, [runAll]);

  /** Re-run all and Retry: marks the run as started, then runs it. */
  const startRun = () => {
    setRunningAll(true);
    setRunFailed(undefined);
    if (resultsRef.current === null) setPhase('loading');
    void runAllChecks();
  };

  // The first run, as soon as the page is up; later ones come from Re-run all and Retry.
  useEffect(() => {
    const t = window.setTimeout(() => void runAllChecks(), 0);
    return () => {
      window.clearTimeout(t);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Placeholders only when the first run is slow.
  useEffect(() => {
    if (results !== null) return;
    const t = window.setTimeout(() => {
      setSkeleton(true);
    }, SKELETON_AFTER_MS);
    return () => {
      window.clearTimeout(t);
    };
  }, [results]);

  // A link to one check (#check-kvm) brings it into view once the results are in.
  useEffect(() => {
    if (linked.current || results === null || !hash.startsWith(`#${ANCHOR}`)) return;
    linked.current = true;
    document.getElementById(hash.slice(1))?.scrollIntoView({ block: 'start' });
  }, [results, hash]);

  // Host usage while the page is open and the backend answers, with how long the CPU has been high.
  const down = phase === 'backend';
  const { value: usage, readAt, state } = useSampled(sampleHost, !down);
  const [counted, setCounted] = useState(usage);
  if (usage && usage !== counted) {
    setCounted(usage);
    setCpuHighFor(cpuStreak(cpuHighFor, usage));
  }

  const groups = useMemo(() => (results ? split(results) : null), [results]);
  const verdict = useMemo(() => (results ? verdictOf(results) : null), [results]);

  const header = (
    <PageHeader
      title="Diagnostics"
      summary={
        checkedAt && !down
          ? `Can this host run scenarios? Checked ${clock(checkedAt)}.`
          : 'Can this host run scenarios?'
      }
      actions={!down && <Button label="Re-run all" icon={RerunIcon} busy={runningAll} onClick={startRun} />}
    />
  );

  if (down) {
    return (
      <div className="hs-page">
        {header}
        <LoadFailed what="the host checks" reason={failure} onRetry={startRun} />
      </div>
    );
  }

  const passingHere =
    hash.startsWith(`#${ANCHOR}`) && groups?.passing.some((r) => `#${ANCHOR}${r.id}` === hash);
  return (
    <div className="hs-page">
      {header}
      <p className="hs-visually-hidden" role="status">
        {announce}
      </p>
      {runFailed && (
        <Banner
          tone="warning"
          title="The checks did not run."
          live
          actions={<Button label="Retry" size="sm" onClick={startRun} />}
        >
          {`${runFailed.reason} The results below are from ${clock(runFailed.asOf)}.`}
        </Banner>
      )}
      {verdict ? (
        <Banner tone={verdict.tone} title={verdict.title}>
          {verdict.text}
        </Banner>
      ) : (
        <Banner title="Checking the host.">It takes a few seconds. Nothing here changes the host.</Banner>
      )}
      <HostSection
        usage={usage}
        cpuHigh={cpuHighFor >= HIGH_CPU_SAMPLES}
        failed={state === 'failed'}
        readAt={readAt}
      />
      {groups === null ? (
        skeleton && (
          <section className="sc-diag-group" aria-label="Checks" aria-busy="true">
            <ul className="sc-diag-skeleton">
              {Array.from({ length: 8 }, (_, i) => (
                <li key={i}>
                  <Skeleton width={0.8} />
                  <Skeleton width={0.6 + ((i * 13) % 30) / 100} />
                  <Skeleton width={0.4 + ((i * 17) % 45) / 100} />
                </li>
              ))}
            </ul>
          </section>
        )
      ) : (
        <>
          {groups.attention.length > 0 && (
            <section className="sc-diag-group" aria-labelledby="sc-diag-attention">
              <h2 id="sc-diag-attention" className="sc-diag-h2">
                Needs attention <span className="sc-diag-count">{groups.attention.length}</span>
              </h2>
              <CheckList items={groups.attention.map((r) => toItem(r, runningAll))} idPrefix={ANCHOR} />
            </section>
          )}
          {groups.passing.length > 0 && (
            <Accordion
              defaultOpen={passingHere ? [PASSING] : []}
              sections={[
                {
                  id: PASSING,
                  title: 'Passing and informational',
                  aside: `${String(groups.passing.length)} checks`,
                  children: (
                    <CheckList
                      items={groups.passing.map((r) => toItem(r, runningAll))}
                      density="compact"
                      idPrefix={ANCHOR}
                    />
                  ),
                },
              ]}
            />
          )}
        </>
      )}
    </div>
  );
}
