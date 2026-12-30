import { clock } from '../../../format/clock';
import { useState } from 'react';
import {
  Banner,
  Button,
  Checkbox,
  Dialog,
  EmptyState,
  Menu,
  RelativeTime,
  Skeleton,
  Steps,
  Tabs,
  Tag,
  TextField,
  Textarea,
  useToast,
  type MenuEntry,
  type StepItem,
} from '../../../components';
import {
  BranchIcon,
  CommitIcon,
  FolderRepoIcon,
  GitHubLogo,
  NewBranchIcon,
  PullIcon,
  PullRequestIcon,
  PushIcon,
  RepositoryIcon,
  RefreshIcon,
  TickIcon,
  WarningIcon,
} from '../../../icons';
import { useOptionalGitHub } from '../../../features/github';
import { CommitReviewDialog } from './CommitReviewDialog';
import { LinkDialog } from './LinkDialog';
import { PullRequestDialog, type PullRequestCalls } from './PullRequestDialog';
import { PushPreviewDialog } from './PushPreviewDialog';
import { UnlinkDialog } from './UnlinkDialog';
import type { CommitAuthor, CommitResult, Preparation, UnlinkCheck, VcsStatus } from './types';
import type {
  LocalSource,
  RemoteSource,
  RepositoryBrowse,
} from '../../../features/scenarios/dialogs/repositories';
import { errorMessage } from '../../../format/errorMessage';
import { CHANGE_KIND, branchNameProblem, branchWhere } from './vcsText';
import './VersionControlPanel.css';
import { count } from '../../../format/plural';
import { useSlow } from '../../../hooks/useSlow';
import { LoadFailedNotice, StaleNotice, type StaleNoticeProps } from '../../../features/loading/LoadFailed';

export interface VersionControlPanelProps {
  /** The scenario's version control state (GetStatus); absent while loading. */
  status?: VcsStatus;
  loading?: boolean;
  /** Why the state could not be read; Retry calls `onRetry`. */
  error?: string;
  onRetry?: () => void;
  /** Why a later read failed, and when the state shown was read. */
  stale?: Omit<StaleNoticeProps, 'what'>;
  /** Every action below rejects with the reason it failed, which the panel shows. */
  onSwitchBranch: (name: string) => Promise<void> | void;
  /** Creates a branch from the current one and switches to it (CreateBranch). */
  onCreateBranch: (name: string) => Promise<void> | void;
  /** Reads GitHub again (FetchRemote). */
  onFetch: () => Promise<void> | void;
  /** Brings in a branch of GitHub as last read: the current one's copy, or the base (UpdateBranch). */
  onUpdate: (source: string) => Promise<void> | void;
  /** Sends the commits the push preview listed (Push). */
  onPush: () => Promise<void> | void;
  /** Previews and opens a pull request of the work branch into its base. */
  pullRequests: PullRequestCalls;
  /**
   * Prepares a commit of the current changes (PrepareCommit), with the secrets this host stores in
   * clear when asked.
   */
  onPrepareCommit: (includeSecrets: boolean) => Promise<Preparation> | Preparation;
  /** Records the prepared changes (Commit); 'stale' when the branch changed since. */
  onCommit: (
    preparationId: string,
    message: string,
    author?: CommitAuthor,
  ) => Promise<CommitResult> | CommitResult;
  /** Links the scenario to a GitHub repository; offered once signed in. */
  onLinkGitHub: (to: RemoteSource) => Promise<void> | void;
  onLinkLocal: (to: LocalSource) => Promise<void> | void;
  /** What an unlink would leave without another copy, read when its dialog opens. */
  onInspectUnlink: () => Promise<UnlinkCheck>;
  /** Takes the scenario out of its repository (UnlinkScenario), at the revision checked. */
  onUnlink: (revision: string) => Promise<void> | void;
  /** The reads of the link dialogs. */
  browse: RepositoryBrowse;
  /** How the panel starts, for stories: a commit message already typed. */
  initial?: { message?: string };
}

/**
 * The Version control panel. Where the scenario stands sits on top (branch, repository, sync);
 * below, the work in Git's own order: commit, publish to GitHub, propose to the base branch.
 * Only the step to do now has the primary button; the others say what unlocks them. The history
 * has its own tab.
 */
export function VersionControlPanel({
  status,
  loading = false,
  error,
  onRetry,
  stale,
  onSwitchBranch,
  onCreateBranch,
  onFetch,
  onUpdate,
  onPush,
  pullRequests,
  onPrepareCommit,
  onCommit,
  onLinkGitHub,
  onLinkLocal,
  onInspectUnlink,
  onUnlink,
  browse,
  initial = {},
}: VersionControlPanelProps) {
  const toast = useToast();
  const github = useOptionalGitHub();
  const signedIn = github?.session.status === 'authorized';
  const slow = useSlow(loading);
  const [message, setMessage] = useState(initial.message ?? '');
  // Why the check of GitHub made from here failed.
  const [checkFailure, setCheckFailure] = useState<string>();
  // The branch a switch was refused to, until it is shown or gone, or the changes that stopped it
  // are committed; `times` tells a new refusal from the one already announced.
  const [refusedSwitch, setRefusedSwitch] = useState<{ branch: string; times: number }>();
  const [newBranch, setNewBranch] = useState(false);
  const [branchName, setBranchName] = useState('');
  const [branchError, setBranchError] = useState<string>();
  const [review, setReview] = useState<Preparation>();
  const [pushing, setPushing] = useState(false);
  const [view, setView] = useState<'steps' | 'history'>('steps');
  const [linking, setLinking] = useState<'local' | 'github'>();
  const [unlinking, setUnlinking] = useState(false);
  const [proposing, setProposing] = useState(false);
  const [preparing, setPreparing] = useState(false);
  // Off for each commit: it records each secret as the placeholder unless asked.
  const [withSecrets, setWithSecrets] = useState(false);
  // With no change left, what was chosen for those there were is over
  const nothingToCommit = status?.changes.length === 0;
  if (nothingToCommit && withSecrets) setWithSecrets(false);
  if (
    refusedSwitch &&
    status &&
    (nothingToCommit ||
      refusedSwitch.branch === status.branch ||
      !status.branches.some((b) => b.name === refusedSwitch.branch))
  )
    setRefusedSwitch(undefined);
  // An unlink that worked, also when its answer was lost, leaves nothing to confirm
  if (unlinking && status && !status.linked && !status.damaged) setUnlinking(false);

  /** Runs an action; a failure is told in a toast that starts with `failed`. */
  const attempt = async (action: () => Promise<void> | void, failed: string): Promise<boolean> => {
    try {
      await action();
      return true;
    } catch (e) {
      toast({ tone: 'danger', text: failed, detail: errorMessage(e) });
      return false;
    }
  };

  if (error)
    return (
      <div className="sc-vcs">
        <LoadFailedNotice what="version control" reason={error} onRetry={onRetry} />
      </div>
    );

  if (loading || !status)
    return (
      <div className="sc-vcs" aria-busy>
        <p className="hs-visually-hidden" role="status">
          Loading version control
        </p>
        {slow && (
          <div className="sc-vcs__skeleton">
            {[0.5, 0.9, 0.7, 0.8, 0.6].map((w, i) => (
              <Skeleton key={i} width={w} />
            ))}
          </div>
        )}
      </div>
    );

  const old = stale && <StaleNotice what="the state" {...stale} />;

  const signIn = (then?: () => void) => {
    github?.signIn(then);
  };

  const linkDialog = linking && (
    <LinkDialog
      browse={browse}
      onCancel={() => {
        setLinking(undefined);
      }}
      onLinked={() => {
        setLinking(undefined);
        toast({ tone: 'success', text: 'The scenario is under version control.' });
      }}
      {...(linking === 'local'
        ? { to: 'local', onLink: onLinkLocal }
        : { to: 'github', onLink: onLinkGitHub })}
    />
  );

  const unlink = (
    <>
      <Button
        label="Unlink from the repository"
        variant="ghost"
        size="sm"
        onClick={() => {
          setUnlinking(true);
        }}
      />
      {unlinking && (
        <UnlinkDialog
          inspect={onInspectUnlink}
          onCancel={() => {
            setUnlinking(false);
          }}
          onUnlink={async (revision) => {
            await onUnlink(revision);
            setUnlinking(false);
            toast({ tone: 'success', text: 'Unlinked. The linked scenario is in the trash.' });
          }}
        />
      )}
    </>
  );

  if (status.damaged)
    return (
      <div className="sc-vcs">
        {old}
        <LoadFailedNotice what="version control" reason={status.damaged} onRetry={onRetry} />
        <p>If Retry does not help, unlink the scenario, then link it again.</p>
        {unlink}
      </div>
    );

  if (!status.linked)
    return (
      <div className="sc-vcs">
        {old}
        {linkDialog}
        <EmptyState
          icon={RepositoryIcon}
          title="Not under version control"
          actions={
            <>
              <Button
                label="Link to GitHub"
                variant="primary"
                icon={GitHubLogo}
                onClick={() => {
                  const open = () => {
                    setLinking('github');
                  };
                  if (signedIn) open();
                  else signIn(open);
                }}
              />
              <Button
                label="Link to a local repository"
                icon={FolderRepoIcon}
                onClick={() => {
                  setLinking('local');
                }}
              />
            </>
          }
        >
          Link the scenario to a Git repository to keep its history, try changes on branches, and share it on
          GitHub with pull requests. A local repository works offline.
        </EmptyState>
      </div>
    );

  const { remote, changes } = status;
  const pending = changes.length;
  const unpushed = status.history.filter((c) => !c.onGitHub);
  // The history is a page: a push can send more commits than it lists.
  const older = (remote?.ahead ?? 0) - unpushed.length;
  const switchTo = (name: string) => {
    if (pending > 0) {
      setRefusedSwitch((last) => ({ branch: name, times: (last?.times ?? 0) + 1 }));
      return;
    }
    void attempt(() => onSwitchBranch(name), `Could not switch to ${name}.`);
  };
  /** Prepares the commit and opens its review. */
  const prepare = async () => {
    setPreparing(true);
    await attempt(async () => {
      setReview(await onPrepareCommit(withSecrets));
    }, 'Could not prepare the commit.');
    setPreparing(false);
  };
  const submitBranch = async () => {
    const problem = branchNameProblem(
      branchName,
      status.branches.map((b) => b.name),
    );
    setBranchError(problem);
    if (problem) return;
    const name = branchName.trim();
    const from = status.branch;
    setNewBranch(false);
    setBranchName('');
    if (await attempt(() => onCreateBranch(name), `Could not create ${name}.`))
      toast({ tone: 'success', text: `Created ${name} from ${from}` });
  };
  const fetch = () =>
    void attempt(async () => {
      setCheckFailure(undefined);
      try {
        await onFetch();
      } catch (e) {
        setCheckFailure(errorMessage(e));
        throw e;
      }
    }, 'Could not check GitHub.');

  const branchEntries: MenuEntry[] = [
    { kind: 'group', label: 'Branches' },
    ...status.branches.map((b): MenuEntry => ({
      kind: 'item',
      label: b.name,
      description: branchWhere(b, remote !== undefined),
      icon: b.name === status.branch ? TickIcon : BranchIcon,
      onSelect: () => {
        if (b.name !== status.branch) switchTo(b.name);
      },
    })),
    { kind: 'separator' },
    {
      kind: 'item',
      label: `New branch from ${status.branch}`,
      icon: NewBranchIcon,
      onSelect: () => {
        setBranchError(undefined);
        setNewBranch(true);
      },
    },
  ];

  const onBase = status.branch === status.base;
  const checkFailed = remote?.freshness === 'failed';
  const published = remote?.relation === 'same';
  const unchecked = remote?.freshness === 'unknown';

  /** Where the branch stands, in words, with a tone for the dot before it. */
  const sync = ((): { text: string; tone: 'ok' | 'todo' | 'problem' } => {
    if (checkFailed)
      return {
        text: `The last check of GitHub failed${remote.checkedAt ? `, ${clock(remote.checkedAt)}` : ''}`,
        tone: 'problem',
      };
    if (remote?.relation === 'diverged')
      return { text: 'GitHub and this branch both changed', tone: 'problem' };
    if (pending > 0) return { text: `${count(pending, 'change')} not in a commit`, tone: 'todo' };
    if (!remote) return { text: 'All changes committed', tone: 'ok' };
    if (unchecked) return { text: 'Not checked with GitHub yet', tone: 'todo' };
    if (remote.relation === 'behind')
      return { text: `GitHub has ${count(remote.behind, 'newer commit')}`, tone: 'todo' };
    if (remote.relation === 'ahead')
      return { text: `${count(remote.ahead, 'commit')} only on this machine`, tone: 'todo' };
    return { text: 'Up to date with GitHub', tone: 'ok' };
  })();

  /** Step 1: record the changes in a commit. */
  const commitStep: StepItem =
    pending === 0
      ? { id: 'commit', title: 'Commit', state: 'done', time: 'no changes' }
      : {
          id: 'commit',
          title: 'Commit',
          state: 'current',
          time: count(pending, 'change'),
          actions: (
            <div className="sc-vcs__work">
              <ul className="sc-vcs__changes" aria-label={`${count(pending, 'change')} not committed`}>
                {changes.map((c) => (
                  <li key={c.path} className="sc-vcs__change">
                    <span
                      className={`sc-vcs__kind sc-vcs__kind--${c.kind}`}
                      aria-hidden
                      data-tip={CHANGE_KIND[c.kind].word}
                    >
                      {CHANGE_KIND[c.kind].letter}
                    </span>
                    <span className="hs-visually-hidden">{CHANGE_KIND[c.kind].word}: </span>
                    <span className="sc-vcs__change-path">
                      <span className="sc-vcs__path">{c.path}</span>
                    </span>
                    <span className="sc-vcs__summary">{c.summary}</span>
                  </li>
                ))}
              </ul>
              <Textarea
                label="Commit message"
                value={message}
                placeholder="e.g. Tune the inlet valve"
                hint="Say what changed, in a few words."
                onChange={(e) => {
                  setMessage(e.target.value);
                }}
              />
              <Checkbox
                label="Include secrets"
                description="Passwords, keys and tokens set on this host go into the commit in clear. Anyone who can read the repository can read them."
                checked={withSecrets}
                onChange={(e) => {
                  setWithSecrets(e.target.checked);
                }}
              />
              <div>
                <Button
                  label="Review and commit"
                  icon={CommitIcon}
                  variant="primary"
                  busy={preparing}
                  onClick={() => void prepare()}
                />
              </div>
            </div>
          ),
        };

  /** Step 2: bring the branch and GitHub level: pull what is new there, push what is new here. */
  const publishStep = ((): StepItem => {
    const base = { id: 'publish', title: 'Publish to GitHub' };
    if (!remote)
      return {
        ...base,
        state: 'skipped',
        detail: 'This repository is on this machine only; nothing to publish.',
      };
    if (pending > 0)
      return { ...base, state: 'pending', detail: 'After you commit, your commits are sent from here.' };
    if (!signedIn)
      return {
        ...base,
        state: 'current',
        detail: 'Connect a GitHub account to check and send commits.',
        actions: (
          <Button
            label="Connect GitHub account"
            icon={GitHubLogo}
            variant="primary"
            onClick={() => {
              signIn();
            }}
          />
        ),
      };
    if (unchecked)
      return {
        ...base,
        state: 'current',
        detail: 'Check GitHub to compare this branch with its copy there.',
        actions: <Button label="Check GitHub" icon={RefreshIcon} variant="primary" onClick={fetch} />,
      };
    if (remote.relation === 'diverged')
      return {
        ...base,
        state: 'current',
        time: 'needs a merge',
        actions: (
          <Banner tone="warning" title="GitHub and this branch both have new commits.">
            {`Heracles does not merge: merge them on GitHub or locally, then pull here. Your ${count(remote.ahead, 'commit')} stay safe.`}
          </Banner>
        ),
      };
    if (remote.relation === 'behind')
      return {
        ...base,
        state: 'current',
        time: `${count(remote.behind, 'commit')} to get`,
        detail: 'GitHub is ahead: get its commits before sending yours.',
        actions: (
          <Button
            label={`Pull ${count(remote.behind, 'commit')}`}
            icon={PullIcon}
            variant="primary"
            onClick={() => void attempt(() => onUpdate(status.branch), 'Could not pull.')}
          />
        ),
      };
    if (remote.relation === 'ahead' && remote.ahead > 0)
      return {
        ...base,
        state: 'current',
        time: count(remote.ahead, 'commit'),
        actions: (
          <div className="sc-vcs__work">
            {unpushed.length > 0 && (
              <ul className="sc-vcs__outgoing" aria-label="Commits to send">
                {unpushed.map((c) => (
                  <li key={c.hash}>
                    {c.message} <span className="sc-vcs__mono">{c.hash}</span>
                  </li>
                ))}
              </ul>
            )}
            {unpushed.length > 0 && older > 0 && <p className="sc-vcs__none">and {older} older</p>}
            <div>
              <Button
                label="Review and push"
                icon={PushIcon}
                variant="primary"
                onClick={() => {
                  setPushing(true);
                }}
              />
            </div>
          </div>
        ),
      };
    return { ...base, state: 'done', time: checkFailed ? 'nothing to send' : 'up to date' };
  })();

  /** Step 3: ask to merge the work branch into its base, on GitHub. */
  const proposeStep = ((): StepItem => {
    const base = { id: 'propose', title: `Propose to ${status.base}` };
    if (!remote) return { ...base, state: 'skipped', detail: 'Pull requests need a repository on GitHub.' };
    if (onBase)
      return {
        ...base,
        state: 'pending',
        detail: `You are on ${status.base}: start a branch to propose changes to it.`,
        actions: (
          <Button
            label="New branch"
            icon={NewBranchIcon}
            onClick={() => {
              setBranchError(undefined);
              setNewBranch(true);
            }}
          />
        ),
      };
    if (!published || pending > 0)
      return {
        ...base,
        state: 'pending',
        detail: `Once published, ask to merge ${status.branch} into ${status.base}.`,
      };
    if (status.aheadOfBase === 0 && status.behindBase > 0)
      return {
        ...base,
        state: 'current',
        time: `${count(status.behindBase, 'commit')} to get`,
        detail: `${status.base} has moved on GitHub: work from its latest version.`,
        actions: (
          <Button
            label={`Update from ${status.base}`}
            icon={PullIcon}
            variant="primary"
            onClick={() => void attempt(() => onUpdate(status.base), `Could not update from ${status.base}.`)}
          />
        ),
      };
    if (status.aheadOfBase === 0) return { ...base, state: 'done', time: `nothing new for ${status.base}` };
    return {
      ...base,
      state: 'current',
      time: `${count(status.aheadOfBase, 'commit')} ahead of ${status.base}`,
      actions: (
        <Button
          label="Open a pull request"
          icon={PullRequestIcon}
          variant="primary"
          onClick={() => {
            setProposing(true);
          }}
        />
      ),
    };
  })();

  const history =
    status.history.length === 0 ? (
      <p className="sc-vcs__none">No commits yet.</p>
    ) : (
      <ul className="sc-vcs__history" aria-label={`History of ${status.branch}`}>
        {status.history.map((c) => (
          <li key={c.hash} className="sc-vcs__commit">
            <span className={c.onGitHub ? 'sc-vcs__dot' : 'sc-vcs__dot sc-vcs__dot--here'} aria-hidden />
            <span className="sc-vcs__commit-main">
              <span className="sc-vcs__commit-message">{c.message}</span>
              <span className="sc-vcs__commit-meta">
                <span className="sc-vcs__mono">{c.hash}</span> {c.author}, <RelativeTime value={c.at} />
              </span>
            </span>
            {remote && (
              <Tag label={c.onGitHub ? 'On GitHub' : 'Only here'} tone={c.onGitHub ? 'muted' : 'accent'} />
            )}
          </li>
        ))}
      </ul>
    );

  return (
    <div className="sc-vcs">
      {old}
      {/* Where the scenario stands: branch, repository, sync */}
      <div className="sc-vcs__where">
        <div className="sc-vcs__branch">
          <Menu label={status.branch} icon={BranchIcon} size="sm" entries={branchEntries} />
          {!onBase && <span className="sc-vcs__from">from {status.base}</span>}
        </div>
        {/* An alert is read whole when its text changes: no number of changes in it, and a new one
            for each refusal */}
        {refusedSwitch && (
          <p key={refusedSwitch.times} className="sc-vcs__refusal" role="alert">
            <WarningIcon className="hs-icon" aria-hidden />
            {`${refusedSwitch.branch} is not shown: switching needs the changes committed first. Commit them in Next steps, then switch.`}
          </p>
        )}
        {remote && (
          <p className="sc-vcs__repo">
            <GitHubLogo className="hs-icon" aria-hidden />
            <span className="sc-vcs__mono">{remote.repository}</span>
          </p>
        )}
        <div className="sc-vcs__sync">
          <p className={`sc-vcs__state sc-vcs__state--${sync.tone}`} role="status">
            <span className="sc-vcs__state-dot" aria-hidden />
            {sync.text}
          </p>
          {remote && signedIn && (
            <Button label="Check GitHub" icon={RefreshIcon} variant="ghost" size="sm" onClick={fetch} />
          )}
        </div>
        {checkFailed
          ? checkFailure && <p className="sc-vcs__checked">{checkFailure}</p>
          : remote?.checkedAt && (
              <p className="sc-vcs__checked">
                <RelativeTime value={remote.checkedAt} label="Checked" />
              </p>
            )}
      </div>

      <Tabs
        label="Version control views"
        selected={view}
        onSelect={(id) => {
          setView(id === 'history' ? 'history' : 'steps');
        }}
        tabs={[
          {
            id: 'steps',
            label: 'Next steps',
            panel: (
              <Steps
                label="From your changes to a pull request"
                variant="path"
                steps={[commitStep, publishStep, proposeStep]}
              />
            ),
          },
          {
            id: 'history',
            label: 'History',
            ...(!status.historyMore && { count: status.history.length }),
            panel: history,
          },
        ]}
      />
      <div>{unlink}</div>

      {newBranch && (
        <Dialog
          open
          size="sm"
          title={`New branch from ${status.branch}`}
          dirty={branchName.trim().length > 0}
          dirtyName="the new branch"
          onClose={() => {
            setNewBranch(false);
          }}
          action={{ label: 'Create branch', onClick: () => void submitBranch() }}
        >
          <p>The scenario then shows the new branch; {status.branch} stays as it is.</p>
          <TextField
            label="Branch name"
            mono
            hint="Letters, digits, - and /, such as try-new-setpoints."
            value={branchName}
            error={branchError}
            onChange={(e) => {
              setBranchName(e.target.value);
              if (
                branchError &&
                !branchNameProblem(
                  e.target.value,
                  status.branches.map((b) => b.name),
                )
              )
                setBranchError(undefined);
            }}
            onBlur={() => {
              if (branchName.trim())
                setBranchError(
                  branchNameProblem(
                    branchName,
                    status.branches.map((b) => b.name),
                  ),
                );
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                void submitBranch();
              }
            }}
          />
        </Dialog>
      )}

      {review && (
        <CommitReviewDialog
          preparation={review}
          message={message}
          hasRemote={remote !== undefined}
          onCancel={(m) => {
            setMessage(m);
            setReview(undefined);
          }}
          onCommit={onCommit}
          onReviewAgain={() => void prepare()}
          onCommitted={() => {
            toast({
              tone: 'success',
              text: `Committed ${count(review.changes.length, 'change')} to ${review.branch}`,
            });
            setMessage('');
            setWithSecrets(false);
            setReview(undefined);
          }}
        />
      )}

      {pushing && remote && (
        <PushPreviewDialog
          repository={remote.repository}
          branch={status.branch}
          commits={unpushed}
          older={older}
          onCancel={() => {
            setPushing(false);
          }}
          onPush={async () => {
            await onPush();
            toast({
              tone: 'success',
              text: `Pushed ${unpushed.length > 0 ? count(remote.ahead, 'commit') : status.branch} to ${remote.repository}`,
            });
            setPushing(false);
          }}
        />
      )}

      {proposing && (
        <PullRequestDialog
          calls={pullRequests}
          onCancel={() => {
            setProposing(false);
          }}
          onOpened={(pr) => {
            setProposing(false);
            toast({
              tone: 'success',
              text: `${pr.reused ? 'Pull request' : 'Opened pull request'} #${String(pr.number)}`,
              action: {
                label: 'Open on GitHub',
                onClick: () => {
                  window.open(pr.url, '_blank', 'noopener');
                },
              },
            });
          }}
        />
      )}
      {linkDialog}
    </div>
  );
}
