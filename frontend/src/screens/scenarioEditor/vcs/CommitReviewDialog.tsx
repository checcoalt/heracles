import { useId, useState } from 'react';
import { Banner, Button, Dialog, DiffView, Textarea } from '../../../components';
import type { CommitResult, Preparation } from './types';
import { CHANGE_KIND } from './vcsText';
import './VersionControlPanel.css';
import { count } from '../../../format/plural';
import { useSubmit } from '../../../hooks/useSubmit';

export interface CommitReviewDialogProps {
  preparation: Preparation;
  /** The message typed in the panel, where Cancel puts the edited one back. */
  message: string;
  /** There is a GitHub repository: the note says Push sends the commit later. */
  hasRemote: boolean;
  onCancel: (message: string) => void;
  /** Records exactly the prepared changes (Commit with the preparation id). */
  onCommit: (preparationId: string, message: string) => Promise<CommitResult> | CommitResult;
  /** Review again after a stale commit: the screen prepares the commit anew. */
  onReviewAgain: () => void;
  onCommitted: () => void;
}

const MESSAGE_REQUIRED = 'Write a message that says what changed, such as "Tune the inlet valve".';

/**
 * The commit review: the prepared changes on the left, the diff of the selected one on the right,
 * the message, and Commit. It commits exactly what it shows; when the scenario changed since the
 * preparation, the commit is refused and Review again prepares it anew.
 */
export function CommitReviewDialog({
  preparation,
  message: initialMessage,
  hasRemote,
  onCancel,
  onCommit,
  onReviewAgain,
  onCommitted,
}: CommitReviewDialogProps) {
  const fieldId = useId();
  const [message, setMessage] = useState(initialMessage);
  const [error, setError] = useState<string>();
  const [selected, setSelected] = useState(preparation.changes[0]?.path);
  const { busy, failure, run } = useSubmit();
  const [staleFor, setStaleFor] = useState<string>();
  const stale = staleFor === preparation.id;
  const n = preparation.changes.length;
  const change = preparation.changes.find((c) => c.path === selected) ?? preparation.changes[0];

  const submit = async () => {
    if (busy || stale) return;
    if (!message.trim()) {
      setError(MESSAGE_REQUIRED);
      document.getElementById(fieldId)?.focus();
      return;
    }
    await run(async () => {
      const result = await onCommit(preparation.id, message.trim());
      if (result === 'stale') setStaleFor(preparation.id);
      else onCommitted();
    });
  };

  return (
    <Dialog
      open
      size="lg"
      title={`Commit ${count(n, 'change')} to ${preparation.branch}`}
      busy={busy}
      busyNote="Committing"
      onClose={() => {
        onCancel(message);
      }}
      footer={(close) => (
        <>
          <Button label="Cancel" onClick={close} />
          <Button
            label={`Commit ${count(n, 'change')}`}
            variant="primary"
            busy={busy}
            {...(stale ? { disabledReason: 'Review the changes again first.' } : {})}
            onClick={() => void submit()}
          />
        </>
      )}
    >
      <p className="sc-vcs__hint">
        {hasRemote
          ? 'Recorded locally; Push sends them to GitHub later.'
          : 'Recorded in the local repository.'}
      </p>
      {preparation.includeSecrets && (
        <Banner tone="warning" title="This commit holds secrets in clear">
          Anyone who can read the repository can read them, also after a later commit removes them.
        </Banner>
      )}
      {failure && (
        <Banner tone="danger" live title="Nothing was committed.">
          {failure}
        </Banner>
      )}
      {stale && (
        <Banner
          tone="warning"
          live
          title="The scenario changed since you reviewed it."
          actions={<Button label="Review again" size="sm" onClick={onReviewAgain} />}
        >
          Nothing was committed. Review the changes again, then commit.
        </Banner>
      )}
      <div className="sc-vcs-review">
        <ul className="sc-vcs-review__list" aria-label="Changes to commit">
          {preparation.changes.map((c) => (
            <li key={c.path}>
              <button
                type="button"
                className="sc-vcs-review__change"
                aria-current={c.path === change?.path ? 'true' : undefined}
                onClick={() => {
                  setSelected(c.path);
                }}
              >
                <span className={`sc-vcs__kind sc-vcs__kind--${c.kind}`} aria-hidden>
                  {CHANGE_KIND[c.kind].letter}
                </span>
                <span className="hs-visually-hidden">{CHANGE_KIND[c.kind].word}: </span>
                <span className="sc-vcs__path">{c.path}</span>
              </button>
            </li>
          ))}
        </ul>
        <div className="sc-vcs-review__diff">
          {change && (
            <>
              <p className="sc-vcs-review__caption">
                <span className="sc-vcs__path">{change.path}</span>
                {change.fromPath && <span>, renamed from {change.fromPath}</span>}
                <span className="sc-vcs__summary">{change.summary}</span>
              </p>
              <DiffView
                diff={change.patch ?? ''}
                label={`Changes to ${change.path}`}
                emptyText={
                  change.kind === 'renamed'
                    ? 'Renamed, with the same content.'
                    : 'No text to compare: the file is binary.'
                }
              />
            </>
          )}
        </div>
      </div>
      <Textarea
        id={fieldId}
        label="Commit message"
        value={message}
        // An empty message is the first thing to fill in; otherwise focus starts on the changes.
        {...(initialMessage.trim() ? {} : { 'data-autofocus': true })}
        error={error}
        onChange={(e) => {
          setMessage(e.target.value);
          // An error clears as soon as the text is valid; a new one waits for blur or submit.
          if (error && e.target.value.trim()) setError(undefined);
        }}
        onBlur={() => {
          if (!message.trim()) setError(MESSAGE_REQUIRED);
        }}
      />
    </Dialog>
  );
}
