import { useCallback, useEffect, useMemo, useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import {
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
import { RunFiles } from './RunFiles';
import { RunModelCalls } from './RunModelCalls';
import { RunOverview } from './RunOverview';
import { counted, startedText } from './runs';
import {
  KNOWN_FORMAT,
  type DeleteResult,
  type ObservedFile,
  type ObservedRun,
  type RunRef,
  type ScenarioRef,
} from './types';
import './ObservedRunsPage.css';
import { errorMessage } from '../../format/errorMessage';
import { LoadFailed } from '../../features/loading/LoadFailed';

export interface RunPageProps {
  /** The run to show; read from the route when left out. */
  scenarioId?: string;
  runId?: string;
  /** Reads the run's facts (ListObservedRuns for its scenario); undefined when it does not exist. */
  loadRun: (ref: RunRef) => Promise<ObservedRun | undefined>;
  /** Lists the run's files (ListObservedFiles). */
  listFiles: (ref: RunRef) => Promise<readonly ObservedFile[]>;
  /** Reads one file as text (DownloadObservedFile), for exchanges.jsonl. */
  readText: (ref: RunRef, path: string) => Promise<string>;
  /** Saves one file (DownloadObservedFile). */
  downloadFile: (ref: RunRef, path: string) => Promise<void>;
  /** Streams the run as a tar.gz (DownloadObservedRun). */
  downloadRun: DownloadRun;
  deleteRuns: (refs: readonly RunRef[]) => Promise<DeleteResult>;
  scenarios: readonly ScenarioRef[];
  /** How often the facts refresh while the run is recording. */
  pollMs?: number;
}

type Tab = 'overview' | 'files' | 'model';

/**
 * One observed run: what happened (facts, timeline, notes, the SDK), its files by kind and, for a
 * run with actor nodes, their model calls. It downloads whole or file by file, and deletes.
 */
export function RunPage(props: RunPageProps) {
  const params = useParams();
  const scenarioId = props.scenarioId ?? params.scenario ?? '';
  const runId = props.runId ?? params.run ?? '';
  const {
    loadRun,
    listFiles,
    readText,
    downloadFile,
    downloadRun,
    deleteRuns,
    scenarios,
    pollMs = 5000,
  } = props;
  const ref = useMemo(() => ({ scenarioId, runId }), [scenarioId, runId]);
  const toast = useToast();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const [run, setRun] = useState<ObservedRun | null | undefined>(null);
  const [failure, setFailure] = useState('');
  const [files, setFiles] = useState<readonly ObservedFile[]>();
  const [filesError, setFilesError] = useState('');
  const [deleting, setDeleting] = useState(false);
  const { downloads, start, cancel } = useRunDownloads(downloadRun);
  const now = new Date();
  const scenarioName = scenarios.find((s) => s.id === scenarioId)?.name ?? scenarioId;

  const read = useCallback(async () => {
    try {
      const next = await loadRun(ref);
      setRun(next);
      setFailure('');
    } catch (e) {
      setFailure(errorMessage(e));
    }
  }, [loadRun, ref]);

  const fetchFiles = useCallback(() => listFiles(ref), [listFiles, ref]);

  const readFiles = useCallback(async () => {
    try {
      setFiles(await fetchFiles());
      setFilesError('');
    } catch (e) {
      setFilesError(errorMessage(e));
    }
  }, [fetchFiles]);

  /** Lists the files again after a failure, showing the loading state meanwhile. */
  const retryFiles = () => {
    setFilesError('');
    setFiles(undefined);
    void readFiles();
  };

  // The first reading of the run and its files, again whenever the route names another run.
  useEffect(() => {
    let live = true;
    loadRun(ref).then(
      (next) => {
        if (live) setRun(next);
      },
      (e: unknown) => {
        if (live) setFailure(errorMessage(e));
      },
    );
    fetchFiles().then(
      (next) => {
        if (live) setFiles(next);
      },
      (e: unknown) => {
        if (live) setFilesError(errorMessage(e));
      },
    );
    return () => {
      live = false;
    };
  }, [loadRun, ref, fetchFiles]);

  // A recording run grows: read its facts again every few seconds while the page is seen.
  const recording = run?.inProgress ?? false;
  useEffect(() => {
    if (!recording) return;
    const t = window.setInterval(() => {
      if (document.visibilityState === 'visible') void read();
    }, pollMs);
    return () => {
      window.clearInterval(t);
    };
  }, [recording, pollMs, read]);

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

  const readCalls = useCallback((path: string) => readText(ref, path), [readText, ref]);

  const remove = async (targets: readonly ObservedRun[]) => {
    const result = await deleteRuns(
      targets.map(({ scenarioId: s, runId: r }) => ({ scenarioId: s, runId: r })),
    );
    toast({
      tone: 'success',
      text: `Deleted run ${runId}.`,
      detail: `${formatBytes(result.reclaimedBytes)} freed.`,
    });
    void navigate('/observed-runs');
  };

  const trail = [{ label: 'Observed runs', href: '/observed-runs' }];
  const title = run ? `${scenarioName}, ${startedText(run)}` : 'Observed run';

  if (failure && !run) {
    return (
      <div className="hs-page">
        <Breadcrumb trail={trail} current={runId} />
        <PageHeader title="Observed run" />
        <LoadFailed what="the run" reason={failure} onRetry={() => void read()} />
      </div>
    );
  }

  if (run === undefined) {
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

  if (run === null) {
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

  const newer = run.formatVersion > KNOWN_FORMAT;
  const tabParam = search.get('tab');
  const tab: Tab =
    tabParam === 'files' || (tabParam === 'model' && run.actors.length > 0)
      ? tabParam
      : newer
        ? 'files'
        : 'overview';
  const select = (id: string) => {
    setSearch(id === 'overview' ? {} : { tab: id }, { replace: true });
  };

  const tabs: TabItem[] = [
    {
      id: 'overview',
      label: 'Overview',
      ...(newer
        ? {
            disabledReason: `Recorded in format ${String(run.formatVersion)}; this version reads up to ${String(KNOWN_FORMAT)}. The files still download.`,
          }
        : {}),
      panel: <RunOverview run={run} scenarioName={scenarioName} fileCount={files?.length} now={now} />,
    },
    {
      id: 'files',
      label: 'Files',
      ...(files ? { count: files.length } : {}),
      panel: (
        <RunFiles files={files} error={filesError || undefined} onRetry={retryFiles} onDownload={saveFile} />
      ),
    },
    ...(run.actors.length > 0
      ? [
          {
            id: 'model',
            label: 'Model calls',
            panel: (
              <RunModelCalls
                run={run}
                readText={readCalls}
                sizeOf={(path) => files?.find((f) => f.path === path)?.sizeBytes}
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
          title={title}
          summary={
            run.actors.length > 0
              ? `Run ${run.runId}, ${counted(run.actors.length, 'actor')}: ${run.actors.join(', ')}`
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
      {failure && (
        <p className="sc-runs-text sc-runs-sub" role="status">
          {`Could not refresh the run: ${failure}`}
        </p>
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
