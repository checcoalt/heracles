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
  MultiCombobox,
  PageHeader,
  Select,
  useToast,
  type ActiveFilter,
  type ComboOption,
} from '../../components';
import { ApiError } from '../../api/errors';
import { filterChip } from '../../features/lists/filterChip';
import { NoMatches } from '../../features/lists/NoMatches';
import { LoadFailed, StaleNotice } from '../../features/loading/LoadFailed';
import type { ScenarioActions, ScenarioPhase, ScenarioSummary } from '../../features/scenarios/types';
import { errorMessage } from '../../format/errorMessage';
import { compareNames } from '../../format/names';
import { count } from '../../format/plural';
import { joinList, splitList, useQueryFilters } from '../../hooks/useQueryFilters';
import { useResource } from '../../hooks/useResource';
import { PlusIcon, ScenariosIcon } from '../../icons';
import { filterScenarios, type ScenarioSort } from './filterScenarios';
import { ImportMenu } from './ImportMenu';
import { ScenarioDialogs, type DialogCalls, type OpenDialog } from './ScenarioDialogs';
import { ScenarioRow } from './ScenarioRow';

const PHASES: readonly { value: '' | ScenarioPhase; label: string }[] = [
  { value: '', label: 'Any state' },
  { value: 'starting', label: 'Starting' },
  { value: 'running', label: 'Running' },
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
    .sort((a, b) => compareCategories(a.category, b.category) || compareNames(a.label, b.label))
    .map((t) => ({ id: t.type, label: t.label, group: categoryLabel(t.category) }));
}

export interface ScenariosPageProps extends DialogCalls {
  /** Lists every scenario with its state (ControlService.List). */
  load: () => Promise<readonly ScenarioSummary[]>;
  /** Deploys a scenario; resolves when its start is over, however it went. */
  deploy: (s: ScenarioSummary) => Promise<void>;
  resume: (id: string) => Promise<void>;
  /** How often the list refreshes, so a phase that changes elsewhere shows; 5 s when left out. */
  pollMs?: number;
}

/**
 * The Scenarios page: every scenario as a row that opens its editor, with search, a state
 * filter, "contains all of" over node types, and sort. An action shows at once and the next read
 * of the list confirms it.
 */
export function ScenariosPage({ load, pollMs = 5000, ...calls }: ScenariosPageProps) {
  const navigate = useNavigate();
  const toast = useToast();
  const list = useResource(load, pollMs);
  const scenarios = useMemo(() => list.data ?? [], [list.data]);
  const [open, setOpen] = useState<OpenDialog | null>(null);
  /** Shows the phase an action leads to at once; the next read of the list confirms it. */
  const showPhase = (id: string, phase: ScenarioPhase) => {
    list.setData((current) => current?.map((s) => (s.id === id ? { ...s, phase } : s)));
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
      showPhase(id, 'starting');
      say(`Deploying ${s.name}.`);
      run(calls.deploy(s), `Could not deploy ${s.name}.`, id);
    },
    onStop: (id) => {
      setOpen({ kind: 'stop', id });
    },
    onResume: (id) => {
      showPhase(id, 'running');
      run(calls.resume(id), `Could not resume ${name(id)}.`);
    },
    onCancel: (id) => {
      showPhase(id, 'stopping');
      say(`Cancelling the deploy of ${name(id)}. Nodes already started are stopped.`);
      run(calls.stop(id), `Could not cancel the deploy of ${name(id)}.`);
    },
    onShowLog: (id) => {
      setOpen({ kind: 'log', id });
    },
    onEdit: (id) => {
      const scenario = scenarios.find((s) => s.id === id);
      if (scenario) setOpen({ kind: 'edit', scenario });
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
    ...filterChip('phase', 'State', phase, PHASES, () => {
      setPhase('');
    }),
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
        summary={list.data && `${count(scenarios.length, 'scenario')}, ${String(running)} running`}
        actions={
          <>
            <ImportMenu
              onChoose={(kind) => {
                setOpen({ kind });
              }}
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
      {open && (
        <ScenarioDialogs
          open={open}
          onClose={() => {
            setOpen(null);
          }}
          scenarios={scenarios}
          calls={calls}
          onChanged={list.reload}
        />
      )}
    </div>
  );
}
