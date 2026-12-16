import { useState } from 'react';
import { Accordion, Button, EmptyState, Identifier, Skeleton } from '../../components';
import { formatBytes } from '../../format/bytes';
import { DownloadIcon, FailIcon } from '../../icons';
import { counted, fileGroups, type FileGroup } from './runs';
import type { ObservedFile } from './types';
import { LoadFailedNotice } from '../../features/loading/LoadFailed';

/** How many files a group shows before Show more. */
const PAGE = 20;

export interface RunFilesProps {
  /** The run's files; undefined while they load. */
  files: readonly ObservedFile[] | undefined;
  /** Why the listing failed, if it did. */
  error?: string | undefined;
  onRetry: () => void;
  onDownload: (path: string) => void;
}

/** One group's files, the first page of them, each with Download. */
function GroupFiles({ group, onDownload }: { group: FileGroup; onDownload: (path: string) => void }) {
  const [limit, setLimit] = useState(PAGE);
  const more = group.files.length - limit;
  return (
    <ul className="sc-runs-files">
      {group.files.slice(0, limit).map((f) => (
        <li key={f.path} className="sc-runs-file">
          <Identifier value={f.path} />
          <span className="sc-runs-file__size">{formatBytes(f.sizeBytes)}</span>
          <Button
            label={`Download ${f.path}`}
            iconOnly
            icon={DownloadIcon}
            variant="ghost"
            size="sm"
            onClick={() => {
              onDownload(f.path);
            }}
          />
        </li>
      ))}
      {more > 0 && (
        <li>
          <Button
            label={`Show ${counted(Math.min(more, PAGE), 'more file')}`}
            variant="ghost"
            size="sm"
            onClick={() => {
              setLimit((l) => l + PAGE);
            }}
          />
        </li>
      )}
    </ul>
  );
}

/** The run's files by kind of data, each kind a section with its count and size. */
export function RunFiles({ files, error, onRetry, onDownload }: RunFilesProps) {
  if (error) {
    return <LoadFailedNotice what="the files" reason={error} onRetry={onRetry} />;
  }
  if (files === undefined) {
    return (
      <div className="sc-runs-panel" aria-busy="true" aria-label="Loading the files">
        <Skeleton width={0.7} />
        <Skeleton width={0.55} />
        <Skeleton width={0.62} />
      </div>
    );
  }
  if (files.length === 0) return <EmptyState icon={FailIcon} compact title="This run has no files" />;
  const groups = fileGroups(files);
  const bytes = files.reduce((s, f) => s + f.sizeBytes, 0);
  return (
    <div className="sc-runs-panel">
      <p className="sc-runs-text sc-runs-sub">
        {`${counted(files.length, 'file')}, ${formatBytes(bytes)}. `}
        <span className="sc-runs-code">run.json</span> holds the facts and the timeline.
      </p>
      <Accordion
        expandAll
        sections={groups.map((g) => ({
          id: g.id,
          title: g.title,
          aside: `${counted(g.files.length, 'file')}, ${formatBytes(g.bytes)}`,
          children: <GroupFiles group={g} onDownload={onDownload} />,
        }))}
      />
    </div>
  );
}
