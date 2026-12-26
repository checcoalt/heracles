import { count } from '../../format/plural';
import { useCallback, useMemo, useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import {
  Banner,
  Breadcrumb,
  Button,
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
import { DownloadList, useRunDownloads, type DownloadRun } from './downloads';
import { OutcomeTags } from './ObservedRunsPage';
import { RunConversation } from './RunConversation';
import { RunFiles } from './RunFiles';
import { RunModelCalls } from './RunModelCalls';
import { RunOverview } from './RunOverview';
import { startedText } from './runs';
import { KNOWN_FORMAT, type ObservedRun, type RunRef, type RunWithFiles, type ScenarioRef } from './types';
import './ObservedRunsPage.css';
import { errorMessage } from '../../format/errorMessage';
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
  /** Saves one file (DownloadObservedFile). */
  downloadFile: (ref: RunRef, path: string) => Promise<void>;
  /** Streams the run as a tar.gz (DownloadObservedRun). */
  downloadRun: DownloadRun;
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
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const [deleting, setDeleting] = useState(false);
  const { downloads, start, cancel } = useRunDownloads(downloadRun);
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
    downloadFile(ref, path)
      .then(() => {
        toast({ tone: 'success', text: `Downloaded ${name}.` });
      })
      .catch((e: unknown) => {
        toast({ tone: 'danger', text: `Could not download ${name}.`, detail: errorMessage(e) });
      });
  };

  const copy = (text: string, what: string) => {
    void navigator.clipboard
      .writeText(text)
      .then(() => {
        toast({ text: `Copied ${text}.` });
      })
      .catch(() => {
        toast({
          tone: 'danger',
          text: `Could not copy the ${what}.`,
          detail: 'The browser refused the clipboard.',
        });
      });
  };

  const readOn = useCallback((path: string, offset: number) => readFrom(ref, path, offset), [readFrom, ref]);

  const remove = async (targets: readonly ObservedRun[]) => {
    const freed = await deleteRuns(
      targets.map(({ scenarioId: s, runId: r }) => ({ scenarioId: s, runId: r })),
    );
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
          actions={
            <Button
              label="All observed runs"
              variant="primary"
              onClick={() => {
                void navigate('/observed-runs');
              }}
            />
          }
        >
          {`No run ${runId} in ${scenarioName}. It may have been deleted.`}
        </EmptyState>
      </div>
    );
  }

  const { run, files } = data;
  const unreadable =
    run.loadError ??
    (run.formatVersion === KNOWN_FORMAT
      ? undefined
      : `Recorded in format ${String(run.formatVersion)}; this version reads ${String(KNOWN_FORMAT)}`);
  const tabParam = search.get('tab');
  const tab: Tab =
    tabParam === 'files' || ((tabParam === 'model' || tabParam === 'conversation') && run.actors.length > 0)
      ? tabParam
      : unreadable
        ? 'files'
        : 'overview';
  const select = (id: string) => {
    setSearch(id === 'overview' ? {} : { tab: id }, { replace: true });
  };

  const tabs: TabItem[] = [
    {
      id: 'overview',
      label: 'Overview',
      ...(unreadable && { disabledReason: 'The record of the run cannot be read.' }),
      panel: <RunOverview run={run} scenarioName={scenarioName} fileCount={files.length} now={now} />,
    },
    {
      id: 'files',
      label: 'Files',
      count: files.length,
      panel: <RunFiles files={files} onDownload={saveFile} />,
    },
    ...(run.actors.length > 0
      ? [
          {
            id: 'conversation',
            label: 'Conversation',
            panel: <RunConversation run={run} read={readOn} visible={tab === 'conversation'} />,
          },
          {
            id: 'model',
            label: 'Model calls',
            panel: (
              <RunModelCalls
                run={run}
                read={readOn}
                sizeOf={(path) => files.find((f) => f.path === path)?.sizeBytes}
                onDownload={saveFile}
                onCopy={(id) => {
                  copy(id, 'call id');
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
            run.actors.length > 0
              ? `Run ${run.runId}, ${count(run.actors.length, 'actor')}: ${run.actors.join(', ')}`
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
                  copy(run.runId, 'run id');
                }}
              />
              <Button
                label="Download run"
                variant="primary"
                icon={DownloadIcon}
                onClick={() => {
                  start(run);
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
      <DownloadList downloads={downloads} onCancel={cancel} />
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
