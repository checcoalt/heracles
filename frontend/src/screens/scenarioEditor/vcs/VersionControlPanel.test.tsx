import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../../components';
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
  UP_TO_DATE,
  SAMPLE_PULL_REQUESTS,
} from './sampleVcs';
import { sampleRepositoryBrowse } from '../../../features/scenarios/sampleScenarios';
import type { CommitResult, Preparation, VcsStatus } from './types';
import { VersionControlPanel, type VersionControlPanelProps } from './VersionControlPanel';
import { branchNameProblem } from './vcsText';

const noop = () => undefined;

/** A commit prepared from `changes`, with the author already in the settings. */
const prepared = (changes = AHEAD_WITH_CHANGES.changes): Preparation => ({
  id: 'prep-1',
  branch: 'tune-valve',
  changes,
  author: { name: 'Octo Lab', email: 'octo@example.org' },
});

/** `status` once a check of GitHub failed. */
const checkFailed = (status: VcsStatus): VcsStatus => ({
  ...status,
  ...(status.remote && { remote: { ...status.remote, freshness: 'failed' } }),
});

/** The panel's props with actions that do nothing. */
const panelProps = (status: VcsStatus): VersionControlPanelProps => ({
  status,
  onSwitchBranch: noop,
  onCreateBranch: noop,
  onFetch: noop,
  onUpdate: noop,
  onPush: noop,
  pullRequests: SAMPLE_PULL_REQUESTS,
  browse: sampleRepositoryBrowse(),
  onPrepareCommit: () => prepared(status.changes),
  onCommit: () => 'committed',
  onLinkGitHub: noop,
  onLinkLocal: noop,
  onInspectUnlink: () => Promise.resolve({ revision: 'r1', onlyHere: [] }),
  onUnlink: noop,
});

function renderPanel(
  status: VcsStatus,
  props: Partial<VersionControlPanelProps> = {},
  session: 'authorized' | 'unauthenticated' = 'authorized',
) {
  const wrap = (children: ReactNode) => (
    <ToastProvider>
      <SampleGitHubProvider initial={mockSession(session)} userDelayMs={10}>
        {children}
      </SampleGitHubProvider>
    </ToastProvider>
  );
  return render(wrap(<VersionControlPanel {...panelProps(status)} {...props} />));
}

/** Opens the branch menu and waits for it to take focus. */
async function openBranchMenu(name: string) {
  const trigger = screen.getByRole('button', { name });
  await userEvent.click(trigger);
  const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
  if (!menu) throw new Error('no menu');
  return menu;
}

describe('vcs text', () => {
  it('refuses branch names Git does not take', () => {
    expect(branchNameProblem('', [])).toBe('Enter a name for the branch.');
    expect(branchNameProblem('my branch', [])).toMatch(/no spaces/);
    expect(branchNameProblem('a..b', [])).toMatch(/no two dots/);
    expect(branchNameProblem('-x', [])).toMatch(/Start and end/);
    expect(branchNameProblem('main', ['main'])).toBe('There is already a branch named main.');
    expect(branchNameProblem('try/new-setpoints', ['main'])).toBeUndefined();
  });
});

/** The step names in order, each with its state word for screen readers. */
const stepStates = () =>
  [
    ...screen
      .getByRole('list', { name: 'From your changes to a pull request' })
      .querySelectorAll(':scope > li .hs-step__title'),
  ].map((t) => t.textContent);

describe('VersionControlPanel steps', () => {
  it('shows where the scenario stands and makes Commit the step to do with changes pending', () => {
    renderPanel(AHEAD_WITH_CHANGES);
    expect(screen.getByText('from main')).toBeTruthy();
    expect(screen.getByText('octo-lab/swat-s1')).toBeTruthy();
    expect(screen.getByText('4 changes not in a commit')).toBeTruthy();
    expect(stepStates()).toEqual([
      'In progress: Commit',
      'Not started: Publish to GitHub',
      'Not started: Propose to main',
    ]);
    const changes = screen.getByRole('list', { name: '4 changes not committed' });
    expect(within(changes).getAllByRole('listitem')[3]?.textContent).toBe('AAdded: files/notes/README.mdnew');
    const primaries = document.querySelectorAll('.hs-btn--primary');
    expect(primaries).toHaveLength(1);
    expect(primaries[0]?.textContent).toBe('Review and commit');
  });

  it('moves to Publish once committed, with the commits it will send', () => {
    renderPanel(READY_TO_PUSH);
    expect(screen.getByText('1 commit only on this machine')).toBeTruthy();
    expect(stepStates()[0]).toBe('Done: Commit');
    expect(
      within(screen.getByRole('list', { name: 'Commits to send' })).getAllByRole('listitem'),
    ).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Review and push' }).className).toContain('hs-btn--primary');
  });

  it('asks to pull first when GitHub is ahead', async () => {
    const onUpdate = vi.fn();
    renderPanel(BEHIND, { onUpdate });
    expect(screen.getByText('GitHub has 2 newer commits')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Pull 2 commits' }));
    expect(onUpdate).toHaveBeenCalledExactlyOnceWith('tune-valve');
  });

  it('brings in the commits of the base branch, before anything is proposed to it', async () => {
    const onUpdate = vi.fn();
    renderPanel(BASE_MOVED, { onUpdate });
    await userEvent.click(screen.getByRole('button', { name: 'Update from main' }));
    expect(onUpdate).toHaveBeenCalledExactlyOnceWith('main');
  });

  it('proposes commits also when the base branch moved', () => {
    renderPanel({ ...UP_TO_DATE, behindBase: 2 });
    expect(screen.queryByRole('button', { name: 'Update from main' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Open a pull request' })).toBeTruthy();
  });

  it('puts a problem with GitHub first in the sync line', () => {
    renderPanel(DIVERGED_CHECK_FAILED);
    expect(screen.getByText('The last check of GitHub failed, 14:02')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Pull/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /push/i })).toBeNull();
  });

  it('sends commits though the last check failed, and says why it did', async () => {
    const onFetch = vi.fn(() => Promise.reject(new Error("The branch's history is incomplete.")));
    renderPanel(checkFailed(READY_TO_PUSH), { onFetch });
    expect(screen.getByRole('button', { name: 'Review and push' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Check GitHub' }));
    // In the toast, and in the panel, where it stays.
    expect(await screen.findAllByText("The branch's history is incomplete.")).toHaveLength(2);
  });

  it('offers a pull request though the last check failed', () => {
    renderPanel(checkFailed(UP_TO_DATE));
    expect(screen.getByRole('button', { name: 'Open a pull request' })).toBeTruthy();
    expect(screen.queryByText('up to date')).toBeNull();
  });

  it('counts the commits older than the history shown', async () => {
    const remote = READY_TO_PUSH.remote;
    renderPanel({ ...READY_TO_PUSH, historyMore: true, ...(remote && { remote: { ...remote, ahead: 60 } }) });
    expect(screen.getByText('and 59 older')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Review and push' }));
    const dialog = screen.getByRole('dialog', { name: 'Push 60 commits to GitHub' });
    expect(within(dialog).getAllByRole('listitem')).toHaveLength(1);
    expect(within(dialog).getByText('and 59 older')).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Push 60 commits' }));
    expect(await screen.findByText('Pushed 60 commits to octo-lab/swat-s1')).toBeTruthy();
  });

  it('says why the pull request could not be read, and reads it again on Retry', async () => {
    const preview = vi
      .fn(SAMPLE_PULL_REQUESTS.preview)
      .mockRejectedValueOnce(new Error('GitHub is not reachable.'));
    renderPanel(UP_TO_DATE, { pullRequests: { ...SAMPLE_PULL_REQUESTS, preview } });
    await userEvent.click(screen.getByRole('button', { name: 'Open a pull request' }));
    const dialog = screen.getByRole('dialog', { name: 'Open a pull request' });
    expect(await within(dialog).findByText('GitHub is not reachable.')).toBeTruthy();
    expect(within(dialog).queryByText('Reading GitHub.')).toBeNull();
    expect(within(dialog).queryByRole('button', { name: 'Open pull request' })).toBeNull();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Retry' }));
    const title = await within(dialog).findByRole('textbox', { name: 'Title' });
    expect(document.activeElement).toBe(title);
    expect(within(dialog).queryByText('GitHub is not reachable.')).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Open pull request' })).toBeTruthy();
  });

  it('says that a pull request did not complete, with the reason', async () => {
    const create = () => Promise.reject(new Error('The pull request may have reached GitHub.'));
    renderPanel(UP_TO_DATE, { pullRequests: { preview: SAMPLE_PULL_REQUESTS.preview, create } });
    await userEvent.click(screen.getByRole('button', { name: 'Open a pull request' }));
    const dialog = screen.getByRole('dialog', { name: 'Open a pull request' });
    await within(dialog).findByRole('textbox', { name: 'Title' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Open pull request' }));
    expect(await within(dialog).findByText('The pull request did not complete.')).toBeTruthy();
    expect(within(dialog).getByText('The pull request may have reached GitHub.')).toBeTruthy();
  });

  it('reads the pull request again after a failure, and keeps what was typed', async () => {
    const first = await SAMPLE_PULL_REQUESTS.preview();
    const confirm = { ...first.confirm, headSha: 'bbbb' };
    const preview = vi
      .fn()
      .mockResolvedValueOnce(first)
      .mockResolvedValue({ ...first, confirm });
    const create = vi
      .fn()
      .mockRejectedValueOnce(new Error('The branch moved.'))
      .mockResolvedValue({ number: 7, url: 'https://github.com/o/r/pull/7', reused: false });
    renderPanel(UP_TO_DATE, { pullRequests: { preview, create } });
    await userEvent.click(screen.getByRole('button', { name: 'Open a pull request' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Open a pull request' }));
    await userEvent.type(await dialog.findByRole('textbox', { name: 'Title' }), ', again');
    await userEvent.click(dialog.getByRole('button', { name: 'Open pull request' }));
    expect(await dialog.findByText('The branch moved.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Open pull request' }));
    expect(create).toHaveBeenLastCalledWith(
      confirm,
      expect.objectContaining({ title: 'Tune the inlet valve model, again' }),
    );
  });

  it('says that the pull request shown is old when it could not be read again', async () => {
    const preview = vi
      .fn(SAMPLE_PULL_REQUESTS.preview)
      .mockImplementationOnce(SAMPLE_PULL_REQUESTS.preview)
      .mockRejectedValue(new Error('GitHub is not reachable.'));
    renderPanel(UP_TO_DATE, {
      pullRequests: { preview, create: () => Promise.reject(new Error('Refused.')) },
    });
    await userEvent.click(screen.getByRole('button', { name: 'Open a pull request' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Open a pull request' }));
    await dialog.findByRole('textbox', { name: 'Title' });
    await userEvent.click(dialog.getByRole('button', { name: 'Open pull request' }));
    expect(
      await dialog.findByText(/Showing the pull request as of .* GitHub is not reachable\./),
    ).toBeTruthy();
  });

  it('offers a pull request once the work branch is published, and opens it as previewed', async () => {
    const create = vi.fn(() =>
      Promise.resolve({ number: 7, url: 'https://github.com/o/r/pull/7', reused: false }),
    );
    renderPanel(UP_TO_DATE, { pullRequests: { preview: SAMPLE_PULL_REQUESTS.preview, create } });
    expect(screen.getByText('Up to date with GitHub')).toBeTruthy();
    expect(stepStates().slice(0, 2)).toEqual(['Done: Commit', 'Done: Publish to GitHub']);
    await userEvent.click(screen.getByRole('button', { name: 'Open a pull request' }));
    const dialog = screen.getByRole('dialog', { name: 'Open a pull request' });
    const title = await within(dialog).findByRole('textbox', { name: 'Title' });
    expect((title as HTMLInputElement).value).toBe('Tune the inlet valve model');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Open pull request' }));
    expect(create).toHaveBeenCalledWith(
      { binding: 'b1', headSha: 'aaaa' },
      { title: 'Tune the inlet valve model', body: 'Two commits from Heracles.' },
    );
    expect(await screen.findByText('Opened pull request #7')).toBeTruthy();
  });

  it('shows the pull request already open instead of opening another', async () => {
    const open = { number: 3, url: 'https://github.com/o/r/pull/3', title: 'Earlier work' };
    renderPanel(UP_TO_DATE, {
      pullRequests: {
        preview: async () => ({ ...(await SAMPLE_PULL_REQUESTS.preview()), open }),
        create: SAMPLE_PULL_REQUESTS.create,
      },
    });
    await userEvent.click(screen.getByRole('button', { name: 'Open a pull request' }));
    expect(await screen.findByRole('link', { name: /^Earlier work/ })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: 'Title' })).toBeNull();
  });

  it('asks to check GitHub when the remote was never verified', () => {
    renderPanel({
      ...UP_TO_DATE,
      ...(UP_TO_DATE.remote && { remote: { ...UP_TO_DATE.remote, freshness: 'unknown' } }),
    });
    expect(screen.getByText('Not checked with GitHub yet')).toBeTruthy();
    expect(screen.getByText('Check GitHub to compare this branch with its copy there.')).toBeTruthy();
  });

  it('on the base branch, proposing starts with a new branch', async () => {
    renderPanel(ON_BASE);
    expect(screen.getByText('You are on main: start a branch to propose changes to it.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'New branch' }));
    expect(screen.getByRole('dialog', { name: 'New branch from main' })).toBeTruthy();
  });

  it('skips publishing and proposing for a repository on this machine only', () => {
    renderPanel(LOCAL_ONLY);
    expect(stepStates().slice(1)).toEqual(['Skipped: Publish to GitHub', 'Skipped: Propose to main']);
    expect(screen.queryByRole('button', { name: 'Check GitHub' })).toBeNull();
  });

  it('asks to connect a GitHub account before publishing', async () => {
    renderPanel(READY_TO_PUSH, {}, 'unauthenticated');
    expect(screen.getByText('Connect a GitHub account to check and send commits.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Check GitHub' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Connect GitHub account' }));
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('shows the history in its own tab', async () => {
    renderPanel(AHEAD_WITH_CHANGES);
    await userEvent.click(screen.getByRole('tab', { name: /History/ }));
    const history = screen.getByRole('list', { name: 'History of tune-valve' });
    expect(within(history).getAllByText('Only here')).toHaveLength(1);
    expect(within(history).getAllByText('On GitHub')).toHaveLength(3);
  });

  it('offers the two ways to link when not under version control', () => {
    renderPanel(NOT_LINKED);
    expect(screen.getByText('Not under version control')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Link to GitHub' }).className).toContain('hs-btn--primary');
  });

  it('links to a local repository once the path, branch and folder are chosen', async () => {
    const onLinkLocal = vi.fn();
    renderPanel(NOT_LINKED, { onLinkLocal });
    await userEvent.click(screen.getByRole('button', { name: 'Link to a local repository' }));
    const dialog = screen.getByRole('dialog', { name: 'Link to a local repository' });
    await userEvent.type(
      within(dialog).getByRole('textbox', { name: 'Repository path' }),
      '/home/you/labs/plants',
    );
    await userEvent.click(within(dialog).getByRole('button', { name: 'Find scenarios' }));
    await within(dialog).findByText(/^On main:/);
    const folder = within(dialog).getByRole('textbox', { name: 'Scenario folder' });
    await userEvent.clear(folder);
    await userEvent.type(folder, 'scenarios/new-lab');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Link' }));
    expect(onLinkLocal).toHaveBeenCalledWith({
      path: '/home/you/labs/plants',
      branch: 'main',
      scenarioPath: 'scenarios/new-lab',
    });
    expect(await screen.findByText('The scenario is under version control.')).toBeTruthy();
  });

  it('keeps the link dialog open with the reason when the backend refuses', async () => {
    const onLinkLocal = vi.fn(() => Promise.reject(new Error('The folder holds another scenario.')));
    renderPanel(NOT_LINKED, { onLinkLocal });
    await userEvent.click(screen.getByRole('button', { name: 'Link to a local repository' }));
    const dialog = screen.getByRole('dialog', { name: 'Link to a local repository' });
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Repository path' }), '/r');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Find scenarios' }));
    // The branch's scenarios are listed: the first is the folder proposed, filled in a moment later.
    await within(dialog).findByText(/^On main:/);
    const folder = within(dialog).getByRole<HTMLInputElement>('textbox', { name: 'Scenario folder' });
    await waitFor(() => {
      expect(folder.value).not.toBe('');
    });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Link' }));
    expect(await within(dialog).findByText('The folder holds another scenario.')).toBeTruthy();
  });

  it('tells a failed action in a toast', async () => {
    const onFetch = vi.fn(() => Promise.reject(new Error('GitHub is not reachable.')));
    renderPanel(UP_TO_DATE, { onFetch });
    await userEvent.click(screen.getByRole('button', { name: 'Check GitHub' }));
    expect(await screen.findByText('Could not check GitHub.')).toBeTruthy();
    expect(screen.getByText('GitHub is not reachable.')).toBeTruthy();
  });

  it('shows Retry when the state could not be read', async () => {
    const onRetry = vi.fn();
    renderPanel(AHEAD_WITH_CHANGES, { error: 'Timed out.', onRetry });
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });
});

describe('VersionControlPanel branches', () => {
  it('lists branches with where they live and refuses to switch with changes, saying why', async () => {
    const onSwitchBranch = vi.fn();
    renderPanel(AHEAD_WITH_CHANGES, { onSwitchBranch });
    const menu = await openBranchMenu('tune-valve');
    expect(within(menu).getByText('base, on GitHub')).toBeTruthy();
    expect(within(menu).getByText('2 commits only here')).toBeTruthy();
    await userEvent.click(within(menu).getByRole('menuitem', { name: /^main/, hidden: true }));
    expect(onSwitchBranch).not.toHaveBeenCalled();
    const refusal = screen.getByText(/main is not shown/);
    expect(refusal.getAttribute('role')).toBe('alert');
    expect(refusal.textContent).toBe(
      'main is not shown: switching needs the changes committed first. Commit them in Next steps, then switch.',
    );
  });

  /** The panel with a switch to main refused, and how to show it a later status. */
  const refuseMain = async () => {
    const panel = (status: VcsStatus) => (
      <ToastProvider>
        <VersionControlPanel {...panelProps(status)} />
      </ToastProvider>
    );
    const { rerender } = render(panel(AHEAD_WITH_CHANGES));
    const choose = async () => {
      const menu = await openBranchMenu('tune-valve');
      await userEvent.click(within(menu).getByRole('menuitem', { name: /^main/, hidden: true }));
    };
    await choose();
    return {
      choose,
      show: (status: VcsStatus) => {
        rerender(panel(status));
      },
    };
  };

  it.each([
    ['everything is committed', { ...AHEAD_WITH_CHANGES, changes: [] }],
    ['the branch is shown, with changes', { ...AHEAD_WITH_CHANGES, branch: 'main' }],
    [
      'the branch is gone',
      { ...AHEAD_WITH_CHANGES, branches: AHEAD_WITH_CHANGES.branches.filter((b) => b.name !== 'main') },
    ],
  ])('takes the refusal to switch away once %s', async (_, status) => {
    const { show } = await refuseMain();
    expect(screen.getByText(/main is not shown/)).toBeTruthy();
    show(status);
    expect(screen.queryByText(/main is not shown/)).toBeNull();
    // The state from before does not bring it back.
    show(AHEAD_WITH_CHANGES);
    expect(screen.queryByText(/main is not shown/)).toBeNull();
  });

  it('keeps the refusal, with nothing new to announce, when only the number of changes moves', async () => {
    const { show } = await refuseMain();
    const alert = screen.getByText(/main is not shown/);
    const told = alert.textContent;
    show({ ...AHEAD_WITH_CHANGES, changes: AHEAD_WITH_CHANGES.changes.slice(0, 2) });
    expect(screen.getByText(/main is not shown/)).toBe(alert);
    expect(alert.textContent).toBe(told);
  });

  it('announces the refusal again, as a new alert, when the same switch is refused again', async () => {
    const { choose } = await refuseMain();
    const first = screen.getByText(/main is not shown/);
    await choose();
    expect(screen.getByText(/main is not shown/)).not.toBe(first);
  });

  it('switches when everything is committed', async () => {
    const onSwitchBranch = vi.fn();
    renderPanel(UP_TO_DATE, { onSwitchBranch });
    const menu = await openBranchMenu('tune-valve');
    await userEvent.click(within(menu).getByRole('menuitem', { name: /^main/, hidden: true }));
    expect(onSwitchBranch).toHaveBeenCalledWith('main');
  });

  it('validates a new branch name on blur and on submit', async () => {
    const onCreateBranch = vi.fn();
    renderPanel(UP_TO_DATE, { onCreateBranch });
    const menu = await openBranchMenu('tune-valve');
    await userEvent.click(
      within(menu).getByRole('menuitem', { name: 'New branch from tune-valve', hidden: true }),
    );
    const dialog = screen.getByRole('dialog', { name: 'New branch from tune-valve' });
    const field = within(dialog).getByRole('textbox', { name: 'Branch name' });
    await userEvent.type(field, 'my branch');
    expect(within(dialog).queryByText(/no spaces/)).toBeNull();
    await userEvent.tab();
    expect(within(dialog).getByText(/no spaces/)).toBeTruthy();
    await userEvent.clear(field);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create branch' }));
    expect(within(dialog).getByText('Enter a name for the branch.')).toBeTruthy();
    await userEvent.type(field, 'try-setpoints{Enter}');
    expect(onCreateBranch).toHaveBeenCalledWith('try-setpoints');
  });
});

describe('VersionControlPanel commit review', () => {
  it('requires a message, shows the diff of the selected change, and commits the prepared changes', async () => {
    const onCommit = vi.fn((): CommitResult => 'committed');
    renderPanel(AHEAD_WITH_CHANGES, {
      onCommit,
    });
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    const dialog = screen.getByRole('dialog', { name: 'Commit 4 changes to tune-valve' });
    expect(within(dialog).getByText('Recorded locally; Push sends them to GitHub later.')).toBeTruthy();
    expect(within(dialog).getByRole('region', { name: 'Changes to files/plc/plant.py' })).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: /plc2\.st/ }));
    expect(within(dialog).getByRole('region', { name: 'Changes to files/plc/plc2.st' })).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Commit 4 changes' }));
    expect(onCommit).not.toHaveBeenCalled();
    expect(within(dialog).getByText(/Write a message that says what changed/)).toBeTruthy();
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Commit message' }), 'Tune the valve');
    expect(within(dialog).queryByText(/Write a message that says what changed/)).toBeNull();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Commit 4 changes' }));
    expect(onCommit).toHaveBeenCalledWith('prep-1', 'Tune the valve', undefined);
    expect(screen.queryByRole('dialog', { name: 'Commit 4 changes to tune-valve' })).toBeNull();
  });

  it('keeps the message typed in the panel and gives back the edited one on Cancel', async () => {
    renderPanel(AHEAD_WITH_CHANGES);
    await userEvent.type(screen.getByRole('textbox', { name: 'Commit message' }), 'First');
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    const dialog = screen.getByRole('dialog');
    const field = within(dialog).getByRole('textbox', { name: 'Commit message' });
    expect((field as HTMLTextAreaElement).value).toBe('First');
    await userEvent.type(field, ' draft');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Commit message' }).value).toBe(
      'First draft',
    );
  });

  it('keeps the review open with the reason when the commit fails', async () => {
    const onCommit = () => Promise.reject(new Error('the disk is full'));
    renderPanel(AHEAD_WITH_CHANGES, { onCommit });
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    const dialog = within(await screen.findByRole('dialog'));
    await userEvent.type(dialog.getByRole('textbox', { name: 'Commit message' }), 'Tune');
    await userEvent.click(dialog.getByRole('button', { name: /^Commit \d/ }));
    expect(await dialog.findByText('the disk is full')).toBeTruthy();
    expect(dialog.getByText('Could not commit.')).toBeTruthy();
  });

  it('keeps the push open with the reason when it fails', async () => {
    renderPanel(READY_TO_PUSH, { onPush: () => Promise.reject(new Error('GitHub did not answer')) });
    await userEvent.click(screen.getByRole('button', { name: 'Review and push' }));
    const dialog = within(await screen.findByRole('dialog'));
    await userEvent.click(dialog.getByRole('button', { name: /^Push \d/ }));
    expect(await dialog.findByText('GitHub did not answer')).toBeTruthy();
  });

  it('refuses a stale commit and prepares it again on Review again', async () => {
    let n = 0;
    const onPrepareCommit = vi.fn(() => ({
      ...prepared(),
      id: `prep-${String(++n)}`,
    }));
    const onCommit = vi.fn((id: string): CommitResult => (id === 'prep-1' ? 'stale' : 'committed'));
    renderPanel(AHEAD_WITH_CHANGES, { onCommit, onPrepareCommit, initial: { message: 'Tune' } });
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    const dialog = screen.getByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Commit 4 changes' }));
    expect(within(dialog).getByText('The scenario changed since you reviewed it.')).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Commit 4 changes' }));
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(within(dialog).getByText('Review the changes again first.')).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Review again' }));
    expect(onPrepareCommit).toHaveBeenCalledTimes(2);
    expect(within(dialog).queryByText('The scenario changed since you reviewed it.')).toBeNull();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Commit 4 changes' }));
    expect(onCommit).toHaveBeenLastCalledWith('prep-2', 'Tune', undefined);
  });

  it('asks for the author the settings lack, before the message, and commits with it', async () => {
    const onCommit = vi.fn((): CommitResult => 'committed');
    renderPanel(AHEAD_WITH_CHANGES, {
      onCommit,
      onPrepareCommit: () => ({ ...prepared(), author: { name: 'Octo Lab', email: '' } }),
      initial: { message: 'Tune' },
    });
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    const dialog = within(screen.getByRole('dialog'));
    const name = dialog.getByRole<HTMLInputElement>('textbox', { name: 'Your name' });
    const email = dialog.getByRole('textbox', { name: 'Your email' });
    expect(name.value).toBe('Octo Lab');
    const message = dialog.getByRole('textbox', { name: 'Commit message' });
    expect(email.compareDocumentPosition(message) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Commit 4 changes' }));
    expect(onCommit).not.toHaveBeenCalled();
    expect(dialog.getByText('Enter the email your commits carry.')).toBeTruthy();
    await userEvent.type(email, 'octo@example.org');
    await userEvent.click(dialog.getByRole('button', { name: 'Commit 4 changes' }));
    expect(onCommit).toHaveBeenCalledWith('prep-1', 'Tune', { name: 'Octo Lab', email: 'octo@example.org' });
  });

  it('asks for no author when the settings have one', async () => {
    renderPanel(AHEAD_WITH_CHANGES);
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    expect(screen.queryByRole('textbox', { name: 'Your name' })).toBeNull();
  });

  it('says why a change has no text to show', async () => {
    renderPanel(AHEAD_WITH_CHANGES, {
      onPrepareCommit: () =>
        prepared([
          { path: 'data.csv', kind: 'modified', summary: '+4 B', noPatch: 'too-large' },
          { path: 'logo.png', kind: 'added', summary: 'new', noPatch: 'binary' },
        ]),
    });
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText('Too large to show. The commit records the whole file.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: /logo\.png/ }));
    expect(dialog.getByText('No text to compare: the file is binary.')).toBeTruthy();
  });
});

describe('VersionControlPanel push', () => {
  it('previews the commits it will send, then pushes', async () => {
    const onPush = vi.fn();
    renderPanel(READY_TO_PUSH, { onPush });
    await userEvent.click(screen.getByRole('button', { name: 'Review and push' }));
    const dialog = screen.getByRole('dialog', { name: 'Push 1 commit to GitHub' });
    const list = within(dialog).getByRole('list', { name: 'Commits to push' });
    expect(within(list).getByText('Tune the inlet valve model')).toBeTruthy();
    expect(onPush).not.toHaveBeenCalled();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Push 1 commit' }));
    expect(onPush).toHaveBeenCalledOnce();
    expect(screen.queryByRole('dialog', { name: 'Push 1 commit to GitHub' })).toBeNull();
  });

  it('prepares the commit with the secrets in clear only when asked, and warns in the review', async () => {
    const onPrepareCommit = vi.fn((includeSecrets: boolean) => ({
      ...prepared(),
      ...(includeSecrets && { includeSecrets }),
    }));
    renderPanel(AHEAD_WITH_CHANGES, { onPrepareCommit, initial: { message: 'Tune' } });
    await userEvent.click(screen.getByRole('checkbox', { name: /Include secrets/ }));
    await userEvent.click(screen.getByRole('button', { name: 'Review and commit' }));
    expect(onPrepareCommit).toHaveBeenCalledWith(true);
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText('This commit holds secrets in clear')).toBeTruthy();
    // The choice holds for the commit it was made for, not for the next
    await userEvent.click(dialog.getByRole('button', { name: 'Commit 4 changes' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: /Include secrets/ }).checked).toBe(false);
  });
});

describe('VersionControlPanel refresh', () => {
  it.each([
    ['linked', AHEAD_WITH_CHANGES],
    ['not linked', NOT_LINKED],
    ['damaged', STORAGE_DAMAGED],
  ])('says that the state shown is old when a read failed, %s', async (_, status) => {
    const onRetry = vi.fn();
    renderPanel(status, { stale: { reason: 'The disk is gone.', asOf: new Date(), onRetry } });
    expect(screen.getByText(/Showing the state as of .* The disk is gone\./)).toBeTruthy();
    // The notice comes first: a damaged storage has a Retry of its own under it
    const [retry] = screen.getAllByRole('button', { name: 'Retry' });
    if (!retry) throw new Error('no Retry');
    await userEvent.click(retry);
    expect(onRetry).toHaveBeenCalledOnce();
  });
});

describe('VersionControlPanel secrets', () => {
  it('leaves the secrets out again once no change is left, also when no commit was told', async () => {
    const at = (status: VcsStatus) => (
      <ToastProvider>
        <VersionControlPanel {...panelProps(status)} />
      </ToastProvider>
    );
    const { rerender } = render(at(AHEAD_WITH_CHANGES));
    await userEvent.click(screen.getByRole('checkbox', { name: /Include secrets/ }));
    rerender(at({ ...AHEAD_WITH_CHANGES, changes: [] }));
    rerender(at(AHEAD_WITH_CHANGES));
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: /Include secrets/ }).checked).toBe(false);
  });
});

describe('VersionControlPanel unlink', () => {
  it('names the commits that exist only here, then unlinks at the revision checked', async () => {
    const onUnlink = vi.fn();
    renderPanel(AHEAD_WITH_CHANGES, {
      onInspectUnlink: () => Promise.resolve({ revision: 'r9', onlyHere: ['tune-valve: 2 commits'] }),
      onUnlink,
    });
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Unlink from the repository?' }));
    expect(await dialog.findByText('tune-valve: 2 commits')).toBeTruthy();
    expect(dialog.getByText('These commits exist only here')).toBeTruthy();
    expect(dialog.getByText(/goes to the trash/)).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Unlink' }));
    expect(onUnlink).toHaveBeenCalledWith('r9');
    expect(await screen.findByText('Unlinked. The linked scenario is in the trash.')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('says that no commit exists only here', async () => {
    renderPanel(LOCAL_ONLY);
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    expect(await screen.findByText('No commit exists only here.')).toBeTruthy();
  });

  it('does not offer to unlink while a push is being sent, and keeps a refusal in the dialog', async () => {
    const refusal = 'A push or a pull request is being sent. Wait for it to end, then unlink.';
    const { unmount } = renderPanel(AHEAD_WITH_CHANGES, {
      onInspectUnlink: () => Promise.resolve({ revision: 'r9', onlyHere: [], refusal }),
    });
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    expect(await screen.findByText(refusal)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Unlink' })).toBeNull();
    unmount();
    renderPanel(AHEAD_WITH_CHANGES, { onUnlink: () => Promise.reject(new Error('The sources changed.')) });
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    expect(await screen.findByText('The sources changed.')).toBeTruthy();
  });

  it('checks again after a refusal, so the next try unlinks at the revision of now', async () => {
    const onInspectUnlink = vi
      .fn()
      .mockResolvedValueOnce({ revision: 'r1', onlyHere: [] })
      .mockResolvedValue({ revision: 'r2', onlyHere: ['main: 1 commit'] });
    const onUnlink = vi.fn((revision: string) =>
      revision === 'r2' ? Promise.resolve() : Promise.reject(new Error('The sources changed.')),
    );
    renderPanel(AHEAD_WITH_CHANGES, { onInspectUnlink, onUnlink });
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    expect(await screen.findByText('The sources changed.')).toBeTruthy();
    expect(await screen.findByText('main: 1 commit')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Unlink' }));
    expect(onUnlink.mock.calls).toEqual([['r1'], ['r2']]);
    expect(await screen.findByText('Unlinked. The linked scenario is in the trash.')).toBeTruthy();
  });

  it('does not open again by itself once an unlink whose answer was lost took effect', async () => {
    const panel = (status: VcsStatus) => (
      <ToastProvider>
        <VersionControlPanel
          {...panelProps(status)}
          onUnlink={() => Promise.reject(new Error('The connection was lost.'))}
        />
      </ToastProvider>
    );
    const { rerender } = render(panel(AHEAD_WITH_CHANGES));
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    expect(await screen.findByText('The connection was lost.')).toBeTruthy();
    rerender(panel(NOT_LINKED));
    rerender(panel(AHEAD_WITH_CHANGES));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('says that the check is old when it could not be made again', async () => {
    const onInspectUnlink = vi
      .fn()
      .mockResolvedValueOnce({ revision: 'r1', onlyHere: [] })
      .mockRejectedValue(new Error('The disk is gone.'));
    renderPanel(AHEAD_WITH_CHANGES, {
      onInspectUnlink,
      onUnlink: () => Promise.reject(new Error('Refused.')),
    });
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    expect(await screen.findByText(/Showing the check as of .* The disk is gone\./)).toBeTruthy();
  });

  it('offers to unlink beside Retry when the Git storage is damaged', async () => {
    const onUnlink = vi.fn();
    const onRetry = vi.fn();
    renderPanel(STORAGE_DAMAGED, { onUnlink, onRetry });
    expect(screen.getByText(STORAGE_DAMAGED.damaged ?? '')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Link to GitHub' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledOnce();
    await userEvent.click(screen.getByRole('button', { name: 'Unlink from the repository' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Unlink' }));
    expect(onUnlink).toHaveBeenCalledWith('r1');
  });
});

describe('VersionControlPanel history', () => {
  it('counts the commits only when all of them are listed', () => {
    const { unmount } = renderPanel(UP_TO_DATE);
    expect(screen.getByRole('tab', { name: /^History\s*4$/ })).toBeTruthy();
    unmount();
    renderPanel({ ...UP_TO_DATE, historyMore: true });
    expect(screen.getByRole('tab', { name: /^History$/ })).toBeTruthy();
  });
});
