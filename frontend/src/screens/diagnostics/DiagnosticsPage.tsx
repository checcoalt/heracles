import { useEffect, useMemo, useRef, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { Accordion, Banner, Button, CheckList, PageHeader, Skeleton } from '../../components';
import { RerunIcon } from '../../icons';
import { cpuStreak, HIGH_CPU_SAMPLES, split, toItem, verdictOf } from './diagnosis';
import { HostSection } from './HostSection';
import type { CheckResult } from '../../features/diagnostics/types';
import { useResource } from '../../hooks/useResource';
import { useSlow } from '../../hooks/useSlow';
import { useSampled, type Sample } from '../../hooks/useSampled';
import type { HostUsage } from '../../features/hostUsage/types';
import './DiagnosticsPage.css';
import { clock } from '../../format/clock';
import { LoadFailed, StaleNotice } from '../../features/loading/LoadFailed';

/** The backend calls of the page; the route passes the real ones, stories and tests their own. */
export interface DiagnosticsPageProps {
  /** Runs every host check (DiagnosticsService.RunAll). */
  runAll: () => Promise<readonly CheckResult[]>;
  /** Takes one host usage sample (HostUsageService.Sample); it blocks for the sample window. */
  sampleHost: Sample<HostUsage>;
}

const ANCHOR = 'check-';
const PASSING = 'passing';

/**
 * The Diagnostics page: whether this host can run scenarios, what blocks a deploy and the commands
 * that fix it, the host's CPU, memory and disk, and every check that passed.
 */
export function DiagnosticsPage({ runAll, sampleHost }: DiagnosticsPageProps) {
  const { hash } = useLocation();
  const checks = useResource(runAll);
  const { data: results, stale, reload } = checks;
  const running = checks.status === 'loading' || checks.refreshing;
  const down = checks.status === 'failed';
  const slow = useSlow(checks.status === 'loading');
  const [cpuHighFor, setCpuHighFor] = useState(0);
  const linked = useRef(false);

  // A link to one check (#check-kvm) brings it into view once the results are in.
  useEffect(() => {
    if (linked.current || !results || !hash.startsWith(`#${ANCHOR}`)) return;
    linked.current = true;
    document.getElementById(hash.slice(1))?.scrollIntoView({ block: 'start' });
  }, [results, hash]);

  // Host usage while the page is open and the backend answers, with how long the CPU has been high.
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
        checks.asOf
          ? `Can this host run scenarios? Checked ${clock(checks.asOf)}.`
          : 'Can this host run scenarios?'
      }
      actions={!down && <Button label="Re-run all" icon={RerunIcon} busy={running} onClick={reload} />}
    />
  );

  if (down) {
    return (
      <div className="hs-page">
        {header}
        <LoadFailed what="the host checks" reason={checks.failure} onRetry={reload} />
      </div>
    );
  }

  const passingHere =
    hash.startsWith(`#${ANCHOR}`) && groups?.passing.some((r) => `#${ANCHOR}${r.id}` === hash);
  return (
    <div className="hs-page">
      {header}
      <p className="hs-visually-hidden" role="status">
        {verdict?.title}
      </p>
      {stale && (
        <StaleNotice
          what="the results"
          asOf={stale.asOf}
          reason={stale.reason}
          refreshing={checks.refreshing}
          onRetry={reload}
        />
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
        slow && (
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
              <CheckList items={groups.attention.map((r) => toItem(r, running))} idPrefix={ANCHOR} />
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
                      items={groups.passing.map((r) => toItem(r, running))}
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
