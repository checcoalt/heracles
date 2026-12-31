import { useState } from 'react';
import { Banner, Dialog, Skeleton, TextField, Textarea, focusFirstError } from '../../../components';
import { LoadFailedNotice, StaleNotice } from '../../../features/loading/LoadFailed';
import { count } from '../../../format/plural';
import { useResource } from '../../../hooks/useResource';
import { useSubmit } from '../../../hooks/useSubmit';
import type { PullRequestPreview, PullRequestResult } from './types';
import './VersionControlPanel.css';

export interface PullRequestCalls {
  /** Reads what a pull request would propose (PreviewGitHubPullRequest). */
  preview: () => Promise<PullRequestPreview>;
  /** Opens the pull request the preview showed (CreateGitHubPullRequest). */
  create: (
    confirm: PullRequestPreview['confirm'],
    text: { title: string; body: string },
  ) => Promise<PullRequestResult>;
}

export interface PullRequestDialogProps {
  calls: PullRequestCalls;
  onCancel: () => void;
  /** Called with the pull request opened, or the open one reused. */
  onOpened: (result: PullRequestResult) => void;
}

const TITLE_REQUIRED = 'Write a title that says what the pull request proposes.';

/**
 * Proposes the work branch to the base on GitHub: what it carries, the title and the
 * description, then Open. A pull request already open for the pair is shown instead.
 */
export function PullRequestDialog({ calls, onCancel, onOpened }: PullRequestDialogProps) {
  const read = useResource(calls.preview);
  const preview = read.data;
  // What was typed over the title and the description GitHub proposes.
  const [typed, setTyped] = useState<{ title?: string; body?: string }>({});
  const title = typed.title ?? preview?.title ?? '';
  const body = typed.body ?? preview?.body ?? '';
  const [titleError, setTitleError] = useState<string>();
  const { busy, failure, run } = useSubmit();

  const open = async () => {
    if (!preview) return;
    if (!title.trim()) {
      setTitleError(TITLE_REQUIRED);
      focusFirstError();
      return;
    }
    await run(async () => {
      try {
        onOpened(await calls.create(preview.confirm, { title: title.trim(), body }));
      } catch (e) {
        // The branch may have moved since the preview, or the pull request be open
        read.reload();
        throw e;
      }
    });
  };

  const blocked =
    preview?.blocked ?? (preview?.open ? 'A pull request is already open for this branch.' : undefined);
  const dirty = preview !== undefined && !blocked && (title !== preview.title || body !== preview.body);
  return (
    <Dialog
      open
      size="lg"
      title="Open a pull request"
      dirty={dirty}
      dirtyName="the pull request"
      busy={busy}
      busyNote="Opening the pull request on GitHub."
      onClose={onCancel}
      action={
        read.status === 'failed'
          ? undefined
          : {
              label: 'Open pull request',
              disabledReason: preview && !read.refreshing ? blocked : 'Reading GitHub.',
              onClick: () => void open(),
            }
      }
    >
      {failure && (
        <Banner tone="danger" live title="The pull request did not complete.">
          {failure}
        </Banner>
      )}
      {read.stale && (
        <StaleNotice
          what="the pull request"
          {...read.stale}
          refreshing={read.refreshing}
          onRetry={read.reload}
        />
      )}
      {read.status === 'failed' && (
        <LoadFailedNotice what="the pull request" reason={read.failure} onRetry={read.reload} />
      )}
      {read.status === 'loading' && (
        <div aria-busy>
          <p className="hs-visually-hidden" role="status">
            Reading GitHub
          </p>
          <Skeleton width={0.8} />
          <Skeleton width={0.6} />
        </div>
      )}
      {preview && (
        <>
          <p>
            From <span className="sc-vcs__mono">{preview.head}</span> into{' '}
            <span className="sc-vcs__mono">{preview.base}</span>
            {!blocked && `: ${count(preview.commits, 'commit')}, ${count(preview.files, 'file')} changed`}, as{' '}
            {preview.account}.
          </p>
          {preview.open && (
            <Banner tone="info" title={`Pull request #${String(preview.open.number)} is open`}>
              <a href={preview.open.url} target="_blank" rel="noopener">
                {preview.open.title || preview.open.url}
                <span className="hs-visually-hidden"> (opens in a new tab)</span>
              </a>
            </Banner>
          )}
          {preview.blocked && (
            <Banner tone="warning" title="It cannot be opened from here now.">
              {preview.blocked}
            </Banner>
          )}
          {!blocked && (
            <>
              <TextField
                label="Title"
                // The form takes the place of Retry, or of the wait.
                autoFocus
                value={title}
                error={titleError}
                onChange={(e) => {
                  const next = e.target.value;
                  setTyped((t) => ({ ...t, title: next }));
                  if (titleError && next.trim()) setTitleError(undefined);
                }}
              />
              <Textarea
                label="Description"
                value={body}
                onChange={(e) => {
                  const next = e.target.value;
                  setTyped((t) => ({ ...t, body: next }));
                }}
              />
            </>
          )}
        </>
      )}
    </Dialog>
  );
}
