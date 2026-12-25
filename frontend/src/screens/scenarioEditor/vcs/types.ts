import type {
  LocalSource,
  RemoteSource,
  RepositoryBrowse,
} from '../../../features/scenarios/dialogs/repositories';

/** How a file changed since the last commit; mirrors `heracles.v1.ChangeKind`. */
export type ChangeKind = 'added' | 'deleted' | 'modified';

/** One change the next commit records; mirrors `heracles.v1.Change` with a short summary. */
export interface VcsChange {
  /** Relative to the scenario's src/ folder: "files/plc/plant.py", "scenario.yaml". */
  path: string;
  kind: ChangeKind;
  /** "+4 -2", "new", "topology". */
  summary: string;
  /** The unified diff, in a review or a file's change. */
  patch?: string;
  /** Why there is no diff: a side is not text, or it is over the limits. */
  noPatch?: 'binary' | 'too-large';
}

/** Who a commit is by: the settings vcs.author_name and vcs.author_email. */
export interface CommitAuthor {
  name: string;
  email: string;
}

/** What unlinking a scenario would leave without another copy; read from `heracles.v1.RemovalReport`. */
export interface UnlinkCheck {
  revision: string;
  /** Each branch with commits that exist only here: "tune-valve: 2 commits". */
  onlyHere: readonly string[];
  /** The scenario's Git storage cannot be read, so nothing is known of its commits. */
  damaged?: boolean;
  /** Why the backend would refuse the unlink now; shown in place of the button. */
  refusal?: string;
}

/** A commit of the branch's history. */
export interface VcsCommit {
  hash: string;
  message: string;
  author: string;
  at: Date;
  /** A branch on GitHub has it. */
  onGitHub: boolean;
}

/** A branch the scenario can show: the base it came from, or a work branch. */
export interface VcsBranch {
  name: string;
  role: 'base' | 'work';
  /** The branch exists on GitHub. */
  onGitHub: boolean;
  /** Commits only this machine has, known for the branch shown. */
  localOnly: number;
}

/**
 * Whether the remote state is known; mirrors `heracles.v1.RemoteFreshness`, with UNVERIFIABLE
 * reported as failed: the last check did not complete.
 */
export type Freshness = 'current' | 'stale' | 'unknown' | 'failed';

/** The branch against its copy on GitHub, from the commits each has alone. */
export type Relation = 'same' | 'ahead' | 'behind' | 'diverged';

/** The scenario's repository on GitHub and how the branch compares with its copy there. */
export interface VcsRemote {
  /** "owner/name". */
  repository: string;
  freshness: Freshness;
  /** When GitHub was last checked, whether or not that check failed. */
  checkedAt?: Date;
  relation: Relation;
  /** Commits here that GitHub lacks. */
  ahead: number;
  /** Commits on GitHub that are not here. */
  behind: number;
}

/** The version control state of a scenario; mirrors `heracles.v1.VersionControlStatus`. */
export interface VcsStatus {
  /** The scenario is linked to a Git repository. */
  linked: boolean;
  /** Why its Git storage cannot be read: it is linked, though `linked` is false, and can be unlinked. */
  damaged?: string;
  /** The scenario's id, as the history names it. */
  scenario: string;
  /** The branch the scenario shows. */
  branch: string;
  /** The branch the scenario came from: "main". */
  base: string;
  branches: readonly VcsBranch[];
  changes: readonly VcsChange[];
  /** The current branch's commits, newest first. */
  history: readonly VcsCommit[];
  /** The history has older commits than the ones listed. */
  historyMore?: boolean;
  /** Commits of the current branch that its base lacks; a pull request can merge them. */
  aheadOfBase: number;
  /** Commits of the base branch on GitHub that the current branch lacks. */
  behindBase: number;
  /** Absent for a local repository with no GitHub link. */
  remote?: VcsRemote;
}

/** A commit ready for confirmation: exactly the changes it records; `heracles.v1.Preparation`. */
export interface Preparation {
  id: string;
  branch: string;
  changes: readonly VcsChange[];
  /** The author the settings name; the review asks for what is empty. */
  author: CommitAuthor;
  /** The commit records the secrets this host stores in clear, not the placeholder. */
  includeSecrets?: boolean;
}

/** How a commit ended: recorded, or refused because the branch or the review changed since. */
export type CommitResult = 'committed' | 'stale';

/**
 * The status with the preconditions every mutation presents: the source revision and binding
 * state it was read at, and the head the client saw.
 */
export interface VcsView {
  status: VcsStatus;
  revision: string;
  /** Binding.state; empty when not linked. */
  binding: string;
  /** The selected branch's head, whose history the view shows. */
  head: string;
}

/** What a mutation did to the sources: a new revision to adopt, or sources to read again. */
export interface SourcesChange {
  revision: string;
  /** src/ was replaced: everything the editor shows must be read again. */
  replaced: boolean;
}

/** What a pull request from the work branch would propose; mirrors `GitHubPullRequestPreview`. */
export interface PullRequestPreview {
  /** The GitHub account the pull request is opened as. */
  account: string;
  /** "owner/name:branch" of each side. */
  head: string;
  base: string;
  /** What a new one would hold; zero when it is blocked or one is open. */
  commits: number;
  files: number;
  /** Why a new pull request cannot be opened from here. */
  blocked?: string;
  /** The pair's pull request already open. */
  open?: { number: number; url: string; title: string };
  title: string;
  body: string;
  /** What Create confirms: the binding and the head the preview read. */
  confirm: { binding: string; headSha: string };
}

/** The pull request opened, or the open one reused. */
export interface PullRequestResult {
  number: number;
  url: string;
  reused: boolean;
}

/**
 * The VersionControlService calls of one scenario. Every write presents the view it was decided
 * on, so a state that moved since is refused instead of acted on.
 */
export interface VcsCalls {
  /** The status, with the branches and the history (GetStatus). */
  load: () => Promise<VcsView>;
  switchBranch: (view: VcsView, name: string) => Promise<SourcesChange>;
  /** Creates a branch from the current head and selects it. */
  createBranch: (view: VcsView, name: string) => Promise<void>;
  /** Reads GitHub again (FetchRemote). */
  fetch: () => Promise<void>;
  /** Fast-forwards to a branch of GitHub as last fetched: the same branch, or the base (UpdateBranch). */
  update: (view: VcsView, source: string) => Promise<SourcesChange>;
  /** Pushes the commits the view shows, and none made since (Push). */
  push: (view: VcsView) => Promise<void>;
  /** Stages a commit of the saved sources (PrepareCommit), with the secrets in clear when asked. */
  prepare: (view: VcsView, includeSecrets: boolean) => Promise<Preparation>;
  /** Records it (Commit), after saving `author` in the settings (PutConfig) when given. */
  commit: (preparationId: string, message: string, author?: CommitAuthor) => Promise<CommitResult>;
  /** What an unlink would leave without another copy (InspectRemoval). */
  inspectUnlink: () => Promise<UnlinkCheck>;
  unlink: (revision: string) => Promise<void>;
  linkLocal: (view: VcsView, to: LocalSource) => Promise<SourcesChange>;
  linkGitHub: (view: VcsView, to: RemoteSource) => Promise<SourcesChange>;
  previewPullRequest: () => Promise<PullRequestPreview>;
  createPullRequest: (
    confirm: PullRequestPreview['confirm'],
    text: { title: string; body: string },
  ) => Promise<PullRequestResult>;
  /** One source file's change since the last commit (DiffFile); undefined when it has none. */
  diffFile: (path: string) => Promise<VcsChange | undefined>;
  /** The reads of the link dialogs. */
  browse: RepositoryBrowse;
}
