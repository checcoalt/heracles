import { filterChip } from '../../features/lists/filterChip';
import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  EmptyState,
  FilterBar,
  List,
  ListRowSkeleton,
  Menu,
  PageHeader,
  Select,
  categoryLabel,
  useToast,
  type ActiveFilter,
  type MenuEntry,
} from '../../components';
import { BoxesIcon, MonitorIcon, PlusIcon } from '../../icons';
import { DeleteNodeTypeDialog, DuplicateNodeTypeDialog, YamlDrawer } from './dialogs';
import { functionOptions } from '../../features/nodeTypes/nodeTypeForm';
import { ANY_FUNCTION, filterNodeTypes } from './filterNodeTypes';
import { NodeTypeRow, type NodeTypeActions } from './NodeTypeRow';
import { useNodeTypes } from './store';
import type { Runtime } from '../../features/nodeTypes/types';
import './MyNodesPage.css';
import { count } from '../../format/plural';
import { useQueryFilters } from '../../hooks/useQueryFilters';
import { LoadFailed } from '../../features/loading/LoadFailed';
import { NoMatches } from '../../features/lists/NoMatches';

const RUNTIMES: readonly { value: '' | Runtime; label: string }[] = [
  { value: '', label: 'Any runtime' },
  { value: 'image', label: 'Container image' },
  { value: 'vm', label: 'Virtual machine' },
];
const FUNCTIONS = [{ value: ANY_FUNCTION, label: 'Any function' }, ...functionOptions()];

/** Which dialog is open, and for which type. */
interface Open {
  kind: 'duplicate' | 'yaml' | 'delete';
  id: string;
}

/** The New node type menu: the runtime is chosen before the form opens. */
export function NewTypeMenu() {
  const navigate = useNavigate();
  const entries: MenuEntry[] = [
    {
      kind: 'item',
      label: 'Container image',
      icon: BoxesIcon,
      description: 'From a registry image or a Dockerfile',
      onSelect: () => {
        void navigate('/my-nodes/new?runtime=image');
      },
    },
    {
      kind: 'item',
      label: 'Virtual machine',
      icon: MonitorIcon,
      description: 'A QEMU guest booting a disk from VM images',
      onSelect: () => {
        void navigate('/my-nodes/new?runtime=vm');
      },
    },
  ];
  return <Menu label="New node type" icon={PlusIcon} variant="primary" entries={entries} />;
}

/**
 * My nodes: the custom node types of the library as rows that open the editor, with search and
 * runtime and function filters. New node type asks for the runtime first.
 */
/** The filters as the address holds them, and the runtimes the select accepts. */
const NO_FILTERS = { q: '', runtime: '', function: ANY_FUNCTION };
const ALLOWED = { runtime: ['', 'image', 'vm'] };

export function MyNodesPage() {
  const navigate = useNavigate();
  const toast = useToast();
  const [types, store, library] = useNodeTypes();
  const [open, setOpen] = useState<Open | null>(null);
  // The filters live in the address, so a reload, Back or a shared link shows the same list.
  const [query, setQuery] = useQueryFilters(NO_FILTERS, ALLOWED);
  const search = query.q;
  const runtime = query.runtime as '' | Runtime;
  const category = query.function;
  const setSearch = (q: string) => {
    setQuery({ q });
  };
  const setRuntime = (next: '' | Runtime) => {
    setQuery({ runtime: next });
  };
  const setCategory = (next: string) => {
    setQuery({ function: next });
  };
  const shown = useMemo(
    () => filterNodeTypes(types, { search, runtime, category }),
    [types, search, runtime, category],
  );
  const taken = useMemo(() => new Set(types.map((t) => t.id)), [types]);
  const current = open ? types.find((t) => t.id === open.id) : undefined;
  const close = () => {
    setOpen(null);
  };
  const clearAll = () => {
    setQuery(NO_FILTERS);
  };
  const actions: NodeTypeActions = {
    onOpen: (id) => {
      void navigate(`/my-nodes/${id}`);
    },
    onDuplicate: (id) => {
      setOpen({ kind: 'duplicate', id });
    },
    onViewYaml: (id) => {
      setOpen({ kind: 'yaml', id });
    },
    onDelete: (id) => {
      setOpen({ kind: 'delete', id });
    },
  };
  const active: ActiveFilter[] = [
    ...filterChip('runtime', 'Runtime', runtime, RUNTIMES, () => {
      setRuntime('');
    }),
    ...(category !== ANY_FUNCTION
      ? [
          {
            id: 'function',
            kind: 'Function',
            label: categoryLabel(category),
            onRemove: () => {
              setCategory(ANY_FUNCTION);
            },
          },
        ]
      : []),
  ];
  const readable = types.filter((t) => !t.loadError);
  const images = readable.filter((t) => t.runtime === 'image').length;
  const summary =
    types.length === 0
      ? undefined
      : `${count(types.length, 'custom node type', 'custom node types')}: ${count(images, 'container image', 'container images')}, ${count(readable.length - images, 'virtual machine', 'virtual machines')}`;

  const body = () => {
    if (library.status === 'loading')
      return (
        <List label="Node types">
          <ListRowSkeleton />
          <ListRowSkeleton />
          <ListRowSkeleton />
        </List>
      );
    if (library.status === 'failed')
      return (
        <LoadFailed what="your node types" reason={library.failure} onRetry={() => void store.refresh()} />
      );
    if (types.length === 0)
      return (
        <EmptyState icon={BoxesIcon} title="No custom node types yet" actions={<NewTypeMenu />}>
          A custom node type is your own container image or virtual machine, placed on the canvas like the
          built-in ones.
        </EmptyState>
      );
    return (
      <>
        <FilterBar
          label="Filter node types"
          search={search}
          onSearch={setSearch}
          searchLabel="Search"
          searchPlaceholder="Name, id or description"
          filters={
            <>
              <Select
                label="Runtime"
                options={RUNTIMES}
                value={runtime}
                onChange={(e) => {
                  setRuntime(e.target.value as '' | Runtime);
                }}
              />
              <Select
                label="Function"
                options={FUNCTIONS}
                value={category}
                onChange={(e) => {
                  setCategory(e.target.value);
                }}
              />
            </>
          }
          active={active}
          onClearAll={clearAll}
          shown={shown.length}
          total={types.length}
          noun="node type"
        />
        {shown.length === 0 ? (
          <NoMatches what="node types" onClear={clearAll} />
        ) : (
          <List label="Node types">
            {shown.map((t) => (
              <NodeTypeRow key={t.id} type={t} {...actions} />
            ))}
          </List>
        )}
      </>
    );
  };

  return (
    <div className="hs-page sc-mn-page">
      <PageHeader title="My nodes" summary={summary} actions={<NewTypeMenu />} />
      {body()}
      {current && open?.kind === 'yaml' && (
        <YamlDrawer type={current} render={store.render} onClose={close} />
      )}
      {current && open?.kind === 'duplicate' && (
        <DuplicateNodeTypeDialog
          type={current}
          taken={taken}
          onClose={close}
          onDuplicated={async (v) => {
            await store.put({ ...current, id: v.id, name: v.name }, { create: true, from: current.id });
            close();
            toast({ tone: 'success', text: `Created ${v.name}.` });
            void navigate(`/my-nodes/${v.id}`);
          }}
        />
      )}
      {current && open?.kind === 'delete' && (
        <DeleteNodeTypeDialog
          type={current}
          onClose={close}
          onDeleted={async () => {
            await store.remove(current);
            close();
            toast({ text: `Deleted ${current.name}.` });
          }}
        />
      )}
    </div>
  );
}
