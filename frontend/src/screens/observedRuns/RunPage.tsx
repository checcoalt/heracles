import { downloading } from '../../format/downloading';
import { count } from '../../format/plural';
import { useCallback, useMemo, useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import {
  Banner,
  Breadcrumb,
  Button,
  ButtonLink,
  EmptyState,
  PageHeader,
  Skeleton,
  Tabs,
  useToast,
  type TabItem,
} from '../../components';
import { formatBytes } from '../../format/bytes';
import { CopyIcon, DownloadIcon, LogIcon, TrashIcon } from '../../icons';
import { DeleteRunsDialog } from './dialogs';
import { OutcomeTags } from './ObservedRunsPage';
import { RunConversation } from './RunConversation';
import { RunFiles } from './RunFiles';
import { RunModelCalls } from './RunModelCalls';
import { RunOverview } from './RunOverview';
import { actorsOf, archiveName, startedText } from './runs';
import { KNOWN_FORMAT, type ObservedRun, type RunRef, type RunWithFiles, type ScenarioRef } from './types';
import './ObservedRunsPage.css';
import { useCopy } from '../../hooks/useCopy';
import { useResource } from '../../hooks/useResource';
import { LoadFailed, StaleNotice } from '../../features/loading/LoadFailed';

export interface RunPageProps {
  /** The run to show; read from the route when left out. */
  scenarioId?: string;
  runId?: string;
  /** Reads the run and its files (GetObservedRun); null when it does not exist. */
  loadRun: (ref: RunRef) => Promise<RunWithFiles | null>;
  /** Reads one file from a byte on (DownloadObservedFile), for the model calls of an actor. */
  readFrom: (ref: RunRef, path: string, offset: number) => Promise<Uint8Array>;
  /** Starts the browser's download of one file. */
  downloadFile: (ref: RunRef, path: string) => void;
  /** Starts the browser's download of the run as a tar.gz. */
  downloadRun: (ref: RunRef) => void;
  /** Deletes the run (DeleteObservedRuns) and gives the bytes freed. */
  deleteRuns: (refs: readonly RunRef[]) => Promise<number>;
  scenarios: readonly ScenarioRef[];
  /** How often the run and its files refresh while the run is recording. */
  pollMs?: number;
}

type Tab = 'overview' | 'files' | 'model' | 'conversation';

/**
 * One observed run: what happened (facts, timeline, notes, the SDK), its files by kind and, for a
 * run with actor nodes, their conversations and their model calls. It downloads whole or file by file, and deletes.
 */
export function RunPage(props: RunPageProps) {
  const params = useParams();
  const scenarioId = props.scenarioId ?? params.scenario ?? '';
  const runId = props.runId ?? params.run ?? '';
  const { loadRun, readFrom, downloadFile, downloadRun, deleteRuns, scenarios, pollMs = 5000 } = props;
  const ref = useMemo(() => ({ scenarioId, runId }), [scenarioId, runId]);
  const toast = useToast();
  const copy = useCopy();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const [deleting, setDeleting] = useState(false);
  const now = new Date();
  const scenarioName = scenarios.find((s) => s.id === scenarioId)?.name ?? scenarioId;

  // A recording run grows: it is read again every few seconds while the page is seen.
  const load = useCallback(() => loadRun(ref), [loadRun, ref]);
  const { data, status, failure, stale, refreshing, reload } = useResource(
    load,
    pollMs,
    (d) => d?.run.inProgress ?? false,
  );

  const saveFile = (path: string) => {
    const name = path.split('/').pop() ?? path;
    downloadFile(ref, path);
    toast({ text: downloading(name) });
  };

  const readOn = useCallback((path: string, offset: number) => readFrom(ref, path, offset), [readFrom, ref]);

  const remove = async (targets: readonly ObservedRun[]) => {
    let freed: number;
    try {
      freed = await deleteRuns(targets.map(({ scenarioId: s, runId: r }) => ({ scenarioId: s, runId: r })));
    } catch (e) {
      // Some of its files may be gone
      reload();
      throw e;
    }
    toast({
      tone: 'success',
      text: `Deleted run ${runId}.`,
      detail: `${formatBytes(freed)} freed.`,
    });
    void navigate('/observed-runs');
  };

  const trail = [{ label: 'Observed runs', href: '/observed-runs' }];

  if (status === 'failed') {
    return (
      <div className="hs-page">
        <Breadcrumb trail={trail} current={runId} />
        <PageHeader title="Observed run" />
        <LoadFailed what="the run" reason={failure} onRetry={reload} />
      </div>
    );
  }

  if (data === undefined) {
    return (
      <div className="hs-page" aria-busy="true">
        <Breadcrumb trail={trail} current={runId} />
        <PageHeader title="Observed run" summary="Reading the run." />
        <Skeleton width={0.5} />
        <Skeleton width={0.8} />
        <Skeleton width={0.65} />
      </div>
    );
  }

  if (data === null) {
    return (
      <div className="hs-page">
        <Breadcrumb trail={trail} current={runId} />
        <PageHeader title="Observed run" />
        <EmptyState
          icon={LogIcon}
          title="This run does not exist"
          actions={<ButtonLink label="All observed runs" to="/observed-runs" variant="primary" />}
        >
          {`No run ${runId} in ${scenarioName}. It may have been deleted.`}
        </EmptyState>
      </div>
    );
  }

  const { run, files } = data;
  const actors = actorsOf(files);
  const unreadable =
    run.loadError ??
    (run.formatVersion === KNOWN_FORMAT
      ? undefined
      : `Recorded in format ${String(run.formatVersion)}; this version reads ${String(KNOWN_FORMAT)}`);
  const tabParam = search.get('tab');
  const tab: Tab =
    tabParam === 'files' || ((tabParam === 'model' || tabParam === 'conversation') && actors.length > 0)
      ? tabParam
      : unreadable
        ? 'files'
        : 'overview';
  const select = (id: string) => {
    setSearch(id === 'overview' ? {} : { tab: id }, { replace: true });
  };

  const tabs: TabItem[] = [
    // What a run recorded about itself is all the overview shows.
    ...(unreadable
      ? []
      : [
          {
            id: 'overview',
            label: 'Overview',
            panel: <RunOverview run={run} scenarioName={scenarioName} fileCount={files.length} now={now} />,
          },
        ]),
    {
      id: 'files',
      label: 'Files',
      count: files.length,
      panel: <RunFiles files={files} onDownload={saveFile} />,
    },
    ...(actors.length > 0
      ? [
          {
            id: 'conversation',
            label: 'Conversation',
            panel: (
              <RunConversation run={run} actors={actors} read={readOn} visible={tab === 'conversation'} />
            ),
          },
          {
            id: 'model',
            label: 'Model calls',
            panel: (
              <RunModelCalls
                run={run}
                actors={actors}
                read={readOn}
                sizeOf={(path) => files.find((f) => f.path === path)?.sizeBytes}
                onDownload={saveFile}
                onCopy={(id) => {
                  copy(id, `Copied ${id}.`, 'Select the call id and press Ctrl+C.');
                }}
              />
            ),
          },
        ]
      : []),
  ];

  return (
    <div className="hs-page">
      <div className="sc-runs-head">
        <Breadcrumb trail={trail} current={runId} />
        <PageHeader
          title={`${scenarioName}, ${startedText(run)}`}
          summary={
            actors.length > 0
              ? `Run ${run.runId}, ${count(actors.length, 'actor')}: ${actors.join(', ')}`
              : `Run ${run.runId}`
          }
          actions={
            <>
              <Button
                label="Delete"
                icon={TrashIcon}
                {...(run.inProgress
                  ? { disabledReason: 'Still recording. Stop the scenario to delete it.' }
                  : {})}
                onClick={() => {
                  setDeleting(true);
                }}
              />
              <Button
                label="Copy run id"
                icon={CopyIcon}
                onClick={() => {
                  copy(run.runId, `Copied ${run.runId}.`, 'Select the run id and press Ctrl+C.');
                }}
              />
              <Button
                label="Download run"
                variant="primary"
                icon={DownloadIcon}
                onClick={() => {
                  downloadRun(run);
                  toast({ text: downloading(archiveName(run)) });
                }}
              />
            </>
          }
        />
        <OutcomeTags run={run} />
      </div>
      {stale && (
        <StaleNotice
          what="the run"
          asOf={stale.asOf}
          reason={stale.reason}
          onRetry={reload}
          refreshing={refreshing}
        />
      )}
      {unreadable && (
        <Banner tone="warning" title="What this run recorded about itself cannot be read.">
          {`${unreadable}. The files are listed, and download.`}
        </Banner>
      )}
      <Tabs label="Run views" tabs={tabs} selected={tab} onSelect={select} />
      {deleting && (
        <DeleteRunsDialog
          open
          onClose={() => {
            setDeleting(false);
          }}
          runs={[run]}
          nameOf={() => scenarioName}
          onConfirm={remove}
        />
      )}
    </div>
  );
}
