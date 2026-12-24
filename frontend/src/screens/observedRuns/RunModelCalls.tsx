import { count } from '../../format/plural';
import { useCallback, useState } from 'react';
import {
  Banner,
  Button,
  EmptyState,
  SegmentedControl,
  Select,
  Table,
  Tag,
  type Column,
  type SelectOption,
} from '../../components';
import { formatBytes } from '../../format/bytes';
import { CheckIcon, CopyIcon, CpuIcon, DownloadIcon, FailIcon } from '../../icons';
import { callDuration, callStatus, eventTime, parseExchanges } from './runs';
import type { ModelExchange, ObservedRun } from './types';
import { NoMatches } from '../../features/lists/NoMatches';
import { LoadFailedNotice, StaleNotice } from '../../features/loading/LoadFailed';
import { useResource } from '../../hooks/useResource';

export interface RunModelCallsProps {
  run: ObservedRun;
  /** Reads one file of the run as text. */
  readText: (path: string) => Promise<string>;
  /** The size of one file of the run; undefined when it has no such file. */
  sizeOf: (path: string) => number | undefined;
  onDownload: (path: string) => void;
  onCopy: (text: string) => void;
}

/**
 * The largest exchanges.jsonl the tab lists. The file grows by a line per call with no limit, and
 * the browser holds all of it: past this the tab offers the download instead.
 */
const MAX_INDEX_BYTES = 8 * 1024 * 1024;

const STATUSES: readonly SelectOption[] = [
  { value: '', label: 'Any status' },
  { value: 'ok', label: 'Succeeded' },
  { value: 'failed', label: 'Failed' },
];

/** The index file of one actor's calls. */
function indexPath(node: string): string {
  return `model/${node}/exchanges.jsonl`;
}

/**
 * Every model call an actor made during the run, read from its exchanges.jsonl: when, which
 * provider, the status, how long and how big. The bodies stay as recorded; each one downloads.
 */
export function RunModelCalls({ run, readText, sizeOf, onDownload, onCopy }: RunModelCallsProps) {
  const [actor, setActor] = useState(run.actors[0] ?? '');
  const [status, setStatus] = useState('');
  const size = sizeOf(indexPath(actor)) ?? 0;

  return (
    <div className="sc-runs-panel">
      <div className="sc-runs-toolbar">
        {run.actors.length > 1 ? (
          <SegmentedControl
            label="Actor"
            hideLabel
            value={actor}
            onChange={(v) => {
              setActor(v);
              setStatus('');
            }}
            segments={run.actors.map((a) => ({ value: a, label: a }))}
          />
        ) : (
          <p className="sc-runs-text">{`Calls of ${actor}`}</p>
        )}
        <div className="sc-runs-meta">
          <Select
            label="Status"
            options={STATUSES}
            value={status}
            onChange={(e) => {
              setStatus(e.target.value);
            }}
          />
          <Button
            label="Download exchanges.jsonl"
            icon={DownloadIcon}
            onClick={() => {
              onDownload(indexPath(actor));
            }}
          />
        </div>
      </div>
      {size > MAX_INDEX_BYTES ? (
        <Banner
          tone="info"
          title={`The calls of ${actor} are too many to list here.`}
          actions={
            <Button
              label="Download exchanges.jsonl"
              size="sm"
              onClick={() => {
                onDownload(indexPath(actor));
              }}
            />
          }
        >
          {`Its exchanges.jsonl is ${formatBytes(size)}; this tab lists files up to ${formatBytes(MAX_INDEX_BYTES)}. Every call is in the download, one JSON line each.`}
        </Banner>
      ) : (
        <ActorCalls
          key={actor}
          actor={actor}
          size={size}
          started={run.started}
          status={status}
          onClearStatus={() => {
            setStatus('');
          }}
          readText={readText}
          onDownload={onDownload}
          onCopy={onCopy}
        />
      )}
    </div>
  );
}

interface ActorCallsProps extends Pick<RunModelCallsProps, 'readText' | 'onDownload' | 'onCopy'> {
  actor: string;
  /** The size of the actor's index: the calls are read again when it grows. */
  size: number;
  /** When the run started, which each call's time counts from. */
  started: string;
  /** The status filter: "ok", "failed", or "" for every call. */
  status: string;
  onClearStatus: () => void;
}

/** The calls of one actor, with their totals. */
function ActorCalls({
  actor,
  size,
  started,
  status,
  onClearStatus,
  readText,
  onDownload,
  onCopy,
}: ActorCallsProps) {
  const load = useCallback(
    async () => parseExchanges(await readText(indexPath(actor))),
    // A larger file is a new one to read.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [readText, actor, size],
  );
  const { data, failure, stale, refreshing, reload } = useResource(load);
  const calls = data?.calls ?? [];
  const succeeded = (c: ModelExchange) => callStatus(c).tone === 'success';
  const failed = calls.filter((c) => !succeeded(c));
  const shown = status === '' ? calls : status === 'ok' ? calls.filter(succeeded) : failed;
  const sent = calls.reduce((s, c) => s + c.requestBytes, 0);
  const received = calls.reduce((s, c) => s + c.responseBytes, 0);
  const providers = new Set(calls.map((c) => c.provider));

  const columns: Column<ModelExchange>[] = [
    {
      id: 'time',
      header: 'Time',
      sortValue: (c) => c.started,
      cell: (c) => <span className="sc-runs-code sc-runs-nowrap">{eventTime(c.started, started)}</span>,
    },
    { id: 'provider', header: 'Provider', cell: (c) => <span className="sc-runs-code">{c.provider}</span> },
    {
      id: 'call',
      header: 'Call',
      priority: 'low',
      cell: (c) => <span className="sc-runs-code sc-runs-sub">{`${c.method} ${c.uri}`}</span>,
    },
    {
      id: 'status',
      header: 'Status',
      cell: (c) => {
        const s = callStatus(c);
        return (
          <span className="sc-runs-named">
            <Tag label={s.label} tone={s.tone} icon={s.tone === 'success' ? CheckIcon : FailIcon} />
            {c.error && <span className="sc-runs-sub">{c.error}</span>}
          </span>
        );
      },
    },
    {
      id: 'duration',
      header: 'Duration',
      numeric: true,
      cell: (c) => <span className="sc-runs-nowrap">{callDuration(c)}</span>,
    },
    {
      id: 'sent',
      header: 'Sent',
      numeric: true,
      priority: 'medium',
      sortValue: (c) => c.requestBytes,
      cell: (c) => <span className="sc-runs-nowrap">{formatBytes(c.requestBytes)}</span>,
    },
    {
      id: 'received',
      header: 'Received',
      numeric: true,
      priority: 'medium',
      sortValue: (c) => c.responseBytes,
      cell: (c) => <span className="sc-runs-nowrap">{formatBytes(c.responseBytes)}</span>,
    },
  ];

  if (failure) return <LoadFailedNotice what={`the calls of ${actor}`} reason={failure} onRetry={reload} />;
  return (
    <>
      {stale && (
        <StaleNotice
          what="the calls"
          asOf={stale.asOf}
          reason={stale.reason}
          onRetry={reload}
          refreshing={refreshing}
        />
      )}
      {data && data.unreadable > 0 && (
        <Banner
          tone="warning"
          title={`${count(data.unreadable, 'line')} of exchanges.jsonl could not be read.`}
        >
          The other calls are listed. A line cut short usually means the run ended while a call was written.
        </Banner>
      )}
      {data && calls.length > 0 && (
        <p className="sc-runs-text sc-runs-sub">
          {`${count(calls.length, 'call')} to ${count(providers.size, 'provider')}, ${String(failed.length)} failed. ${formatBytes(sent)} sent, ${formatBytes(received)} received. The bodies are kept as the provider sent them; Heracles does not read them.`}
        </p>
      )}
      <Table
        caption={`Model calls of ${actor}`}
        columns={columns}
        rows={shown}
        rowId={(c) => c.id}
        rowName={(c) => `call ${c.id}`}
        defaultSort={{ column: 'time', direction: 'ascending' }}
        countLabel={(n) =>
          n === calls.length ? count(n, 'call') : `Showing ${String(n)} of ${count(calls.length, 'call')}`
        }
        state={data ? 'ready' : 'loading'}
        rowActions={(c) => [
          {
            kind: 'item',
            label: 'Download request',
            icon: DownloadIcon,
            description: `${formatBytes(c.requestBytes)}, as sent to the provider`,
            onSelect: () => {
              onDownload(`model/${actor}/${c.id}.request`);
            },
          },
          {
            kind: 'item',
            label: 'Download response',
            icon: DownloadIcon,
            description: `${formatBytes(c.responseBytes)}, as relayed to the actor`,
            ...(c.status === 0 && c.responseBytes === 0
              ? { disabledReason: 'No response was recorded.' }
              : {}),
            onSelect: () => {
              onDownload(`model/${actor}/${c.id}.response`);
            },
          },
          {
            kind: 'item',
            label: 'Copy call id',
            icon: CopyIcon,
            onSelect: () => {
              onCopy(c.id);
            },
          },
        ]}
        empty={
          calls.length === 0 ? (
            <EmptyState icon={CpuIcon} compact title={`${actor} made no model calls in this run`} />
          ) : (
            <NoMatches what="calls" compact onClear={onClearStatus} />
          )
        }
      />
    </>
  );
}
