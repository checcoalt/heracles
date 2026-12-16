/** A Git repository on the backend's machine and where a scenario sits in it. */
export interface LocalSource {
  /** The repository's path on the backend's filesystem. */
  path: string;
  branch: string;
  /** The scenario's folder in the repository, "." for its root. */
  scenarioPath: string;
}

/** A GitHub repository and where a scenario sits in it. */
export interface RemoteSource {
  owner: string;
  name: string;
  branch: string;
  scenarioPath: string;
}

/** A local repository as the backend read it. */
export interface LocalRepository {
  /** The resolved path. */
  path: string;
  /** The branch HEAD names, or empty. */
  head: string;
  branches: readonly string[];
}

/** A GitHub repository as the backend read it with the signed-in account. */
export interface GitHubRepository {
  owner: string;
  name: string;
  defaultBranch: string;
  branches: readonly string[];
  /** The account may push to it; the GitHub App may still grant less. */
  canPush: boolean;
}

/** The scenarios one branch of a repository holds. */
export interface ScenarioPaths {
  /** Folders holding a scenario, "." first for the repository's root. */
  paths: readonly string[];
  /** GitHub cut the listing: a scenario may still be named by hand. */
  truncated: boolean;
}

/** The reads the repository fields make while the user picks a scenario. */
export interface RepositoryBrowse {
  /** The configured roots and the repositories found under them (InspectRepository with no path). */
  localRepositories: () => Promise<{ roots: readonly string[]; repositories: readonly string[] }>;
  /** A local repository's branches (InspectRepository). */
  inspectLocal: (path: string) => Promise<LocalRepository>;
  /** The scenarios of a local branch (ListRepositoryScenarios). */
  localScenarios: (path: string, branch: string) => Promise<ScenarioPaths>;
  /** A GitHub repository and its branches (InspectRemoteRepository). */
  inspectGitHub: (owner: string, name: string) => Promise<GitHubRepository>;
  /** The scenarios of a GitHub branch (ListRemoteScenarios). */
  gitHubScenarios: (owner: string, name: string, branch: string) => Promise<ScenarioPaths>;
}

/** "owner/name" split, or undefined when it is not one. */
export function parseRepository(text: string): { owner: string; name: string } | undefined {
  const m = /^\s*(?:https:\/\/github\.com\/)?([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?\s*$/.exec(text);
  return m?.[1] && m[2] ? { owner: m[1], name: m[2] } : undefined;
}

/** The last folder of a scenario path, to suggest an id: "scenarios/water" gives "water", "." gives the fallback. */
export function scenarioName(scenarioPath: string, fallback: string): string {
  const last = scenarioPath
    .split('/')
    .filter((p) => p && p !== '.')
    .pop();
  return last ?? fallback;
}

/** The existing scenario an import replaces, as its removal summary confirmed it. */
export interface Replacement {
  token: string;
  revision: string;
}

/** A recovery archive a deleted or unlinked scenario left. */
export interface RecoveryArchive {
  name: string;
  /** The scenario's id when it was saved. */
  scenario: string;
  /** "delete" or "unlink". */
  reason: string;
  createdAt: Date;
  sizeBytes: number;
  branches: number;
  /** Its manifest cannot be read: it cannot be restored. */
  damaged: boolean;
}

/** The calls of the import dialogs of the Scenarios page. */
export interface ImportCalls {
  /** Uploads an exported archive as a new scenario; the signal cancels it. */
  importArchive: (
    file: File,
    id: string,
    progress: (share: number) => void,
    signal?: AbortSignal,
  ) => Promise<void>;
  /** Imports a scenario from a local repository (ImportScenario). */
  importLocal: (from: LocalSource, id: string, replace?: Replacement) => Promise<void>;
  /** Imports a scenario from GitHub (ImportRemoteScenario). */
  importGitHub: (from: RemoteSource, id: string, replace?: Replacement) => Promise<void>;
  /** The recovery archives, newest first; `configured` is false without a recovery folder. */
  recoveries: () => Promise<{ configured: boolean; archives: readonly RecoveryArchive[] }>;
  /** Restores an archive under a new id (RestoreRecovery). */
  restore: (name: string, id: string) => Promise<void>;
  browse: RepositoryBrowse;
}
