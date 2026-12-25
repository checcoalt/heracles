import { pretend } from '../../../api/pretend';
import type { PullRequestCalls } from './PullRequestDialog';
import type { CommitAuthor, VcsChange, VcsCommit, VcsStatus } from './types';

const MIN = 60_000;
const ago = (minutes: number) => new Date(Date.now() - minutes * MIN);

/** The author the settings name in the sample. */
export const SAMPLE_AUTHOR: CommitAuthor = { name: 'Octo Lab', email: 'octo@example.org' };

/** The changes not committed yet in the sample: a modified script, a new program, the topology, a new note. */
export const SAMPLE_CHANGES: readonly VcsChange[] = [
  {
    path: 'files/plc/plant.py',
    kind: 'modified',
    summary: '+4 -2',
    patch: `diff --git a/src/files/plc/plant.py b/src/files/plc/plant.py
--- a/src/files/plc/plant.py
+++ b/src/files/plc/plant.py
@@ -2,9 +2,11 @@ import math
 import math

 TANK_AREA_M2 = 1.5  # cross section of the tank
-INFLOW_MAX = 0.02  # m3/s with MV101 open
+INFLOW_MAX = 0.025  # m3/s with MV101 open
+OUTFLOW_MAX = 0.02  # m3/s with P101 running


 def step(level: float, mv101: bool, p101: bool, dt: float) -> float:
     """Advances the tank level by one step of dt seconds."""
-    inflow = 0.02 if mv101 else 0.0
-    outflow = 0.02 if p101 else 0.0
+    inflow = INFLOW_MAX if mv101 else 0.0
+    outflow = OUTFLOW_MAX if p101 else 0.0
     level += (inflow - outflow) * dt / TANK_AREA_M2`,
  },
  {
    path: 'files/plc/plc2.st',
    kind: 'added',
    summary: 'new',
    patch: `--- /dev/null
+++ b/src/files/plc/plc2.st
@@ -0,0 +1,7 @@
+PROGRAM plc2
+  VAR
+    FIT201 AT %IW0 : INT;
+    P101 AT %QX0.0 : BOOL;
+  END_VAR
+  P101 := FIT201 > 10;
+END_PROGRAM`,
  },
  {
    path: 'scenario.yaml',
    kind: 'modified',
    summary: 'topology',
    patch: `--- a/src/scenario.yaml
+++ b/src/scenario.yaml
@@ -14,3 +14,8 @@ nodes:
   - name: plc-1
     type: openplc
     program: files/plc/plc1.st
+  - name: plc-2
+    type: openplc
+    program: files/plc/plc2.st
+    interfaces:
+      - { name: eth0, network: control }`,
  },
  { path: 'files/notes/README.md', kind: 'added', summary: 'new', noPatch: 'too-large' },
];

/** The sample history: one commit made here, three that GitHub has. */
export const SAMPLE_HISTORY: readonly VcsCommit[] = [
  {
    hash: '9f3c2a1',
    message: 'Tune the inlet valve model',
    author: 'Octo Lab',
    at: ago(25),
    onGitHub: false,
  },
  {
    hash: '41be07d',
    message: 'Add the stage 1 historian',
    author: 'Octo Lab',
    at: ago(60 * 26),
    onGitHub: true,
  },
  {
    hash: 'c7d915e',
    message: 'Wire plc-1 to the plant',
    author: 'Octo Lab',
    at: ago(60 * 50),
    onGitHub: true,
  },
  {
    hash: '0a6e3b4',
    message: 'Start the stage 1 scenario',
    author: 'Octo Lab',
    at: ago(60 * 24 * 6),
    onGitHub: true,
  },
];

/** Linked to GitHub on a work branch, one commit ahead, with four changes to commit. */
export const AHEAD_WITH_CHANGES: VcsStatus = {
  linked: true,
  scenario: 'swat-s1',
  branch: 'tune-valve',
  base: 'main',
  branches: [
    { name: 'main', role: 'base', onGitHub: true, localOnly: 0 },
    { name: 'tune-valve', role: 'work', onGitHub: true, localOnly: 1 },
    { name: 'try-historian', role: 'work', onGitHub: false, localOnly: 2 },
  ],
  changes: SAMPLE_CHANGES,
  history: SAMPLE_HISTORY,
  aheadOfBase: 2,
  behindBase: 0,
  remote: {
    repository: 'octo-lab/swat-s1',
    freshness: 'current',
    checkedAt: ago(2),
    relation: 'ahead',
    ahead: 1,
    behind: 0,
  },
};

/** On a work branch, two commits behind GitHub, nothing to commit. */
export const BEHIND: VcsStatus = {
  ...AHEAD_WITH_CHANGES,
  branches: [
    { name: 'main', role: 'base', onGitHub: true, localOnly: 0 },
    { name: 'tune-valve', role: 'work', onGitHub: true, localOnly: 0 },
  ],
  changes: [],
  history: SAMPLE_HISTORY.slice(1),
  aheadOfBase: 0,
  remote: {
    repository: 'octo-lab/swat-s1',
    freshness: 'current',
    checkedAt: ago(1),
    relation: 'behind',
    ahead: 0,
    behind: 2,
  },
};

/** Both sides have new commits, and the last check of GitHub failed. */
export const DIVERGED_CHECK_FAILED: VcsStatus = {
  ...AHEAD_WITH_CHANGES,
  changes: SAMPLE_CHANGES.slice(0, 1),
  history: [
    {
      hash: 'e81d4f0',
      message: 'Lower the high level alarm',
      author: 'Octo Lab',
      at: ago(12),
      onGitHub: false,
    },
    ...SAMPLE_HISTORY,
  ],
  remote: {
    repository: 'octo-lab/swat-s1',
    freshness: 'failed',
    checkedAt: new Date(new Date().setHours(14, 2, 0, 0)),
    relation: 'diverged',
    ahead: 2,
    behind: 1,
  },
};

/** Everything committed and on GitHub. */
export const UP_TO_DATE: VcsStatus = {
  ...AHEAD_WITH_CHANGES,
  changes: [],
  history: SAMPLE_HISTORY.map((c) => ({ ...c, onGitHub: true })),
  branches: [
    { name: 'main', role: 'base', onGitHub: true, localOnly: 0 },
    { name: 'tune-valve', role: 'work', onGitHub: true, localOnly: 0 },
  ],
  remote: {
    repository: 'octo-lab/swat-s1',
    freshness: 'current',
    checkedAt: ago(2),
    relation: 'same',
    ahead: 0,
    behind: 0,
  },
};

/** A scenario with no repository yet. */
export const NOT_LINKED: VcsStatus = {
  linked: false,
  scenario: 'swat-s1',
  branch: '',
  base: '',
  branches: [],
  changes: [],
  history: [],
  aheadOfBase: 0,
  behindBase: 0,
};

/** Linked, but its Git storage on this machine cannot be read. */
export const STORAGE_DAMAGED: VcsStatus = {
  ...NOT_LINKED,
  damaged: "The scenario's Git repository is missing.",
};

/** A work branch with its changes committed and one commit not on GitHub yet: Push is next. */
export const READY_TO_PUSH: VcsStatus = { ...AHEAD_WITH_CHANGES, changes: [] };

/** On the base branch and up to date: proposing changes starts with a new branch. */
export const ON_BASE: VcsStatus = {
  ...UP_TO_DATE,
  branch: 'main',
  aheadOfBase: 0,
  history: SAMPLE_HISTORY.slice(1).map((c) => ({ ...c, onGitHub: true })),
};

/** A work branch with nothing of its own yet, while main moved on GitHub. */
export const BASE_MOVED: VcsStatus = { ...UP_TO_DATE, aheadOfBase: 0, behindBase: 2 };

/** A repository on this machine only, with no GitHub link: nothing to publish or propose. */
export const LOCAL_ONLY: VcsStatus = {
  linked: true,
  scenario: AHEAD_WITH_CHANGES.scenario,
  branch: AHEAD_WITH_CHANGES.branch,
  base: AHEAD_WITH_CHANGES.base,
  branches: AHEAD_WITH_CHANGES.branches,
  changes: AHEAD_WITH_CHANGES.changes,
  history: AHEAD_WITH_CHANGES.history,
  aheadOfBase: AHEAD_WITH_CHANGES.aheadOfBase,
  behindBase: 0,
};

/** A pull request preview and creation that succeed, for stories and tests. */
export const SAMPLE_PULL_REQUESTS: PullRequestCalls = {
  preview: async () => {
    await pretend(400);
    return {
      account: 'octo-lab',
      head: 'octo-lab/swat-range:tune-valve',
      base: 'octo-lab/swat-range:main',
      commits: 2,
      files: 3,
      title: 'Tune the inlet valve model',
      body: 'Two commits from Heracles.',
      confirm: { binding: 'b1', headSha: 'aaaa' },
    };
  },
  create: async () => {
    await pretend(600);
    return { number: 12, url: 'https://github.com/octo-lab/swat-range/pull/12', reused: false };
  },
};
