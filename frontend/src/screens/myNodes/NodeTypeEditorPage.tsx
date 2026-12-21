import { useMemo, useRef, useState } from 'react';
import { useBlocker, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import {
  Banner,
  Breadcrumb,
  Button,
  CodeBlock,
  EmptyState,
  FormValidationScope,
  Menu,
  PageHeader,
  SaveBar,
  Skeleton,
  Tabs,
  useFormValidator,
  useToast,
} from '../../components';
import { BoxesIcon, DuplicateIcon, FileIcon, TrashIcon } from '../../icons';
import { LeaveDialog } from '../../features/leave/LeaveDialog';
import { DeleteNodeTypeDialog, DuplicateNodeTypeDialog, YamlDrawer } from './dialogs';
import { panelOf } from '../../features/nodeTypes/editorTabs';
import {
  changedFields,
  checkDraft,
  fromDraft,
  idFromName,
  newDraft,
  tabLabel,
  tabOf,
  tabsOf,
  toDraft,
  type Draft,
  type TabId,
} from '../../features/nodeTypes/nodeTypeForm';
import { useNodeTypes } from './store';
import type { CustomNodeType, Runtime } from '../../features/nodeTypes/types';
import { EMPTY_IMAGE } from '../../features/nodeTypes/defaults';
import { toYaml } from '../../features/nodeTypes/yaml';
import './MyNodesPage.css';
import { useUnloadWarning } from '../../features/leave/useUnloadWarning';
import { ApiError } from '../../api/errors';
import { LoadFailed } from '../../features/loading/LoadFailed';
import { errorMessage } from '../../format/errorMessage';

/** Built-in types, which open here only to say so. A sample until the API lists them. */
const BUILTIN_IDS: ReadonlySet<string> = new Set(['kali', 'openplc', 'frr_router', 'dnsmasq']);

/** Something that happened to the type elsewhere, for the prototype's states. */
export type Elsewhere = 'conflict' | 'updated' | 'deleted';

export interface NodeTypeEditorPageProps {
  /** Simulates another writer: the next save conflicts, or the file changed or went away. */
  elsewhere?: Elsewhere;
}

/** Focuses the first control of the field with `key`, after its tab has drawn. */
function focusField(key: string) {
  window.requestAnimationFrame(() => {
    const at = document.querySelector(`[data-field="${key.split('.').slice(0, 2).join('.')}"]`);
    const entry = key.split('.')[2];
    // A list entry is a row (EntryList item or EntryTable row): its invalid cell, else its first.
    const row = entry === undefined ? at : at?.querySelectorAll('tbody tr, li')[Number(entry)];
    const target =
      row?.querySelector<HTMLElement>('[aria-invalid="true"]') ??
      row?.querySelector<HTMLElement>('input, textarea, select, button[role="combobox"]');
    target?.focus();
  });
}

/** The field of an error, in the summary's words: "Network: port 2". */
function where(key: string, runtime: Runtime): string {
  const parts = key.split('.');
  const field = parts.length > 1 ? (parts[1] ?? '') : (parts[0] ?? '');
  const names: Record<string, string> = {
    name: 'name',
    id: 'id',
    url: 'dashboard URL',
    resolver: 'DNS resolver',
    ref: 'image',
    dockerfile: 'Dockerfile',
    ports: 'published port',
    mounts: 'mount',
    allow: 'allowed destination',
    cpu: 'CPU cores',
    cpuset: 'pinned cores',
    capAdd: 'capability',
    env: 'environment variable',
    cmd: 'command argument',
    disk: 'disk',
    kernelArgs: 'kernel arguments',
  };
  const n = parts[2] !== undefined ? ` ${String(Number(parts[2]) + 1)}` : '';
  return `${tabLabel(tabOf(key, runtime))}: ${names[field] ?? field}${n}`;
}

/** The editor of one custom node type, or of a new one: tabs, error summary and save bar. */
export function NodeTypeEditorPage({ elsewhere }: NodeTypeEditorPageProps) {
  const { id = 'new' } = useParams();
  const [params] = useSearchParams();
  const [types, store, library] = useNodeTypes();
  const isNew = id === 'new';
  const stored = isNew ? undefined : types.find((t) => t.id === id);
  if (isNew) {
    // VM images opens /my-nodes/new?vm=<disk>: a virtual machine booting that disk.
    const disk = params.get('vm') ?? '';
    const runtime: Runtime = params.get('runtime') === 'vm' || disk ? 'vm' : 'image';
    return (
      <Editor
        key={`new-${runtime}-${disk}`}
        base={null}
        runtime={runtime}
        disk={disk}
        taken={types}
        store={store}
      />
    );
  }
  // Opened by its address: the library is still being read, or could not be.
  if (!stored && library.status === 'loading')
    return (
      <div className="hs-page" role="status" aria-busy="true" aria-label="Loading the node type">
        <Skeleton width={0.3} />
        <Skeleton width={1} />
        <Skeleton width={0.8} />
      </div>
    );
  if (!stored && library.status === 'failed')
    return (
      <div className="hs-page">
        <LoadFailed what="the node type" reason={library.failure} onRetry={() => void store.refresh()} />
      </div>
    );
  if (!stored) return <Missing id={id} taken={types} store={store} />;
  if (stored.image?.source === 'packages') return <ReadOnly type={stored} />;
  return (
    <Editor
      key={id}
      base={stored}
      runtime={stored.runtime}
      taken={types}
      store={store}
      elsewhere={elsewhere}
    />
  );
}

/** A type id that is not in the library: built-in, or gone. */
function Missing({
  id,
  taken,
  store,
}: {
  id: string;
  taken: readonly CustomNodeType[];
  store: ReturnType<typeof useNodeTypes>[1];
}) {
  const navigate = useNavigate();
  const toast = useToast();
  const [duplicating, setDuplicating] = useState(false);
  const isBuiltIn = BUILTIN_IDS.has(id);
  const takenIds = useMemo(() => new Set(taken.map((t) => t.id)), [taken]);
  const builtinSeed: CustomNodeType = useMemo(
    () => ({
      id,
      name: id,
      description: '',
      icon: '',
      category: 'custom',
      runtime: 'image',
      url: '',
      resolver: '',
      image: { ...EMPTY_IMAGE },
      revision: '',
    }),
    [id],
  );
  const back = (
    <Button
      label="Back to My nodes"
      onClick={() => {
        void navigate('/my-nodes');
      }}
    />
  );
  return (
    <div className="hs-page sc-mn-page">
      <Breadcrumb trail={[{ label: 'My nodes', href: '/my-nodes' }]} current={id} />
      <PageHeader title={id} summary={isBuiltIn ? 'Built-in node type.' : 'Custom node type not found.'} />
      {isBuiltIn ? (
        <EmptyState
          icon={BoxesIcon}
          title={`"${id}" is a built-in type`}
          actions={
            <>
              <Button
                label="Duplicate as a custom type"
                variant="primary"
                onClick={() => {
                  setDuplicating(true);
                }}
              />
              {back}
            </>
          }
        >
          Built-in types come with Heracles. Duplicate it to make your own version.
        </EmptyState>
      ) : (
        <EmptyState icon={BoxesIcon} title={`No custom type "${id}"`} actions={back}>
          It may have been deleted or renamed on disk.
        </EmptyState>
      )}
      {duplicating && (
        <DuplicateNodeTypeDialog
          type={builtinSeed}
          taken={takenIds}
          onClose={() => {
            setDuplicating(false);
          }}
          onDuplicated={async (v) => {
            await store.put({ ...builtinSeed, id: v.id, name: v.name }, { create: true, from: id });
            setDuplicating(false);
            toast({ tone: 'success', text: `Created ${v.name}.` });
            void navigate(`/my-nodes/${v.id}`);
          }}
        />
      )}
    </div>
  );
}

/** A package-list image: this form cannot carry it, so it shows its file and offers a copy. */
function ReadOnly({ type }: { type: CustomNodeType }) {
  return (
    <div className="hs-page sc-mn-page">
      <Breadcrumb trail={[{ label: 'My nodes', href: '/my-nodes' }]} current={type.name} />
      <PageHeader title={type.name} summary="Container image." />
      <Banner tone="info" title="Read-only here.">
        This type builds its image from a package list, which this form cannot edit. Edit its file, or
        duplicate it into a Dockerfile type.
      </Banner>
      <CodeBlock language="yaml" code={toYaml(type)} caption={`~/.heracles/nodes/custom/${type.id}.yaml`} />
    </div>
  );
}

interface EditorProps {
  /** The disk a new virtual machine starts with, from VM images. */
  disk?: string;
  /** The stored type; null for a new one. */
  base: CustomNodeType | null;
  runtime: Runtime;
  taken: readonly CustomNodeType[];
  store: ReturnType<typeof useNodeTypes>[1];
  elsewhere?: Elsewhere | undefined;
}

type Dialog = 'yaml' | 'duplicate' | 'delete' | null;

/** The form itself. */
function Editor({ base, runtime, disk = '', taken, store, elsewhere }: EditorProps) {
  const navigate = useNavigate();
  const toast = useToast();
  const isNew = base === null;
  const [saved, setSaved] = useState<Draft>(() => (base ? toDraft(base) : newDraft(runtime)));
  const [draft, setDraft] = useState<Draft>(() => (disk ? { ...saved, vm: { ...saved.vm, disk } } : saved));
  const [idEdited, setIdEdited] = useState(!isNew);
  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set());
  const [submitted, setSubmitted] = useState(false);
  const [summary, setSummary] = useState(false);
  const [params] = useSearchParams();
  // ?tab=security opens that tab: a link can point at one part of the type.
  const [tab, setTab] = useState<TabId>(() => {
    const asked = params.get('tab');
    return tabsOf(runtime).find((t) => t === asked) ?? 'general';
  });
  const [busy, setBusy] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [notice, setNotice] = useState<'updated' | 'deleted' | null>(
    elsewhere === 'updated' || elsewhere === 'deleted' ? elsewhere : null,
  );
  const [dialog, setDialog] = useState<Dialog>(null);
  const leaving = useRef(false);
  const summaryRef = useRef<HTMLDivElement>(null);
  const validator = useFormValidator();
  const [controlInvalid, setControlInvalid] = useState(false);

  const takenIds = useMemo(() => new Set(taken.map((t) => t.id)), [taken]);
  const errors = useMemo(() => checkDraft(draft, { isNew, taken: takenIds }), [draft, isNew, takenIds]);
  const changes = changedFields(saved, draft).length;
  const dirty = isNew || changes > 0;
  const shownKeys = Object.keys(errors).filter((k) => submitted || touched.has(k));
  const errorOf = (key: string) => (submitted || touched.has(key) ? errors[key] : undefined);
  // The title is the saved name: it does not jump while the Name field is edited.
  const name = isNew
    ? `New ${runtime === 'vm' ? 'virtual machine' : 'container image'}`
    : saved.name || saved.id;
  const current = base ? fromDraft(saved, base) : null;

  const blocker = useBlocker(({ currentLocation, nextLocation }) => {
    return dirty && !leaving.current && currentLocation.pathname !== nextLocation.pathname;
  });
  useUnloadWarning(dirty);

  const set = (change: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...change }));
  };
  const blur = (key: string) => {
    setTouched((t) => new Set(t).add(key));
  };
  const leave = (to: string) => {
    leaving.current = true;
    void navigate(to);
  };
  const discard = () => {
    if (isNew) leave('/my-nodes');
    else {
      setDraft(saved);
      setTouched(new Set());
      setSubmitted(false);
      setSummary(false);
      setControlInvalid(false);
    }
  };
  const save = async (force = false) => {
    setSubmitted(true);
    const controlsValid = validator.validate();
    setControlInvalid(!controlsValid);
    if (Object.keys(errors).length > 0) {
      setSummary(true);
      window.requestAnimationFrame(() => summaryRef.current?.focus());
      return;
    }
    if (!controlsValid) {
      window.requestAnimationFrame(() => {
        document.querySelector<HTMLElement>('.sc-mn-panel [aria-invalid="true"]')?.focus();
      });
      return;
    }
    // A story's stand-in for another writer: the first save meets a newer copy.
    if (elsewhere === 'conflict' && !force && !conflict) {
      setConflict(true);
      return;
    }
    setBusy(true);
    let next: CustomNodeType;
    try {
      next = await store.put(fromDraft(draft, base ?? { revision: '' }), { create: isNew, force });
    } catch (e) {
      // Someone saved the type since it was opened: the page asks which copy wins.
      if (e instanceof ApiError && e.failure === 'conflict' && !isNew) setConflict(true);
      else
        toast({
          tone: 'danger',
          text: `Could not save ${draft.name.trim() || 'the type'}.`,
          detail: errorMessage(e),
        });
      return;
    } finally {
      setBusy(false);
    }
    const fresh = toDraft(next);
    setSaved(fresh);
    setDraft(fresh);
    setConflict(false);
    setNotice(null);
    setSubmitted(false);
    setTouched(new Set());
    toast({
      tone: 'success',
      text: isNew ? `Created ${next.name}.` : `Saved ${next.name}.`,
      ...(!isNew && { detail: 'Scenarios that place it pick the change up at their next deploy.' }),
    });
    if (isNew) leave(`/my-nodes/${next.id}`);
  };

  const tabs = tabsOf(runtime).map((t) => {
    const n = shownKeys.filter((k) => tabOf(k, runtime) === t).length;
    const execOff = t === 'execution' && draft.image.source !== 'ref';
    return {
      id: t,
      label: tabLabel(t),
      ...(n > 0 && { count: n, countTone: 'danger' as const }),
      ...(execOff && { disabledReason: 'The Dockerfile sets the command and the environment.' }),
      panel: (
        <div className="sc-mn-panel">
          {panelOf(t, {
            draft,
            set,
            errorOf,
            blur,
            isNew,
            onNameChange: (v) => {
              set(idEdited ? { name: v } : { name: v, id: idFromName(v) });
            },
            onIdChange: (v) => {
              setIdEdited(true);
              set({ id: v });
            },
          })}
        </div>
      ),
    };
  });
  const kind = runtime === 'vm' ? 'Virtual machine' : 'Container image';
  const summaryText = isNew
    ? runtime === 'vm'
      ? 'A QEMU guest booting a disk from VM images.'
      : 'A container from a registry image or a Dockerfile.'
    : `${kind}. Changes apply at the next deploy of the scenarios that place it.`;

  return (
    <div className="sc-mn-editor">
      <div className="hs-page sc-mn-page">
        <Breadcrumb trail={[{ label: 'My nodes', href: '/my-nodes' }]} current={name} />
        <PageHeader
          title={name}
          hasError={(summary && shownKeys.length > 0) || controlInvalid}
          summary={summaryText}
          actions={
            current && (
              <>
                <Button
                  label="View YAML"
                  icon={FileIcon}
                  onClick={() => {
                    setDialog('yaml');
                  }}
                />
                <Menu
                  label="More actions"
                  iconOnly
                  entries={[
                    {
                      kind: 'item',
                      label: 'Duplicate',
                      icon: DuplicateIcon,
                      onSelect: () => {
                        setDialog('duplicate');
                      },
                    },
                    { kind: 'separator' },
                    {
                      kind: 'item',
                      label: 'Delete',
                      icon: TrashIcon,
                      danger: true,
                      onSelect: () => {
                        setDialog('delete');
                      },
                    },
                  ]}
                />
              </>
            )
          }
        />
        {summary && shownKeys.length > 0 && (
          <div ref={summaryRef} tabIndex={-1} className="sc-mn-summary">
            <Banner
              tone="danger"
              title={`${shownKeys.length === 1 ? '1 field needs' : `${String(shownKeys.length)} fields need`} a fix before saving:`}
            >
              <ul className="sc-mn-summary__list">
                {shownKeys.map((k) => (
                  <li key={k}>
                    <a
                      href={`#${k}`}
                      onClick={(e) => {
                        e.preventDefault();
                        setTab(tabOf(k, runtime));
                        focusField(k);
                      }}
                    >
                      {where(k, runtime)}
                    </a>
                    : {errors[k]}
                  </li>
                ))}
              </ul>
            </Banner>
          </div>
        )}
        {conflict && (
          <Banner
            tone="warning"
            title="This type changed since you opened it."
            actions={
              <>
                <Button
                  label="Reload theirs"
                  size="sm"
                  onClick={() => {
                    setConflict(false);
                    setDraft(saved);
                  }}
                />
                <Button label="Overwrite with mine" size="sm" onClick={() => void save(true)} />
              </>
            }
          >
            Your changes are still in the form. Reload to see theirs (yours are lost), or overwrite theirs
            with yours.
          </Banner>
        )}
        {notice === 'updated' && (
          <Banner
            tone="info"
            title="Updated from disk."
            onDismiss={() => {
              setNotice(null);
            }}
          >
            {draft.id}.yaml changed outside this page; the form shows the new version.
          </Banner>
        )}
        {notice === 'deleted' && (
          <Banner
            tone="warning"
            title="This type was deleted."
            actions={
              <Button
                label="Leave"
                size="sm"
                variant="ghost"
                onClick={() => {
                  leave('/my-nodes');
                }}
              />
            }
          >
            Its file is gone from the library. Save creates it again from this form.
          </Banner>
        )}
        <FormValidationScope validator={validator}>
          <Tabs
            label="Sections"
            tabs={tabs}
            selected={tab}
            onSelect={(t) => {
              setTab(t as TabId);
            }}
          />
        </FormValidationScope>
      </div>
      <SaveBar
        count={isNew ? Math.max(1, changes) : changes}
        busy={busy}
        {...(!isNew && { hint: `Saved to ${draft.id}.yaml.` })}
        {...(isNew && { countLabel: () => 'Not created yet' })}
        onSave={() => void save()}
        onDiscard={discard}
      />
      <LeaveDialog
        open={blocker.state === 'blocked'}
        changes={Math.max(1, changes)}
        subject={name}
        onStay={() => {
          blocker.reset?.();
        }}
        onDiscard={() => {
          blocker.proceed?.();
        }}
      />
      {current && dialog === 'yaml' && (
        <YamlDrawer
          render={store.render}
          type={current}
          onClose={() => {
            setDialog(null);
          }}
        />
      )}
      {current && dialog === 'duplicate' && (
        <DuplicateNodeTypeDialog
          type={current}
          taken={takenIds}
          onClose={() => {
            setDialog(null);
          }}
          onDuplicated={async (v) => {
            await store.put(
              { ...fromDraft(draft, current), id: v.id, name: v.name },
              { create: true, from: current.id },
            );
            setDialog(null);
            toast({ tone: 'success', text: `Created ${v.name}.` });
            leave(`/my-nodes/${v.id}`);
          }}
        />
      )}
      {current && dialog === 'delete' && (
        <DeleteNodeTypeDialog
          type={current}
          onClose={() => {
            setDialog(null);
          }}
          onDeleted={async () => {
            await store.remove(current);
            toast({ text: `Deleted ${current.name}.` });
            leave('/my-nodes');
          }}
        />
      )}
    </div>
  );
}
