import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Progress, useToast } from '../../components';
import { formatBytes } from '../../format/bytes';
import { archiveName, runKey } from './runs';
import type { ObservedRun, RunRef } from './types';
import { errorMessage } from '../../format/errorMessage';

/** Streams a whole run as a tar.gz; reports the bytes received and stops when the signal aborts. */
export type DownloadRun = (
  run: RunRef,
  onProgress: (received: number) => void,
  signal: AbortSignal,
) => Promise<void>;

/** One whole-run download in progress. */
export interface RunDownload {
  key: string;
  run: ObservedRun;
  received: number;
}

/**
 * Whole-run downloads: start one per run (a second start of the same run is ignored), follow its
 * bytes, cancel it, as leaving the page does; the outcome is a toast.
 */
export function useRunDownloads(download: DownloadRun) {
  const toast = useToast();
  const [downloads, setDownloads] = useState<readonly RunDownload[]>([]);
  const aborts = useRef(new Map<string, AbortController>());

  useEffect(() => {
    const all = aborts.current;
    return () => {
      for (const a of all.values()) a.abort();
    };
  }, []);

  const start = useCallback(
    (run: ObservedRun) => {
      const key = runKey(run);
      if (aborts.current.has(key)) return;
      const abort = new AbortController();
      aborts.current.set(key, abort);
      setDownloads((d) => [...d, { key, run, received: 0 }]);
      download(
        run,
        (received) => {
          setDownloads((d) => d.map((x) => (x.key === key ? { ...x, received } : x)));
        },
        abort.signal,
      )
        .then(() => {
          toast({
            tone: 'success',
            text: `Downloaded ${archiveName(run)}.`,
            ...(run.inProgress
              ? { detail: 'The run was still recording: the archive holds what was written so far.' }
              : {}),
          });
        })
        .catch((e: unknown) => {
          // Cancelled, or the page was left.
          if (abort.signal.aborted) toast({ text: `Stopped downloading ${archiveName(run)}.` });
          else
            toast({ tone: 'danger', text: `Could not download run ${run.runId}.`, detail: errorMessage(e) });
        })
        .finally(() => {
          aborts.current.delete(key);
          setDownloads((d) => d.filter((x) => x.key !== key));
        });
    },
    [download, toast],
  );

  const cancel = useCallback((key: string) => {
    aborts.current.get(key)?.abort();
  }, []);

  return { downloads, start, cancel };
}

export interface DownloadListProps {
  downloads: readonly RunDownload[];
  onCancel: (key: string) => void;
}

/**
 * The whole-run downloads in progress, each with the bytes received and Cancel. The size of a
 * compressed archive is not known before its end, so the bar tells no share.
 */
export function DownloadList({ downloads, onCancel }: DownloadListProps) {
  if (downloads.length === 0) return null;
  return (
    <section className="sc-runs-downloads" aria-label="Downloads">
      {downloads.map((d) => (
        <Progress
          key={d.key}
          label={`Downloading ${archiveName(d.run)}`}
          valueText={`${formatBytes(d.received)} received`}
          action={
            <Button
              label="Cancel"
              variant="ghost"
              size="sm"
              onClick={() => {
                onCancel(d.key);
              }}
            />
          }
        />
      ))}
    </section>
  );
}
