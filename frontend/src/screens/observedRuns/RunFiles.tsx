import { count } from '../../format/plural';
import { useState } from 'react';
import { Accordion, Button, EmptyState, Identifier } from '../../components';
import { formatBytes } from '../../format/bytes';
import { DownloadIcon, FailIcon } from '../../icons';
import { fileGroups, type FileGroup } from './runs';
import type { ObservedFile } from './types';

/** How many files a group shows before Show more. */
const PAGE = 20;

export interface RunFilesProps {
  files: readonly ObservedFile[];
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
            label={`Show ${count(Math.min(more, PAGE), 'more file')}`}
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
export function RunFiles({ files, onDownload }: RunFilesProps) {
  if (files.length === 0) return <EmptyState icon={FailIcon} compact title="This run has no files" />;
  const groups = fileGroups(files);
  const bytes = files.reduce((s, f) => s + f.sizeBytes, 0);
  return (
    <div className="sc-runs-panel">
      <p className="sc-runs-text sc-runs-sub">
        {`${count(files.length, 'file')}, ${formatBytes(bytes)}. `}
        <span className="sc-runs-code">run.json</span> holds the facts and the timeline.
      </p>
      <Accordion
        expandAll
        sections={groups.map((g) => ({
          id: g.id,
          title: g.title,
          aside: `${count(g.files.length, 'file')}, ${formatBytes(g.bytes)}`,
          children: <GroupFiles group={g} onDownload={onDownload} />,
        }))}
      />
    </div>
  );
}
