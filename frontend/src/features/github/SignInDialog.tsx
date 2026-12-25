import { useCopied } from '../../hooks/useCopied';
import { useEffect, useState } from 'react';
import { Banner, Button, Dialog, InlineCode } from '../../components';
import { CopyIcon, ExternalIcon, SpinnerIcon } from '../../icons';
import { attemptActive, failureText, type Attempt, type Integration } from './session';
import './github.css';
import { GitHubUnavailable } from './GitHubUnavailable';

export interface SignInDialogProps {
  integration: Integration;
  /** The attempt this page started or joined, while the session still holds it. */
  attempt: Attempt | undefined;
  /** The call that starts or joins an attempt is pending. */
  starting: boolean;
  /** Starts a new attempt after one ended. */
  onRetry: () => void;
  /** Closes the dialog; an attempt in progress is cancelled. */
  onClose: () => void;
}

/** Whole minutes left before the code expires, refreshed every few seconds. */
function useMinutesLeft(until: Date | undefined): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = window.setInterval(() => {
      setNow(Date.now());
    }, 5000);
    return () => {
      window.clearInterval(t);
    };
  }, []);
  return until ? Math.max(0, Math.ceil((until.getTime() - now) / 60_000)) : 0;
}

/** A line with a spinner that says what Heracles is waiting for. */
function Waiting({ children }: { children: string }) {
  return (
    <p className="sc-gh-waiting" role="status">
      <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
      {children}
    </p>
  );
}

/** The code to type on GitHub, with Copy and the button that opens GitHub. */
function CodeStep({ attempt }: { attempt: Attempt }) {
  const [copied, copyText] = useCopied();
  const minutes = useMinutesLeft(attempt.expiresAt);
  const copy = () => {
    copyText(attempt.userCode);
  };
  return (
    <>
      <ol className="sc-gh-steps">
        <li>
          <span className="sc-gh-steps__title">Copy this code</span>
          <div className="sc-gh-code">
            <span className="sc-gh-code__value" aria-label={attempt.userCode.split('').join(' ')}>
              {attempt.userCode}
            </span>
            <Button
              label={copied === 'yes' ? 'Copied' : 'Copy code'}
              icon={CopyIcon}
              size="sm"
              onClick={copy}
            />
          </div>
          {copied === 'failed' && (
            <span className="sc-gh-steps__hint" role="status">
              Copying is blocked. Select the code and press Ctrl+C.
            </span>
          )}
        </li>
        <li>
          <span className="sc-gh-steps__title">Enter it on GitHub and authorize Heracles</span>
          <div>
            <Button
              label="Open GitHub"
              icon={ExternalIcon}
              variant="primary"
              data-autofocus
              onClick={() => {
                copy();
                window.open(attempt.verificationUri, '_blank', 'noopener');
              }}
            />
          </div>
          <span className="sc-gh-steps__hint">
            Opens {attempt.verificationUri.replace('https://', '')} in a new tab and copies the code.
          </span>
        </li>
      </ol>
      <Waiting>
        {attempt.retrying
          ? 'GitHub is not answering; Heracles keeps trying.'
          : `Waiting for you on GitHub. The code expires in ${String(minutes)} min.`}
      </Waiting>
    </>
  );
}

/** Why there is no code to show, with its tone: how the attempt ended, or that it is gone. */
function ended(a: Attempt | undefined): { tone: 'warning' | 'danger'; title: string; text: string } {
  // An attempt that connected an account, with none connected now, is as good as gone.
  if (!a || a.status === 'authorized')
    return {
      tone: 'warning',
      title: 'The connection did not complete',
      text: 'Get a new code to connect the account.',
    };
  switch (a.status) {
    case 'denied':
      return {
        tone: 'warning',
        title: 'The authorization was denied',
        text: 'GitHub reports that the request was not authorized. Try again if that was not intended.',
      };
    case 'expired':
      return {
        tone: 'warning',
        title: 'The code expired',
        text: 'The code was not entered on GitHub in time. Get a new one.',
      };
    case 'cancelled':
      return {
        tone: 'warning',
        title: 'The connection was cancelled',
        text: 'Start again to get a new code.',
      };
    default:
      return {
        tone: 'danger',
        title: 'The connection failed',
        text: failureText(a.failure, a.retryAfterSeconds),
      };
  }
}

/**
 * GitHub's device flow: Heracles shows a code, the user enters it on github.com, and the dialog
 * follows the attempt until the account is connected or the attempt ends. With no attempt under way
 * it always offers a new code.
 */
export function SignInDialog({ integration, attempt, starting, onRetry, onClose }: SignInDialogProps) {
  const canRetry = integration.state === 'ready' && !starting && !attemptActive(attempt);

  let body;
  if (integration.state === 'disabled') {
    body = (
      <Banner tone="warning" title="GitHub is turned off in this installation">
        Set <InlineCode>github.enabled = true</InlineCode> in <InlineCode>config.toml</InlineCode> and restart
        Heracles.
      </Banner>
    );
  } else if (integration.state === 'unavailable') {
    body = <GitHubUnavailable problems={integration.problems} />;
  } else if (starting || attempt?.status === 'requesting') {
    body = <Waiting>Asking GitHub for a code.</Waiting>;
  } else if (attempt?.status === 'awaiting') {
    body = <CodeStep attempt={attempt} />;
  } else if (attempt?.status === 'verifying') {
    body = <Waiting>Checking which account you authorized.</Waiting>;
  } else {
    const e = ended(attempt);
    body = (
      <Banner tone={e.tone} title={e.title} live>
        {e.text}
      </Banner>
    );
  }

  return (
    <Dialog
      open
      size="sm"
      title="Connect your GitHub account"
      onClose={onClose}
      footer={
        <>
          <Button label={canRetry ? 'Close' : 'Cancel'} variant="secondary" onClick={onClose} />
          {canRetry && <Button label="Get a new code" variant="primary" onClick={onRetry} />}
        </>
      }
    >
      <p className="sc-gh-intro">
        Heracles uses your GitHub account to import scenarios from GitHub, push changes and open pull
        requests. It never sees your GitHub password.
      </p>
      {body}
    </Dialog>
  );
}
