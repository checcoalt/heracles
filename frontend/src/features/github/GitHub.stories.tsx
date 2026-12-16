import type { Meta, StoryObj } from '@storybook/react-vite';
import { GitHubAccountSection } from './GitHubAccountSection';
import { SampleGitHubProvider } from './SampleGitHubProvider';
import { mockSession } from './mockGitHub';
import { SignInDialog } from './SignInDialog';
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

const dialog = (a: Attempt | undefined, base: Parameters<typeof mockSession>[0] = 'authorizing'): Story => ({
  render: () => (
    <SignInDialog session={mockSession(base, a ? { attempt: a } : {})} onRetry={noop} onClose={noop} />
  ),
});

/** Asking GitHub for a code. */
export const DialogRequesting = dialog(attempt('requesting'));
/** The code to enter on GitHub. */
export const DialogCode = dialog(attempt('awaiting'));
/** GitHub is slow; Heracles keeps trying. */
export const DialogRetrying = dialog(attempt('awaiting', { retrying: true }));
/** Checking the authorized account. */
export const DialogVerifying = dialog(attempt('verifying'));
/** Denied on GitHub. */
export const DialogDenied = dialog(attempt('denied'), 'unauthenticated');
/** The code expired. */
export const DialogExpired = dialog(attempt('expired'), 'unauthenticated');
/** GitHub's rate limit. */
export const DialogRateLimited = dialog(
  attempt('failed', { failure: 'rate-limited', retryAfterSeconds: 300 }),
  'unauthenticated',
);
/** The integration is off. */
export const DialogIntegrationOff = dialog(undefined, 'disabled');
