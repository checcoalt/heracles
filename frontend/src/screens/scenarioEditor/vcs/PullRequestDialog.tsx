import { useEffect, useState } from 'react';
import { Banner, Button, Dialog, Skeleton, TextField, Textarea, focusFirstError } from '../../../components';
import { errorMessage } from '../../../format/errorMessage';
import { count } from '../../../format/plural';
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
  const [preview, setPreview] = useState<PullRequestPreview>();
  const [unread, setUnread] = useState<string>();
  const [title, setTitle] = useState('');
  const [body, setBody] = useState('');
  const [titleError, setTitleError] = useState<string>();
  const { busy, failure: refused, run } = useSubmit();
  const failure = refused ?? unread;

  useEffect(() => {
    let live = true;
    calls
      .preview()
      .then((p) => {
        if (!live) return;
        setPreview(p);
        setTitle(p.title);
        setBody(p.body);
      })
      .catch((e: unknown) => {
        if (live) setUnread(errorMessage(e));
      });
    return () => {
      live = false;
    };
  }, [calls]);

  const open = async () => {
    if (!preview) return;
    if (!title.trim()) {
      setTitleError(TITLE_REQUIRED);
      focusFirstError();
      return;
    }
    await run(async () => {
      onOpened(await calls.create(preview.confirm, { title: title.trim(), body }));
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
      footer={(close) => (
        <>
          <Button label="Cancel" onClick={close} />
          <Button
            label="Open pull request"
            variant="primary"
            busy={busy}
            {...(!preview || blocked ? { disabledReason: blocked ?? 'Reading GitHub.' } : {})}
            onClick={() => void open()}
          />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" live title="The pull request did not complete.">
          {failure}
        </Banner>
      )}
      {!preview && !failure && (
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
                value={title}
                error={titleError}
                onChange={(e) => {
                  setTitle(e.target.value);
                  if (titleError && e.target.value.trim()) setTitleError(undefined);
                }}
              />
              <Textarea
                label="Description"
                value={body}
                onChange={(e) => {
                  setBody(e.target.value);
                }}
              />
            </>
          )}
        </>
      )}
    </Dialog>
  );
}
