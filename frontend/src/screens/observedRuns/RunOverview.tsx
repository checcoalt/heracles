import { Link } from 'react-router-dom';
import { Banner, CodeBlock, Facts, Identifier, Tag, Timeline, formatFull } from '../../components';
import { formatBytes } from '../../format/bytes';
import { counted, durationText, outcomeOf, sdkSnippet, shortId, timelineOf } from './runs';
import type { ObservedRun } from './types';

export interface RunOverviewProps {
  run: ObservedRun;
  scenarioName: string;
  /** The number of files, once listed. */
  fileCount?: number | undefined;
  now: Date;
}

/** The sources a run deployed: the commit and whether the files matched it, or the tree alone. */
function SourceFact({ run }: { run: ObservedRun }) {
  const s = run.source;
  if (!s) return <span className="sc-runs-sub">Not identified; the notes say why</span>;
  return (
    <span className="sc-runs-named">
      {s.commit ? <Identifier value={`commit ${shortId(s.commit)}`} /> : null}
      <span className="sc-runs-meta">
        <span className="sc-runs-code sc-runs-sub">{`tree ${shortId(s.tree)}`}</span>
        {s.commit ? (
          <Tag
            label={s.clean ? 'Same as the commit' : 'Modified since the commit'}
            tone={s.clean ? 'muted' : 'warning'}
          />
        ) : (
          <Tag label="Not linked to a repository" tone="muted" />
        )}
      </span>
    </span>
  );
}

/** What happened in the run: its state, its facts, its timeline, what was not collected, the SDK. */
export function RunOverview({ run, scenarioName, fileCount, now }: RunOverviewProps) {
  const outcome = outcomeOf(run);
  const closed =
    run.closed !== undefined
      ? formatFull(new Date(run.closed))
      : run.inProgress
        ? 'Still recording'
        : 'Never: the backend stopped without closing it';
  return (
    <div className="sc-runs-overview">
      <div className="sc-runs-overview__grid">
        <div className="sc-runs-overview__col">
          {outcome === 'recording' && (
            <Banner title="Still recording.">
              The list refreshes every few seconds. A download now takes what is written so far. A recording
              run cannot be deleted: stop the scenario first.
            </Banner>
          )}
          {outcome === 'cut' && (
            <Banner tone="warning" title="This run was cut short.">
              The backend stopped without closing it, so there is no end time and every stream ends where
              writing stopped. What was written up to there is complete.
            </Banner>
          )}
          {run.truncated && (
            <Banner tone="warning" title="Recording stopped at the byte budget.">
              The run reached the observer&apos;s budget (max_run_bytes in Settings), so its streams end
              early; the scenario kept running.
            </Banner>
          )}
          <section className="sc-runs-section" aria-labelledby="run-facts">
            <h2 id="run-facts">Facts</h2>
            <Facts
              rows={[
                ['Run id', <Identifier key="id" value={run.runId} copy />],
                [
                  'Scenario',
                  <Link
                    key="sc"
                    className="sc-runs-link"
                    to={`/scenarios/${encodeURIComponent(run.scenarioId)}`}
                  >
                    {scenarioName}
                  </Link>,
                ],
                ['Started', formatFull(new Date(run.started))],
                ['Closed', closed],
                ['Duration', durationText(run, now)],
                ['Source', <SourceFact key="src" run={run} />],
                [
                  'Size',
                  fileCount === undefined
                    ? formatBytes(run.sizeBytes)
                    : `${formatBytes(run.sizeBytes)} in ${counted(fileCount, 'file')}`,
                ],
                ['Format', `Version ${String(run.formatVersion)}`],
              ]}
            />
          </section>
          {run.notes.length > 0 && (
            <section className="sc-runs-section" aria-labelledby="run-notes">
              <h2 id="run-notes">Not collected</h2>
              <ul className="sc-runs-list">
                {run.notes.map((n) => (
                  <li key={n}>{n}</li>
                ))}
              </ul>
            </section>
          )}
          <section className="sc-runs-section" aria-labelledby="run-sdk">
            <h2 id="run-sdk">Open it with the SDK</h2>
            <CodeBlock language="python" code={sdkSnippet(run)} />
            <p className="sc-runs-text sc-runs-sub">
              {'On the machine that runs the backend, the run is in '}
              <span className="sc-runs-code">{`~/.heracles/scenarios/${run.scenarioId}/observed/${run.runId}`}</span>
              .
            </p>
          </section>
        </div>
        <section className="sc-runs-section" aria-labelledby="run-timeline">
          <h2 id="run-timeline">Timeline</h2>
          <Timeline label="Run timeline" events={timelineOf(run)} />
        </section>
      </div>
    </div>
  );
}
