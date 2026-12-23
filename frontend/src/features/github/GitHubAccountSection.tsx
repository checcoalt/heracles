import { useState } from 'react';
import { Banner, Button, Dialog, Facts, InlineCode, RelativeTime, useToast } from '../../components';
import { ExternalIcon, GitHubLogo } from '../../icons';
import { useGitHub } from './GitHubProvider';
import { failureText } from './session';
import './github.css';
import { GitHubUnavailable } from './GitHubUnavailable';

/** Initials for the account mark: the first letters of the name, or of the login. */
function initials(name: string, login: string): string {
  const words = (name || login).split(/[\s-]+/).filter(Boolean);
  return words
    .slice(0, 2)
    .map((w) => w.charAt(0).toUpperCase())
    .join('');
}

/**
 * The GitHub account in Settings: connect, see who is connected, verify, disconnect. Every other
 * screen asks for the account on demand through `useGitHub().signIn`, with the same dialog.
 */
export function GitHubAccountSection() {
  const { session, signIn, cancel, disconnect, verify } = useGitHub();
  const toast = useToast();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState<'verify' | 'disconnect' | null>(null);
  const { integration, status, account } = session;

  if (integration.state === 'disabled') {
    return (
      <p className="sc-gh-account__text">
        GitHub is turned off in this installation. Set <InlineCode>github.enabled = true</InlineCode> in{' '}
        <InlineCode>config.toml</InlineCode> and restart Heracles to connect an account.
      </p>
    );
  }
  if (integration.state === 'unavailable') {
    return <GitHubUnavailable problems={integration.problems} />;
  }

  const install = session.installationUrl && (
    <p className="sc-gh-account__text">
      Private repositories appear only after the Heracles app is installed on the account that owns them.{' '}
      <a href={session.installationUrl} target="_blank" rel="noopener">
        Install the app on GitHub
        <span className="hs-visually-hidden"> (opens in a new tab)</span>
      </a>
    </p>
  );

  if (status === 'unauthenticated' || !account) {
    return (
      <div className="sc-gh-account">
        <p className="sc-gh-account__text">
          Connect a GitHub account to import scenarios from GitHub, push changes and open pull requests.
        </p>
        <div className="sc-gh-account__actions">
          {status === 'authorizing' ? (
            <>
              <Button
                label="Continue connecting"
                variant="primary"
                onClick={() => {
                  signIn();
                }}
              />
              <Button label="Cancel" variant="secondary" onClick={cancel} />
            </>
          ) : (
            <Button
              label="Connect GitHub account"
              icon={GitHubLogo}
              variant="primary"
              onClick={() => {
                signIn();
              }}
            />
          )}
        </div>
        {install}
      </div>
    );
  }

  const who = (
    <div className="sc-gh-account__who">
      <span className="sc-gh-avatar" aria-hidden>
        {initials(account.name, account.login)}
      </span>
      <span className="sc-gh-account__name">
        <a className="sc-gh-account__login" href={account.profileUrl} target="_blank" rel="noopener">
          {account.login}
          <span className="hs-visually-hidden"> (opens in a new tab)</span>
        </a>
        {account.name && <span className="sc-gh-account__text">{account.name}</span>}
      </span>
    </div>
  );

  if (status === 'reauthorize' || status === 'authorizing') {
    return (
      <div className="sc-gh-account">
        <Banner
          tone="warning"
          title="Connect GitHub again"
          actions={
            <Button
              label="Reconnect"
              variant="primary"
              size="sm"
              onClick={() => {
                signIn();
              }}
            />
          }
        >
          {failureText(session.reauthorizeReason)}
        </Banner>
        {who}
      </div>
    );
  }

  return (
    <div className="sc-gh-account">
      {who}
      <Facts
        rows={[
          ['Connected', session.authorizedAt ? <RelativeTime value={session.authorizedAt} /> : 'Unknown'],
          ['Verified by GitHub', <RelativeTime key="v" value={account.verifiedAt} />],
          ...(session.sessionExpiresAt
            ? ([['Session ends', <RelativeTime key="e" value={session.sessionExpiresAt} ahead />]] as const)
            : []),
        ]}
      />
      <div className="sc-gh-account__actions">
        <Button
          label="Verify now"
          variant="secondary"
          busy={busy === 'verify'}
          onClick={() => {
            setBusy('verify');
            void verify().then((ok) => {
              setBusy(null);
              if (ok) toast({ tone: 'success', text: `GitHub confirmed ${account.login}.` });
            });
          }}
        />
        <Button
          label="Disconnect"
          variant="danger"
          onClick={() => {
            setConfirming(true);
          }}
        />
      </div>
      {install}
      {confirming && (
        <Dialog
          open
          size="sm"
          title={`Disconnect ${account.login}?`}
          busy={busy === 'disconnect'}
          busyNote="Forgetting the credentials."
          onClose={() => {
            setConfirming(false);
          }}
          footer={(close) => (
            <>
              <Button label="Keep connected" variant="secondary" data-autofocus onClick={close} />
              <Button
                label="Disconnect"
                variant="danger"
                busy={busy === 'disconnect'}
                onClick={() => {
                  setBusy('disconnect');
                  void disconnect().then((ok) => {
                    setBusy(null);
                    if (!ok) return;
                    setConfirming(false);
                    toast({ tone: 'info', text: `Disconnected ${account.login}.` });
                  });
                }}
              />
            </>
          )}
        >
          <p className="sc-gh-account__text">
            Heracles forgets the credentials on this machine. The authorization stays on GitHub until you
            revoke it there.
          </p>
          <p>
            <a href={session.authorizationsUrl} target="_blank" rel="noopener">
              Review authorizations on GitHub
              <ExternalIcon className="hs-icon" aria-hidden />
              <span className="hs-visually-hidden"> (opens in a new tab)</span>
            </a>
          </p>
        </Dialog>
      )}
    </div>
  );
}
