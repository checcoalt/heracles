import type { Meta, StoryObj } from '@storybook/react-vite';
import { GitHubAccountSection } from './GitHubAccountSection';
import { SampleGitHubProvider } from './SampleGitHubProvider';
import { mockSession } from './mockGitHub';
import { SignInDialog, type SignInDialogProps } from './SignInDialog';
import type { Attempt } from './session';

const attempt = (status: Attempt['status'], extra: Partial<Attempt> = {}): Attempt => ({
  status,
  userCode: 'WDJB-MJHT',
  verificationUri: 'https://github.com/login/device',
  expiresAt: new Date(Date.now() + 14 * 60_000),
  ...extra,
});

const noop = () => undefined;

const meta = {
  title: 'Screens/GitHub',
  component: GitHubAccountSection,
} satisfies Meta<typeof GitHubAccountSection>;
export default meta;
type Story = StoryObj<typeof meta>;

const account = (s: Parameters<typeof mockSession>[0]): Story => ({
  render: () => (
    <SampleGitHubProvider initial={mockSession(s)}>
      <GitHubAccountSection />
    </SampleGitHubProvider>
  ),
});

/** Settings, no account yet. */
export const AccountNotConnected = account('unauthenticated');
/** Settings, an account connected. */
export const AccountConnected = account('authorized');
/** Settings, the credentials were lost. */
export const AccountReconnect = account('reauthorize');
/** Settings, github.enabled is false. */
export const AccountIntegrationOff = account('disabled');
/** Settings, the configuration does not allow GitHub. */
export const AccountMisconfigured = account('unavailable');

const dialog = (a: Attempt | undefined, props: Partial<SignInDialogProps> = {}): Story => ({
  render: () => (
    <SignInDialog
      integration={{ state: 'ready' }}
      attempt={a}
      starting={false}
      onRetry={noop}
      onClose={noop}
      {...props}
    />
  ),
});

/** Asking GitHub for a code. */
export const DialogRequesting = dialog(undefined, { starting: true });
/** The code to enter on GitHub. */
export const DialogCode = dialog(attempt('awaiting'));
/** GitHub is slow; Heracles keeps trying. */
export const DialogRetrying = dialog(attempt('awaiting', { retrying: true }));
/** Checking the authorized account. */
export const DialogVerifying = dialog(attempt('verifying'));
/** Denied on GitHub. */
export const DialogDenied = dialog(attempt('denied'));
/** The code expired. */
export const DialogExpired = dialog(attempt('expired'));
/** GitHub's rate limit. */
export const DialogRateLimited = dialog(
  attempt('failed', { failure: 'rate-limited', retryAfterSeconds: 300 }),
);
/** The attempt is gone, for example after a backend restart. */
export const DialogIncomplete = dialog(undefined);
/** The integration is off. */
export const DialogIntegrationOff = dialog(undefined, { integration: { state: 'disabled' } });
