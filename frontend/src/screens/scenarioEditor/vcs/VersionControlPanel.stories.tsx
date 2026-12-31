import type { Decorator, Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { Pane } from '../../../components';
import { SampleGitHubProvider, mockSession } from '../../../features/github';
import {
  AHEAD_WITH_CHANGES,
  BASE_MOVED,
  BEHIND,
  DIVERGED_CHECK_FAILED,
  LOCAL_ONLY,
  NOT_LINKED,
  ON_BASE,
  READY_TO_PUSH,
  STORAGE_DAMAGED,
  SAMPLE_AUTHOR,
  SAMPLE_PULL_REQUESTS,
  UP_TO_DATE,
} from './sampleVcs';
import { sampleRepositoryBrowse } from '../../../features/scenarios/sampleScenarios';
import type { VcsStatus } from './types';
import { useLocalVcs } from './useLocalVcs';
import { VersionControlPanel, type VersionControlPanelProps } from './VersionControlPanel';

const noop = () => undefined;

/** The panel inside the frame's Pane, at the width the editor gives it. */
const inPane: Decorator = (Story) => (
  <div style={{ display: 'flex', height: '44rem', width: '26rem' }}>
    <Pane title="Version control" onClose={noop}>
      <Story />
    </Pane>
  </div>
);

/** Signed in to GitHub, as most stories are. */
const signedIn: Decorator = (Story) => (
  <SampleGitHubProvider initial={mockSession('authorized')}>
    <Story />
  </SampleGitHubProvider>
);

/** The panel on local state: branches, commits and pushes work in the story. */
function Live({
  status,
  staleReview = false,
  ...rest
}: { status: VcsStatus; staleReview?: boolean } & Partial<VersionControlPanelProps>) {
  const local = useLocalVcs(status, { stale: staleReview });
  return <VersionControlPanel {...local} {...rest} />;
}

const meta = {
  title: 'Screens/Scenario editor/Version control panel',
  component: VersionControlPanel,
  decorators: [inPane, signedIn],
  args: {
    status: AHEAD_WITH_CHANGES,
    onSwitchBranch: noop,
    onCreateBranch: noop,
    onFetch: noop,
    onUpdate: noop,
    onPush: noop,
    pullRequests: SAMPLE_PULL_REQUESTS,
    browse: sampleRepositoryBrowse(),
    onPrepareCommit: () => ({
      id: 'prep-1',
      branch: AHEAD_WITH_CHANGES.branch,
      changes: AHEAD_WITH_CHANGES.changes,
      author: SAMPLE_AUTHOR,
    }),
    onCommit: () => 'committed',
    onLinkGitHub: noop,
    onLinkLocal: noop,
    onInspectUnlink: () => Promise.resolve({ revision: 'r1', onlyHere: [] }),
    onUnlink: noop,
  },
} satisfies Meta<typeof VersionControlPanel>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Step 1 to do: four changes to commit; Review and commit is the only primary button. */
export const AheadWithChanges: Story = { render: () => <Live status={AHEAD_WITH_CHANGES} /> };

/** Step 2 to do: committed, one commit to send; Review and push. */
export const ReadyToPush: Story = { render: () => <Live status={READY_TO_PUSH} /> };

/** main, two commits behind GitHub: step 2 asks to pull first. */
export const Behind: Story = { render: () => <Live status={BEHIND} /> };

/** Both sides have new commits and GitHub did not answer: the problem leads the sync line. */
export const DivergedCheckFailed: Story = { render: () => <Live status={DIVERGED_CHECK_FAILED} /> };

/** Step 3 to do: committed and pushed, ahead of main; Open a pull request. */
export const UpToDate: Story = { render: () => <Live status={UP_TO_DATE} /> };

/** Nothing to propose yet, and main moved on GitHub: step 3 brings its commits in. */
export const BaseMoved: Story = { render: () => <Live status={BASE_MOVED} /> };

/** On main and up to date: proposing starts with a new branch. */
export const OnBase: Story = { render: () => <Live status={ON_BASE} /> };

/** A repository on this machine only: publishing and proposing are skipped. */
export const LocalOnly: Story = { render: () => <Live status={LOCAL_ONLY} /> };

/** Not signed in to GitHub: step 2 asks to connect an account. */
export const SignedOut: Story = {
  decorators: [
    (S) => (
      <SampleGitHubProvider initial={mockSession('unauthenticated')}>
        <S />
      </SampleGitHubProvider>
    ),
  ],
  render: () => <Live status={READY_TO_PUSH} />,
};

/** No repository yet: link to GitHub (sign-in first) or to a local repository. */
export const NotLinked: Story = { render: () => <Live status={NOT_LINKED} /> };

/** The Git storage on this machine cannot be read: Retry, or unlink the scenario. */
export const StorageDamaged: Story = { render: () => <Live status={STORAGE_DAMAGED} /> };

/** Unlink: what stays, where the history goes, and the commits that exist only here. */
export const Unlink: Story = {
  render: () => <Live status={AHEAD_WITH_CHANGES} />,
  play: async ({ canvasElement }) => {
    await userEvent.click(
      await within(canvasElement).findByRole('button', { name: 'Unlink from the repository' }),
    );
  },
};

/** The branch menu: base and work branches with where they live, and New branch. */
export const BranchMenuOpen: Story = {
  render: () => <Live status={AHEAD_WITH_CHANGES} />,
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'tune-valve' }));
  },
};

/** The commit review: changes on the left, the diff of the selected one, the message. */
export const CommitReview: Story = {
  render: () => <Live status={AHEAD_WITH_CHANGES} initial={{ message: 'Tune the inlet valve model' }} />,
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Review and commit' }));
  },
};

/** No author in the settings yet: the review asks for it before the message. */
export const CommitAsksAuthor: Story = {
  render: () => (
    <Live
      status={AHEAD_WITH_CHANGES}
      initial={{ message: 'Tune the inlet valve model' }}
      onPrepareCommit={() => ({
        id: 'prep-1',
        branch: AHEAD_WITH_CHANGES.branch,
        changes: AHEAD_WITH_CHANGES.changes,
        author: { name: '', email: '' },
      })}
    />
  ),
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Review and commit' }));
  },
};

/** The branch changed since the review: nothing is committed, Review again prepares it anew. */
export const CommitStale: Story = {
  render: () => (
    <Live status={AHEAD_WITH_CHANGES} staleReview initial={{ message: 'Tune the inlet valve model' }} />
  ),
  play: async ({ canvasElement }) => {
    const c = within(canvasElement);
    await userEvent.click(await c.findByRole('button', { name: 'Review and commit' }));
    await userEvent.click(await c.findByRole('button', { name: 'Commit 4 changes' }));
  },
};

/** Push lists the commits it will send before sending them. */
export const PushPreview: Story = {
  render: () => <Live status={READY_TO_PUSH} />,
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Review and push' }));
  },
};

/** Link to a local repository: the path, then the branch and the folder. */
export const LinkLocal: Story = {
  render: () => <Live status={NOT_LINKED} />,
  play: async ({ canvasElement }) => {
    await userEvent.click(
      await within(canvasElement).findByRole('button', { name: 'Link to a local repository' }),
    );
  },
};

/** The pull request: what it proposes, the title and the description, then Open. */
export const PullRequest: Story = {
  render: () => <Live status={UP_TO_DATE} />,
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Open a pull request' }));
  },
};

/** Loading: the skeleton shows after a second. */
export const Loading: Story = { args: { loading: true } };

/** A later read failed: the state read before stays, with when it was read, the cause and Retry. */
export const NotRefreshed: Story = {
  args: {
    stale: { reason: 'The Heracles backend did not answer in 10 s.', asOf: new Date(), onRetry: noop },
  },
};

/** The state could not be read: the cause and Retry. */
export const Failed: Story = {
  args: { error: 'The Heracles backend did not answer in 10 s.', onRetry: noop },
};
