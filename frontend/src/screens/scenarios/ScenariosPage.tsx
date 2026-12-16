import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Button,
  categoryLabel,
  compareCategories,
  EmptyState,
  FilterBar,
  List,
  ListRowSkeleton,
  Menu,
  MultiCombobox,
  PageHeader,
  Select,
  useToast,
  type ActiveFilter,
  type ComboOption,
} from '../../components';
import {
  ArchiveIcon,
  FolderRepoIcon,
  GitHubLogo,
  PlusIcon,
  RestoreIcon,
  ScenariosIcon,
  UploadIcon,
} from '../../icons';
import {
  DeleteDialog,
  DuplicateDialog,
  EditDetailsDialog,
  ExportDialog,
  ImportArchiveDialog,
  ImportGitHubDialog,
  ImportRepositoryDialog,
  LogDrawer,
  NewScenarioDialog,
  RestoreDialog,
  StopDialog,
} from '../../features/scenarios/dialogs';
import { filterScenarios, type ScenarioSort } from './filterScenarios';
import { ScenarioRow } from './ScenarioRow';
import type {
  DeployLog,
  ScenarioActions,
  ScenarioPhase,
  ScenarioSummary,
} from '../../features/scenarios/types';
import { useOptionalGitHub } from '../../features/github';
import { joinList, splitList, useQueryFilters } from '../../hooks/useQueryFilters';
import { useResource } from '../../hooks/useResource';
import { LoadFailed, StaleNotice } from '../../features/loading/LoadFailed';
import { NoMatches } from '../../features/lists/NoMatches';
import { isLive } from '../../api/scenarios';
import { ApiError } from '../../api/errors';
import type { Removal } from '../../features/scenarios/dialogs/Confirm';
import type { ImportCalls } from '../../features/scenarios/dialogs/repositories';
import { errorMessage } from '../../format/errorMessage';
import { count } from '../../format/plural';

const PHASES: readonly { value: '' | ScenarioPhase; label: string }[] = [
  { value: '', label: 'Any state' },
  { value: 'starting', label: 'Starting' },
  { value: 'running', label: 'Running' },
  { value: 'pausing', label: 'Pausing' },
  { value: 'paused', label: 'Paused' },
  { value: 'stopping', label: 'Stopping' },
  { value: 'stopped', label: 'Stopped' },
  { value: 'failed', label: 'Failed' },
];
const SORTS: readonly { value: ScenarioSort; label: string }[] = [
  { value: 'updated', label: 'Recently updated' },
  { value: 'name', label: 'Name' },
  { value: 'nodes', label: 'Most nodes' },
];

/** The filters as the address holds them, and the values the two selects accept. */
const NO_FILTERS = { q: '', state: '', types: '', sort: 'updated' };
const ALLOWED = { state: PHASES.map((p) => p.value), sort: SORTS.map((o) => o.value) };

/** Every node type the scenarios use, grouped by category, for the "contains all of" filter. */
function typeOptions(scenarios: readonly ScenarioSummary[]): ComboOption[] {
  const types = new Map(scenarios.flatMap((s) => s.nodeTypes).map((t) => [t.type, t]));
  return [...types.values()]
    .sort((a, b) => compareCategories(a.category, b.category) || a.label.localeCompare(b.label))
    .map((t) => ({ id: t.type, label: t.label, group: categoryLabel(t.category) }));
}

/** A change to a scenario; an undefined value removes the field. */
type Change = { [K in keyof ScenarioSummary]?: ScenarioSummary[K] | undefined };

/** `s` with `change` applied, dropping fields set to undefined. */
function apply(s: ScenarioSummary, change: Change): ScenarioSummary {
  const merged = Object.entries({ ...s, ...change }).filter(([, v]) => v !== undefined);
  return Object.fromEntries(merged) as unknown as ScenarioSummary;
}

/** Which dialog is open, and for which scenario. */
type Open =
  | { kind: 'new' | 'archive' | 'repository' | 'github' | 'restore' }
  | { kind: 'edit' | 'duplicate' | 'export' | 'delete' | 'stop' | 'log'; id: string };

export interface ScenariosPageProps {
  /** Lists every scenario with its state (ControlService.List). */
  load: () => Promise<readonly ScenarioSummary[]>;
  /** Creates an empty scenario. */
  create: (s: { id: string; name: string; description: string; icon: string }) => Promise<void>;
  /** Saves a scenario's description and icon. */
  edit: (s: ScenarioSummary, v: { description: string; icon: string }) => Promise<unknown>;
  /** Copies a scenario under a new id and name. */
  duplicate: (s: ScenarioSummary, copy: { id: string; name: string }) => Promise<void>;
  /** Reads what deleting a scenario would lose. */
  inspectRemoval: (id: string) => Promise<Removal>;
  /** Deletes a scenario in the state inspected. */
  remove: (id: string, confirmed: Removal) => Promise<void>;
  /** Releases the editing sessions of other tabs that no longer answer. */
  releaseSessions: (id: string, sessions: NonNullable<Removal['release']>) => Promise<void>;
  /** Downloads a scenario as an archive. */
  exportArchive: (id: string, includeSecrets: boolean) => Promise<void>;
  /** Deploys a scenario; resolves when its start is over, however it went. */
  deploy: (s: ScenarioSummary) => Promise<void>;
  /** Stops a scenario and removes its nodes; cancels a deploy that is starting. */
  stop: (id: string) => Promise<void>;
  resume: (id: string) => Promise<void>;
  /** Reads the log of a scenario's latest build or deploy (DownloadDeployLog). */
  deployLog: (id: string) => Promise<DeployLog | undefined>;
  /** Saves a deploy log as a file. */
  saveDeployLog: (id: string, log: DeployLog) => void;
  /** The imports: an archive, a local repository, GitHub, a recovery archive. */
  imports: ImportCalls;
  /** How often the list refreshes, so a phase that changes elsewhere shows; 5 s when left out. */
  pollMs?: number;
  /** Whether a GitHub account is signed in, for Import from GitHub. */
  githubSignedIn?: boolean;
}

/**
 * The Scenarios page: every scenario as a row that opens its editor, with search, a state
 * filter, "contains all of" over node types, and sort. An action shows at once and the next read
 * of the list confirms it.
 */
export function ScenariosPage({ load, pollMs = 5000, githubSignedIn = true, ...calls }: ScenariosPageProps) {
  const github = useOptionalGitHub();
  const navigate = useNavigate();
  const toast = useToast();
  const list = useResource(load, pollMs);
  const scenarios = useMemo(() => list.data ?? [], [list.data]);
  // What an action just did shows at once; the next read of the list confirms it.
  const setScenarios = (change: (current: readonly ScenarioSummary[]) => readonly ScenarioSummary[]) => {
    list.setData((current) => change(current ?? []));
  };
  const [open, setOpen] = useState<Open | null>(null);
  const close = () => {
    setOpen(null);
  };
  const taken = useMemo(() => new Set(scenarios.map((s) => s.id)), [scenarios]);
  const current = open && 'id' in open ? scenarios.find((s) => s.id === open.id) : undefined;
  const openScenario = (id: string) => ({
    label: 'Open',
    onClick: () => {
      void navigate(`/scenarios/${id}`);
    },
  });
  const add = (id: string, name: string, extra: Change = {}) => {
    const fresh: ScenarioSummary = {
      id,
      name,
      nodeTypes: [],
      links: 0,
      revision: 'r1',
      phase: 'stopped',
      updatedAt: new Date().toISOString(),
    };
    setScenarios((list) => [apply(fresh, extra), ...list.filter((s) => s.id !== id)]);
  };
  const patch = (id: string, change: Change) => {
    setScenarios((list) => list.map((s) => (s.id === id ? apply(s, change) : s)));
  };
  // The filters live in the address, so a reload, Back or a shared link shows the same list.
  const [query, setQuery] = useQueryFilters(NO_FILTERS, ALLOWED);
  const search = query.q;
  const phase = query.state as '' | ScenarioPhase;
  const types = useMemo(() => splitList(query.types), [query.types]);
  const sort = query.sort as ScenarioSort;
  const setSearch = (q: string) => {
    setQuery({ q });
  };
  const setPhase = (state: '' | ScenarioPhase) => {
    setQuery({ state });
  };
  const setTypes = (next: readonly string[]) => {
    setQuery({ types: joinList(next) });
  };
  const setSort = (next: ScenarioSort) => {
    setQuery({ sort: next });
  };
  const options = useMemo(() => typeOptions(scenarios), [scenarios]);
  const shown = useMemo(
    () => filterScenarios(scenarios, { search, phases: phase ? [phase] : [], types, sort }),
    [scenarios, search, phase, types, sort],
  );
  const running = scenarios.filter((s) => s.phase === 'running').length;
  const name = (id: string) => scenarios.find((s) => s.id === id)?.name ?? id;
  const say = (text: string) => {
    toast({ text });
  };
  /**
   * Follows an action started from a row: the list is read again when it ends, a failure is said.
   * A refusal of scenario `problemsOf` (a deploy of a scenario not ready, such as one whose secrets
   * this host does not hold) offers its editor's Problems, which lead to each field.
   */
  const run = (action: Promise<void>, failed: string, problemsOf?: string) => {
    void action
      .catch((e: unknown) => {
        const refused = problemsOf !== undefined && e instanceof ApiError && e.failure === 'refused';
        toast({
          tone: 'danger',
          text: failed,
          detail: errorMessage(e),
          ...(refused && {
            action: {
              label: 'Show problems',
              onClick: () => {
                void navigate(`/scenarios/${problemsOf}?panel=problems`);
              },
            },
          }),
        });
      })
      .finally(list.reload);
  };
  const clearAll = () => {
    setQuery({ q: '', state: '', types: '' });
  };
  const actions: ScenarioActions = {
    onOpen: (id) => {
      void navigate(`/scenarios/${id}`);
    },
    onDeploy: (id) => {
      const s = scenarios.find((x) => x.id === id);
      if (!s) return;
      patch(id, { phase: 'starting', failure: undefined });
      say(`Deploying ${s.name}.`);
      run(calls.deploy(s), `Could not deploy ${s.name}.`, id);
    },
    onStop: (id) => {
      setOpen({ kind: 'stop', id });
    },
    onResume: (id) => {
      patch(id, { phase: 'running' });
      run(calls.resume(id), `Could not resume ${name(id)}.`);
    },
    onCancel: (id) => {
      patch(id, { phase: 'stopping', deploy: undefined });
      say(`Cancelling the deploy of ${name(id)}. Nodes already started are stopped.`);
      run(calls.stop(id), `Could not cancel the deploy of ${name(id)}.`);
    },
    onShowLog: (id) => {
      setOpen({ kind: 'log', id });
    },
    onEdit: (id) => {
      setOpen({ kind: 'edit', id });
    },
    onDuplicate: (id) => {
      setOpen({ kind: 'duplicate', id });
    },
    onExport: (id) => {
      setOpen({ kind: 'export', id });
    },
    onDelete: (id) => {
      setOpen({ kind: 'delete', id });
    },
  };
  const active: ActiveFilter[] = [
    ...(phase
      ? [
          {
            id: 'phase',
            kind: 'State',
            label: PHASES.find((p) => p.value === phase)?.label ?? phase,
            onRemove: () => {
              setPhase('');
            },
          },
        ]
      : []),
    ...types.map((t) => ({
      id: `type-${t}`,
      kind: 'Contains',
      label: options.find((o) => o.id === t)?.label ?? t,
      onRemove: () => {
        setTypes(types.filter((x) => x !== t));
      },
    })),
  ];
  const newButton = (
    <Button
      label="New scenario"
      icon={PlusIcon}
      variant="primary"
      onClick={() => {
        setOpen({ kind: 'new' });
      }}
    />
  );

  return (
    <div className="hs-page">
      <PageHeader
        title="Scenarios"
        summary={`${count(scenarios.length, 'scenario')}, ${String(running)} running`}
        actions={
          <>
            <Menu
              label="Import"
              icon={UploadIcon}
              entries={[
                {
                  kind: 'item',
                  label: 'Archive',
                  icon: ArchiveIcon,
                  description: 'A .tar.gz exported from Heracles',
                  onSelect: () => {
                    setOpen({ kind: 'archive' });
                  },
                },
                {
                  kind: 'item',
                  label: 'Git repository on this machine',
                  icon: FolderRepoIcon,
                  description: 'A scenario folder in a local clone',
                  onSelect: () => {
                    setOpen({ kind: 'repository' });
                  },
                },
                {
                  kind: 'item',
                  label: 'GitHub',
                  icon: GitHubLogo,
                  description: 'A repository your account can read',
                  onSelect: () => {
                    setOpen({ kind: 'github' });
                  },
                },
                { kind: 'separator' },
                {
                  kind: 'item',
                  label: 'Restore a deleted scenario',
                  icon: RestoreIcon,
                  description: 'From its recovery archive',
                  onSelect: () => {
                    setOpen({ kind: 'restore' });
                  },
                },
              ]}
            />
            {newButton}
          </>
        }
      />
      {list.stale && (
        <StaleNotice
          what="the list"
          asOf={list.stale.asOf}
          reason={list.stale.reason}
          onRetry={list.reload}
        />
      )}
      {list.status === 'loading' ? (
        <>
          <p className="hs-visually-hidden" role="status">
            Loading scenarios
          </p>
          <List label="Scenarios">
            <ListRowSkeleton />
            <ListRowSkeleton />
            <ListRowSkeleton />
          </List>
        </>
      ) : list.status === 'failed' ? (
        <LoadFailed what="the scenarios" reason={list.failure} onRetry={list.reload} />
      ) : scenarios.length === 0 ? (
        <EmptyState icon={ScenariosIcon} title="No scenarios yet" actions={newButton}>
          A scenario is a network of nodes you deploy and observe. Create one, or import an archive.
        </EmptyState>
      ) : (
        <>
          <FilterBar
            label="Filter scenarios"
            search={search}
            onSearch={setSearch}
            searchLabel="Search"
            searchPlaceholder="Name, id or description"
            filters={
              <>
                <Select
                  label="State"
                  options={PHASES}
                  value={phase}
                  onChange={(e) => {
                    setPhase(e.target.value as '' | ScenarioPhase);
                  }}
                />
                <MultiCombobox
                  label="Contains all of"
                  options={options}
                  values={types}
                  onChange={setTypes}
                  noun="node type"
                  placeholder="Any node type"
                  showChosen={false}
                />
              </>
            }
            sort={
              <Select
                label="Sort by"
                options={SORTS}
                value={sort}
                onChange={(e) => {
                  setSort(e.target.value as ScenarioSort);
                }}
              />
            }
            active={active}
            onClearAll={clearAll}
            shown={shown.length}
            total={scenarios.length}
            noun="scenario"
          />
          {shown.length === 0 ? (
            <NoMatches what="scenarios" onClear={clearAll} />
          ) : (
            <List label="Scenarios">
              {shown.map((s) => (
                <ScenarioRow key={s.id} scenario={s} {...actions} />
              ))}
            </List>
          )}
        </>
      )}
      {open?.kind === 'new' && (
        <NewScenarioDialog
          open
          onClose={close}
          taken={taken}
          onCreated={async (v) => {
            await calls.create(v);
            close();
            list.reload();
            add(v.id, v.name, { description: v.description || undefined, icon: v.icon || undefined });
            toast({ tone: 'success', text: `Created ${v.name}.`, action: openScenario(v.id) });
          }}
        />
      )}
      {open &&
        ['archive', 'repository', 'github', 'restore'].includes(open.kind) &&
        (() => {
          const props = {
            open: true,
            onClose: close,
            taken,
            calls: calls.imports,
            onImported: (v: { id: string; name: string; replaced: boolean }) => {
              close();
              list.reload();
              if (!v.replaced) add(v.id, v.name);
              toast({
                tone: 'success',
                text: v.replaced
                  ? `Replaced ${v.id} with the imported scenario.`
                  : `Imported ${v.name} as ${v.id}.`,
                action: openScenario(v.id),
              });
            },
          };
          if (open.kind === 'archive') return <ImportArchiveDialog {...props} />;
          if (open.kind === 'repository')
            return <ImportRepositoryDialog {...props} inspect={calls.inspectRemoval} />;
          if (open.kind === 'github')
            return (
              <ImportGitHubDialog
                {...props}
                inspect={calls.inspectRemoval}
                signedIn={github ? github.session.status === 'authorized' : githubSignedIn}
                {...(github
                  ? {
                      onSignIn: () => {
                        github.signIn();
                      },
                    }
                  : {})}
              />
            );
          return <RestoreDialog {...props} />;
        })()}
      {current && open?.kind === 'edit' && (
        <EditDetailsDialog
          open
          onClose={close}
          scenario={current}
          iconId={current.icon ?? ''}
          onSaved={async (v) => {
            await calls.edit(current, { description: v.description, icon: v.icon });
            close();
            list.reload();
            patch(current.id, {
              description: v.description || undefined,
              icon: v.icon || undefined,
            });
            say(`Saved the details of ${v.name}.`);
          }}
        />
      )}
      {current && open?.kind === 'duplicate' && (
        <DuplicateDialog
          open
          onClose={close}
          scenario={current}
          taken={taken}
          onDuplicated={async (v) => {
            await calls.duplicate(current, v);
            close();
            list.reload();
            add(v.id, v.name, {
              description: current.description,
              icon: current.icon,
              nodeTypes: current.nodeTypes,
              links: current.links,
              revision: 'r1',
            });
            toast({
              tone: 'success',
              text: `Duplicated ${current.name} as ${v.id}.`,
              action: openScenario(v.id),
            });
          }}
        />
      )}
      {current && open?.kind === 'export' && (
        <ExportDialog
          open
          onClose={close}
          scenario={current}
          onExported={async (file, includeSecrets) => {
            await calls.exportArchive(current.id, includeSecrets);
            close();
            toast({ tone: 'success', text: `Exported ${file}.`, detail: 'It is in your downloads folder.' });
          }}
        />
      )}
      {current && open?.kind === 'delete' && (
        <DeleteDialog
          open
          onClose={close}
          scenario={current}
          inspect={calls.inspectRemoval}
          onRelease={(sessions) => calls.releaseSessions(current.id, sessions)}
          onDeleted={async (confirmed) => {
            // The backend deletes only what is not deployed: a live scenario is stopped first.
            if (isLive(current.phase)) await calls.stop(current.id);
            await calls.remove(current.id, confirmed);
            close();
            setScenarios((list) => list.filter((s) => s.id !== current.id));
            toast({
              tone: 'success',
              text: `Deleted ${current.name}.`,
              detail: 'Restore it from Import, Restore a deleted scenario.',
            });
          }}
        />
      )}
      {current && open?.kind === 'stop' && (
        <StopDialog
          open
          onClose={close}
          scenario={current}
          onStopped={async () => {
            await calls.stop(current.id);
            close();
            list.reload();
            patch(current.id, { phase: 'stopped' });
            say(`Stopped ${current.name}.`);
          }}
        />
      )}
      {current && open?.kind === 'log' && (
        <LogDrawer
          open
          onClose={close}
          scenario={current}
          load={calls.deployLog}
          onDownload={(log) => {
            calls.saveDeployLog(current.id, log);
          }}
          onCopied={() => {
            say('Copied the deploy log.');
          }}
        />
      )}
    </div>
  );
}
