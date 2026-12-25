import { Banner, Button, Dialog, RelativeTime } from '../../../components';
import type { VcsCommit } from './types';
import './VersionControlPanel.css';
import { count } from '../../../format/plural';
import { useSubmit } from '../../../hooks/useSubmit';

export interface PushPreviewDialogProps {
  /** "owner/name". */
  repository: string;
  branch: string;
  /** The commits GitHub lacks, newest first; none when it has them all on another branch. */
  commits: readonly VcsCommit[];
  /** How many more it sends, older than those. */
  older: number;
  onCancel: () => void;
  /** Sends them (Push); the dialog closes when it resolves. */
  onPush: () => Promise<void> | void;
}

/** What a push will send, before it sends it: the destination and every commit, newest first. */
export function PushPreviewDialog({
  repository,
  branch,
  commits,
  older,
  onCancel,
  onPush,
}: PushPreviewDialogProps) {
  const { busy, failure, run } = useSubmit();
  const label = `Push ${commits.length > 0 ? count(commits.length + older, 'commit') : branch}`;
  return (
    <Dialog
      open
      title={`${label} to GitHub`}
      busy={busy}
      busyNote="Pushing"
      onClose={onCancel}
      footer={(close) => (
        <>
          <Button label="Cancel" onClick={close} />
          <Button label={label} variant="primary" busy={busy} onClick={() => void run(onPush)} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" live title="The push did not complete.">
          {failure}
        </Banner>
      )}
      <p>
        To <span className="sc-vcs__mono">{repository}</span>, branch{' '}
        <span className="sc-vcs__mono">{branch}</span>. Nothing on GitHub is overwritten: if the branch moved
        there, the push stops.
      </p>
      <ul className="sc-vcs__history" aria-label="Commits to push">
        {commits.map((c) => (
          <li key={c.hash} className="sc-vcs__commit">
            <span className="sc-vcs__dot" aria-hidden />
            <span className="sc-vcs__commit-main">
              <span className="sc-vcs__commit-message">{c.message}</span>
              <span className="sc-vcs__commit-meta">
                <span className="sc-vcs__mono">{c.hash}</span> {c.author}, <RelativeTime value={c.at} />
              </span>
            </span>
          </li>
        ))}
      </ul>
      {commits.length > 0 && older > 0 && <p className="sc-vcs__none">and {older} older</p>}
    </Dialog>
  );
}
