import { useEffect, useRef, useState } from 'react';
import { Button, FieldGroup, Select, TextField } from '../../../components';
import { SearchIcon } from '../../../icons';
import { errorMessage } from '../../../format/errorMessage';
import {
  parseRepository,
  type LocalSource,
  type RemoteSource,
  type RepositoryBrowse,
  type ScenarioPaths,
} from './repositories';

/**
 * What the fields are for: an import picks a scenario the branch holds; a link may also name a
 * folder the branch does not hold yet, which becomes a new scenario at the first commit.
 */
export type SourceMode = 'import' | 'link';

/** A repository once found: its branches and the one to start on. */
interface Found {
  key: string;
  branches: readonly string[];
}

interface SourceFieldsProps {
  mode: SourceMode;
  /** The repository field: its label, placeholder and hint. */
  repository: { label: string; placeholder: string; hint: string };
  /** Checks the text typed; a sentence when it cannot be a repository. */
  problem: (text: string) => string | undefined;
  /** Reads the repository: its key for `scenarios`, its branches and the one to start on. */
  inspect: (text: string) => Promise<Found & { start: string }>;
  scenarios: (key: string, branch: string) => Promise<ScenarioPaths>;
  /** The scenario chosen, or undefined while there is none. */
  onChange: (picked: { key: string; branch: string; scenarioPath: string } | undefined) => void;
}

/**
 * The repository, branch and scenario of an import or a link: Find reads the repository, the
 * branch lists its scenarios, and the scenario is picked from them, or typed for a link and when
 * GitHub cut the list.
 */
function SourceFields({ mode, repository, problem, inspect, scenarios, onChange }: SourceFieldsProps) {
  const [text, setText] = useState('');
  const [found, setFound] = useState<Found>();
  const [branch, setBranch] = useState('');
  const [paths, setPaths] = useState<ScenarioPaths>();
  const [scenarioPath, setScenarioPath] = useState('');
  const [looking, setLooking] = useState(false);
  const [error, setError] = useState<string>();
  const [listError, setListError] = useState<string>();

  // The newest question to the backend: the answer to an older one is dropped.
  const asked = useRef(0);

  // The latest callback, so a parent that passes a new one each render does not re-report.
  const report = useRef(onChange);
  useEffect(() => {
    report.current = onChange;
  });
  // The parent always knows the current choice: a change of any field changes it.
  useEffect(() => {
    const path = scenarioPath.trim();
    report.current(found && branch && path ? { key: found.key, branch, scenarioPath: path } : undefined);
  }, [found, branch, scenarioPath]);

  /** Lists the scenarios of one branch and picks the first. */
  const list = async (key: string, b: string) => {
    const mine = ++asked.current;
    setPaths(undefined);
    setScenarioPath('');
    setListError(undefined);
    try {
      const p = await scenarios(key, b);
      if (mine !== asked.current) return;
      setPaths(p);
      setScenarioPath(p.paths[0] ?? (mode === 'link' ? '.' : ''));
      if (p.paths.length === 0 && mode === 'import' && !p.truncated)
        setListError(`No scenario on ${b}: no folder holds src/scenario.yaml. Check the branch.`);
    } catch (e) {
      if (mine === asked.current) setListError(errorMessage(e));
    }
  };

  const find = async () => {
    setFound(undefined);
    const p = problem(text);
    setError(p);
    if (p) return;
    const mine = ++asked.current;
    setLooking(true);
    try {
      const r = await inspect(text.trim());
      if (mine !== asked.current) return;
      if (r.branches.length === 0) {
        setError('The repository has no branches yet. Push a first commit to it.');
        return;
      }
      setFound(r);
      setBranch(r.start);
      if (r.start) await list(r.key, r.start);
    } catch (e) {
      if (mine === asked.current) setError(errorMessage(e));
    } finally {
      setLooking(false);
    }
  };

  const listed = paths?.paths ?? [];
  let folderHint = `${branch} holds no scenario: the folder becomes a new one.`;
  if (listed.length > 0)
    folderHint = `On ${branch}: ${listed.join(', ')}. Another folder becomes a new scenario.`;
  if (paths?.truncated)
    folderHint = `${branch} has more files than GitHub lists${listed.length > 0 ? `; found: ${listed.join(', ')}` : ''}. Type the folder of the scenario.`;
  return (
    <>
      <FieldGroup
        action={
          <Button
            label="Find scenarios"
            icon={SearchIcon}
            iconOnly
            busy={looking}
            onClick={() => void find()}
          />
        }
      >
        <TextField
          label={repository.label}
          mono
          value={text}
          placeholder={repository.placeholder}
          hint={repository.hint}
          error={error}
          onChange={(e) => {
            asked.current += 1;
            setText(e.target.value);
            setFound(undefined);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              void find();
            }
          }}
        />
      </FieldGroup>
      {found && (
        <FieldGroup columns={2}>
          <Select
            label="Branch"
            mono
            options={found.branches.map((b) => ({ value: b, label: b }))}
            value={branch}
            onChange={(e) => {
              setBranch(e.target.value);
              void list(found.key, e.target.value);
            }}
          />
          {mode === 'import' && !paths?.truncated ? (
            <Select
              label="Scenario"
              mono
              options={listed.map((p) => ({ value: p, label: p === '.' ? '. (the repository root)' : p }))}
              value={scenarioPath}
              error={listError}
              {...(paths && { hint: `${String(listed.length)} on ${branch}.` })}
              onChange={(e) => {
                setScenarioPath(e.target.value);
              }}
            />
          ) : (
            <TextField
              label="Scenario folder"
              mono
              value={scenarioPath}
              error={listError}
              hint={folderHint}
              onChange={(e) => {
                setScenarioPath(e.target.value);
              }}
            />
          )}
        </FieldGroup>
      )}
    </>
  );
}

export interface LocalRepositoryFieldsProps {
  mode: SourceMode;
  browse: Pick<RepositoryBrowse, 'localRepositories' | 'inspectLocal' | 'localScenarios'>;
  onChange: (source: LocalSource | undefined) => void;
}

/** A Git repository on the backend's machine: its path, a branch, a scenario in it. */
export function LocalRepositoryFields({ mode, browse, onChange }: LocalRepositoryFieldsProps) {
  const [hint, setHint] = useState('An absolute path on the machine Heracles runs on.');
  useEffect(() => {
    let live = true;
    // Where the backend may read repositories, to say it before a path is refused.
    browse
      .localRepositories()
      .then((r) => {
        if (!live) return;
        const where = r.repositories.length > 0 ? `Found: ${r.repositories.slice(0, 3).join(', ')}.` : '';
        if (r.roots.length > 0) setHint(`Under ${r.roots.join(', ')}. ${where}`.trim());
      })
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, [browse]);
  return (
    <SourceFields
      mode={mode}
      repository={{ label: 'Repository path', placeholder: '/home/you/labs', hint }}
      problem={(t) => (t.trim() ? undefined : 'Enter the repository path, such as /home/you/labs.')}
      inspect={async (path) => {
        const r = await browse.inspectLocal(path);
        return { key: r.path, branches: r.branches, start: r.head || (r.branches[0] ?? '') };
      }}
      scenarios={browse.localScenarios}
      onChange={(p) => {
        onChange(p && { path: p.key, branch: p.branch, scenarioPath: p.scenarioPath });
      }}
    />
  );
}

export interface GitHubRepositoryFieldsProps {
  mode: SourceMode;
  browse: Pick<RepositoryBrowse, 'inspectGitHub' | 'gitHubScenarios'>;
  onChange: (source: RemoteSource | undefined) => void;
}

/** A GitHub repository the account can read: owner/name, a branch, a scenario in it. */
export function GitHubRepositoryFields({ mode, browse, onChange }: GitHubRepositoryFieldsProps) {
  return (
    <SourceFields
      mode={mode}
      repository={{
        label: 'Repository',
        placeholder: 'owner/name',
        hint: 'owner/name, or its github.com address.',
      }}
      problem={(t) =>
        parseRepository(t) ? undefined : 'Enter the repository as owner/name, such as octo-lab/labs.'
      }
      inspect={async (text) => {
        const at = parseRepository(text);
        if (!at) throw new Error('Enter the repository as owner/name.');
        const r = await browse.inspectGitHub(at.owner, at.name);
        return {
          key: `${r.owner}/${r.name}`,
          branches: r.branches,
          start: r.branches.includes(r.defaultBranch) ? r.defaultBranch : (r.branches[0] ?? ''),
        };
      }}
      scenarios={(key, branch) => {
        const at = parseRepository(key);
        return at
          ? browse.gitHubScenarios(at.owner, at.name, branch)
          : Promise.resolve({ paths: [], truncated: false });
      }}
      onChange={(p) => {
        const at = p && parseRepository(p.key);
        onChange(p && at ? { ...at, branch: p.branch, scenarioPath: p.scenarioPath } : undefined);
      }}
    />
  );
}
