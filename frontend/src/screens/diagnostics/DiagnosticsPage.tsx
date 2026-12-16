import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { Accordion, Banner, Button, CheckList, PageHeader, Skeleton, useToast } from '../../components';
import { RerunIcon } from '../../icons';
import { cpuStreak, HIGH_CPU_SAMPLES, split, toItem, verdictOf } from './diagnosis';
import { HostSection } from './HostSection';
import type { CheckLevel, CheckResult, HostUsage } from './types';
import './DiagnosticsPage.css';
import { errorMessage } from '../../format/errorMessage';
import { clock } from '../../format/clock';
import { LoadFailed } from '../../features/loading/LoadFailed';

/** The backend calls of the page; the route passes the real ones, stories and tests their own. */
export interface DiagnosticsPageProps {
  /** Runs every host check (DiagnosticsService.RunAll). */
  runAll: () => Promise<readonly CheckResult[]>;
  /** Runs one check again (DiagnosticsService.RunCheck). */
  runCheck: (id: string) => Promise<CheckResult>;
  /** Takes one host usage sample (HostUsageService.Sample); it blocks for the sample window. */
  sampleHost: () => Promise<HostUsage>;
}

/** The shortest gap between two host samples, so a fast answer never spins. */
const SAMPLE_GAP_MS = 1000;
/** The wait before sampling again after a failed sample. */
const RETRY_MS = 3000;
/** Placeholders show only when the first run takes longer than this. */
const SKELETON_AFTER_MS = 1000;
const ANCHOR = 'check-';
const PASSING = 'passing';
const WORD: Record<CheckLevel, string> = { ok: 'passed', warning: 'warning', error: 'failed', info: 'info' };

type Phase = 'loading' | 'ready' | 'backend';

/**
 * The Diagnostics page: whether this host can run scenarios, what blocks a deploy and the commands
 * that fix it, the host's CPU, memory and disk, and every check that passed.
 */
export function DiagnosticsPage({ runAll, runCheck, sampleHost }: DiagnosticsPageProps) {
  const toast = useToast();
  const { hash } = useLocation();
  const [results, setResults] = useState<readonly CheckResult[] | null>(null);
  const [phase, setPhase] = useState<Phase>('loading');
  const [failure, setFailure] = useState('');
  const [checkedAt, setCheckedAt] = useState<Date | null>(null);
  const [runFailed, setRunFailed] = useState<{ reason: string; asOf: Date }>();
  const [runningAll, setRunningAll] = useState(true);
  const [running, setRunning] = useState<ReadonlySet<string>>(new Set());
  const [announce, setAnnounce] = useState('');
  const [skeleton, setSkeleton] = useState(false);
  const [usage, setUsage] = useState<HostUsage | null>(null);
  const [cpuHighFor, setCpuHighFor] = useState(0);
  const [staleSince, setStaleSince] = useState<Date>();

  const lastRun = useRef(0);
  const resultsRef = useRef(results);
  const checkedAtRef = useRef(checkedAt);
  useEffect(() => {
    resultsRef.current = results;
    checkedAtRef.current = checkedAt;
  }, [results, checkedAt]);
  const verdictRef = useRef<HTMLDivElement>(null);
  const attentionRef = useRef<HTMLHeadingElement>(null);
  const refocus = useRef(false);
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

  // A check that passed on its re-run leaves Needs attention: focus goes to what replaces it.
  useEffect(() => {
    if (!refocus.current) return;
    refocus.current = false;
    (attentionRef.current ?? verdictRef.current)?.focus();
  }, [results]);

  // A link to one check (#check-kvm) brings it into view once the results are in.
  useEffect(() => {
    if (linked.current || results === null || !hash.startsWith(`#${ANCHOR}`)) return;
    linked.current = true;
    document.getElementById(hash.slice(1))?.scrollIntoView({ block: 'start' });
  }, [results, hash]);

  // Host usage, sample after sample, while the page is open and visible and the backend answers.
  const down = phase === 'backend';
  useEffect(() => {
    if (down) return;
    const live = { cancelled: false };
    const stopped = () => live.cancelled;
    let timer: number | undefined;
    let lastGood: Date | undefined;
    const next = (ms: number) => {
      timer = window.setTimeout(() => void tick(), ms);
    };
    const tick = async () => {
      if (stopped()) return;
      if (document.hidden) {
        next(SAMPLE_GAP_MS);
        return;
      }
      const started = Date.now();
      try {
        const u = await sampleHost();
        if (stopped()) return;
        lastGood = new Date();
        setUsage(u);
        setCpuHighFor((n) => cpuStreak(n, u));
        setStaleSince(undefined);
        next(Math.max(0, SAMPLE_GAP_MS - (Date.now() - started)));
      } catch {
        if (stopped()) return;
        if (lastGood) setStaleSince(lastGood);
        next(RETRY_MS);
      }
    };
    void tick();
    return () => {
      live.cancelled = true;
      window.clearTimeout(timer);
    };
  }, [sampleHost, down]);

  /** Runs one check again and puts its new outcome in place. */
  const rerun = async (id: string) => {
    const label = resultsRef.current?.find((r) => r.id === id)?.label ?? id;
    const wasFocused = document.activeElement?.closest(`#${ANCHOR}${id}`) != null;
    setRunning((s) => new Set([...s, id]));
    try {
      const r = await runCheck(id);
      if (wasFocused && (r.status === 'ok' || r.status === 'info')) refocus.current = true;
      setResults((cur) => cur?.map((x) => (x.id === id ? r : x)) ?? cur);
      setAnnounce(`${r.label}: ${WORD[r.status]}`);
    } catch (e) {
      toast({ tone: 'danger', text: `Could not run ${label} again.`, detail: errorMessage(e) });
    } finally {
      setRunning((s) => {
        const n = new Set(s);
        n.delete(id);
        return n;
      });
    }
  };
  const onRerun = (id: string) => {
    void rerun(id);
  };

  const groups = useMemo(() => (results ? split(results) : null), [results]);
  const verdict = useMemo(() => (results ? verdictOf(results) : null), [results]);
  const busy = (id: string) => runningAll || running.has(id);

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
      <div ref={verdictRef} tabIndex={-1} className="sc-diag-verdict">
        {verdict ? (
          <Banner tone={verdict.tone} title={verdict.title}>
            {verdict.text}
          </Banner>
        ) : (
          <Banner title="Checking the host.">It takes about a second. Nothing here changes the host.</Banner>
        )}
      </div>
      <HostSection
        usage={usage}
        cpuHigh={cpuHighFor >= HIGH_CPU_SAMPLES}
        disk={results?.find((r) => r.id === 'disk_space')}
        checking={results === null}
        staleSince={staleSince}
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
              <h2 id="sc-diag-attention" ref={attentionRef} tabIndex={-1} className="sc-diag-h2">
                Needs attention <span className="sc-diag-count">{groups.attention.length}</span>
              </h2>
              <CheckList
                items={groups.attention.map((r) => toItem(r, busy(r.id)))}
                onRerun={onRerun}
                idPrefix={ANCHOR}
              />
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
                      items={groups.passing.map((r) => toItem(r, busy(r.id)))}
                      density="compact"
                      onRerun={onRerun}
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
