import type { CheckResult } from '../../features/diagnostics/types';
import { filterChip } from '../../features/lists/filterChip';
import { useMemo, useRef, useState, type DragEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Banner,
  Button,
  EmptyState,
  FilterBar,
  List,
  ListRow,
  ListRowSkeleton,
  Menu,
  Meter,
  PageHeader,
  Popover,
  Progress,
  Select,
  Tag,
  useToast,
  type ActiveFilter,
  type MenuEntry,
  type SelectOption,
} from '../../components';
import { formatBytes } from '../../format/bytes';
import {
  CopyIcon,
  CpuIcon,
  FixIcon,
  PlusIcon,
  RefreshIcon,
  SpinnerIcon,
  StorageIcon,
  TrashIcon,
  UploadIcon,
  UsbIcon,
  WarningIcon,
  type IconComponent,
} from '../../icons';
import { DeleteImageDialog, FixDialog, UploadDialog } from './dialogs';
import {
  canConvert,
  needsWork,
  ROLE_TEXT,
  shows,
  usageOf,
  usersText,
  type UsableFilter,
  type UseFilter,
} from './library';
import type { ImageUser, Role, VMImage, VMLibrary, Verdict } from './types';
import { UserList } from './UserList';
import './VMImagesPage.css';
import { errorMessage } from '../../format/errorMessage';
import { useQueryFilters } from '../../hooks/useQueryFilters';
import { LoadFailed, StaleNotice } from '../../features/loading/LoadFailed';
import { useCopy } from '../../hooks/useCopy';
import { useResource } from '../../hooks/useResource';
import { useReturnFocus } from '../../hooks/useReturnFocus';
import { NoMatches } from '../../features/lists/NoMatches';

export interface VMImagesPageProps {
  /** Lists the library and the disk it lives on. */
  load: () => Promise<VMLibrary>;
  /** Lists who uses the images, and who could not be read. */
  loadUsers: () => Promise<readonly ImageUser[]>;
  /** What the host's check on KVM finds. */
  checkKvm: () => Promise<CheckResult>;
  /** Asks the backend what a file is, from its first bytes. */
  inspect: (file: File) => Promise<Verdict>;
  /**
   * Asks the backend to take a file under a name, rejecting with why it does not; resolves to what
   * sends its bytes, reporting the share sent (0 to 1), until the signal cancels it.
   */
  upload: (
    file: File,
    name: string,
  ) => Promise<(progress: (share: number) => void, signal: AbortSignal) => Promise<unknown>>;
  /** Deletes one image. */
  remove: (name: string) => Promise<void>;
}

const ROLE_ICON: Record<Role, IconComponent> = { disk: StorageIcon, kernel: CpuIcon, usb: UsbIcon };

const USABLE: readonly SelectOption[] = [
  { value: '', label: 'Any' },
  { value: 'disk', label: ROLE_TEXT.disk.filter },
  { value: 'kernel', label: ROLE_TEXT.kernel.filter },
  { value: 'usb', label: ROLE_TEXT.usb.filter },
  { value: 'none', label: 'Not usable' },
];
const USE: readonly SelectOption[] = [
  { value: '', label: 'Any use' },
  { value: 'used', label: 'In use' },
  { value: 'unused', label: 'Unused' },
];
const SORTS: readonly SelectOption[] = [
  { value: 'name', label: 'Name' },
  { value: 'size', label: 'Largest first' },
  { value: 'recent', label: 'Recently added' },
];
type Sort = 'name' | 'size' | 'recent';

/** The filters as the address holds them, and the values the use and sort selects accept. */
const NO_FILTERS = { q: '', usable: '', use: '', sort: 'name' };
const ALLOWED = { use: ['', 'used', 'unused'], sort: ['name', 'size', 'recent'] };

/** A running upload, shown above the list and as a row the listing does not have yet. */
interface Job {
  row: VMImage;
  share: number;
  abort: AbortController;
}

/** The My Nodes editor for a new vm type, with this file chosen as its disk or kernel. */
export function newTypeHref(name: string): string {
  return `/my-nodes/new?vm=${encodeURIComponent(name)}`;
}

/** Orders a copy of the images by the chosen key. */
function sorted(images: readonly VMImage[], sort: Sort): VMImage[] {
  const out = [...images];
  if (sort === 'size') out.sort((a, b) => b.sizeBytes - a.sizeBytes);
  else if (sort === 'recent') out.sort((a, b) => b.modifiedAt.localeCompare(a.modifiedAt));
  else out.sort((a, b) => a.name.localeCompare(b.name));
  return out;
}

/** What a file being uploaded looks like until the next listing: the backend's verdict, if it gave one. */
function placeholder(file: File, name: string, verdict: Verdict | undefined): VMImage {
  const found = verdict ?? { format: 'unknown' as const, formatText: 'Format not read', usableAs: [] };
  return { ...found, name, sizeBytes: file.size, modifiedAt: new Date().toISOString() };
}

/**
 * The VM images page: the disk files, kernels and USB images vm nodes use, what each can be used
 * as, who uses it, and room on the disk for the next upload. Node types are made in My Nodes; a
 * row's New VM node type opens that editor with the file chosen.
 */
export function VMImagesPage({ load, loadUsers, checkKvm, inspect, upload, remove }: VMImagesPageProps) {
  const toast = useToast();
  const copy = useCopy();
  const navigate = useNavigate();
  const {
    data: lib = null,
    setData: setLib,
    status,
    failure,
    stale,
    refreshing,
    reload: reloadImages,
  } = useResource(load);
  // Apart from the images: reading every scenario takes longer, and may fail alone.
  const readUsers = useResource(loadUsers);
  const usersFailure = readUsers.stale?.reason ?? readUsers.failure;
  // Users read before a failed refresh may not be all of them.
  const users = usersFailure ? undefined : readUsers.data;
  const { reload: reloadUsers } = readUsers;
  const reload = () => {
    reloadImages();
    reloadUsers();
  };
  const kvm = useResource(checkKvm);
  // The filters live in the address, so a reload, Back or a shared link shows the same list.
  const [query, setQuery] = useQueryFilters(NO_FILTERS, ALLOWED);
  const search = query.q;
  const usable = query.usable as UsableFilter;
  const use = query.use as UseFilter;
  const sort = query.sort as Sort;
  const setSearch = (q: string) => {
    setQuery({ q });
  };
  const setUsable = (next: UsableFilter) => {
    setQuery({ usable: next });
  };
  const setUse = (next: UseFilter) => {
    setQuery({ use: next });
  };
  const setSort = (next: Sort) => {
    setQuery({ sort: next });
  };
  const [jobs, setJobs] = useState<readonly Job[]>([]);
  const [deleting, setDeleting] = useState<ReadonlySet<string>>(new Set());
  const [uploadFile, setUploadFile] = useState<File | null | undefined>(undefined);
  const [toDelete, setToDelete] = useState<VMImage | null>(null);
  const [toFix, setToFix] = useState<VMImage | null>(null);
  const [dragging, setDragging] = useState(false);
  const listRef = useRef<HTMLElement>(null);

  const { remember, restore } = useReturnFocus(() => listRef.current);

  const setJob = (name: string, change: Partial<Job> | null) => {
    setJobs((all) =>
      change === null
        ? all.filter((j) => j.row.name !== name)
        : all.map((j) => (j.row.name === name ? { ...j, ...change } : j)),
    );
  };

  /** Has the backend take one file, rejecting with why it does not; then closes the dialog and sends it. */
  const startUpload = async (file: File, name: string, verdict: Verdict | undefined) => {
    const send = await upload(file, name);
    setUploadFile(undefined);
    restore();
    void sendFile(send, placeholder(file, name, verdict));
  };

  /** Sends one file; its row appears at once and the list is read again when it ends. */
  const sendFile = async (send: Awaited<ReturnType<typeof upload>>, row: VMImage) => {
    const { name } = row;
    const abort = new AbortController();
    setJobs((all) => [...all, { row, share: 0, abort }]);
    try {
      await send((share) => {
        setJob(name, { share });
      }, abort.signal);
      toast({ tone: 'success', text: `Uploaded ${name}.` });
      setLib((cur) => (cur ? { ...cur, images: [...cur.images.filter((i) => i.name !== name), row] } : cur));
      reloadImages();
    } catch (e) {
      if (abort.signal.aborted) toast({ text: `Upload of ${name} cancelled.` });
      else toast({ tone: 'danger', text: `Could not upload ${name}.`, detail: errorMessage(e) });
    } finally {
      setJob(name, null);
    }
  };

  const startDelete = async (i: VMImage) => {
    setToDelete(null);
    restore();
    setDeleting((d) => new Set([...d, i.name]));
    try {
      await remove(i.name);
      setLib((cur) => (cur ? { ...cur, images: cur.images.filter((x) => x.name !== i.name) } : cur));
      toast({ tone: 'success', text: `Deleted ${i.name}.` });
    } catch (e) {
      toast({ tone: 'danger', text: `Could not delete ${i.name}.`, detail: errorMessage(e) });
    } finally {
      setDeleting((d) => {
        const next = new Set(d);
        next.delete(i.name);
        return next;
      });
    }
  };

  const images = useMemo(() => {
    const listed = lib?.images ?? [];
    return [...listed, ...jobs.map((j) => j.row).filter((r) => !listed.some((i) => i.name === r.name))];
  }, [lib, jobs]);
  const shown = useMemo(
    () =>
      sorted(
        images.filter((i) => shows(i, usageOf(i.name, users), search, usable, use)),
        sort,
      ),
    [images, users, search, usable, use, sort],
  );
  const broken = images.filter(needsWork).length;
  const unread = users?.filter((u) => u.loadError) ?? [];
  const used = images.reduce((n, i) => n + i.sizeBytes, 0);
  const ready = status === 'ready';

  const clear = () => {
    setQuery({ q: '', usable: '', use: '' });
  };

  const header = (
    <PageHeader
      title="VM images"
      summary="The disks, kernels and USB images that vm nodes boot or attach"
      actions={
        ready && (
          <>
            <Button label="Refresh" icon={RefreshIcon} busy={refreshing} onClick={reload} />
            <Button
              label="Upload image"
              variant="primary"
              icon={UploadIcon}
              onClick={() => {
                remember();
                setUploadFile(null);
              }}
            />
          </>
        )
      }
    />
  );

  if (status === 'failed') {
    return (
      <div className="hs-page sc-vm-page">
        {header}
        <LoadFailed what="the VM images" reason={failure} onRetry={reload} />
      </div>
    );
  }

  /** The row menu: make a node type, fix, copy the name, delete. */
  const entries = (i: VMImage): MenuEntry[] => {
    const bootable = i.usableAs.includes('disk') || i.usableAs.includes('kernel');
    const busy = jobs.some((j) => j.row.name === i.name);
    return [
      ...(bootable
        ? [
            {
              kind: 'item' as const,
              label: 'New VM node type',
              icon: PlusIcon,
              href: newTypeHref(i.name),
            },
          ]
        : []),
      ...(i.fix
        ? [
            {
              kind: 'item' as const,
              label: 'Show the fix',
              icon: FixIcon,
              onSelect: () => {
                remember();
                setToFix(i);
              },
            },
          ]
        : []),
      {
        kind: 'item',
        label: 'Copy name',
        icon: CopyIcon,
        onSelect: () => {
          copy(i.name, `Copied ${i.name}.`, 'Select the name and press Ctrl+C.');
        },
      },
      { kind: 'separator' },
      {
        kind: 'item',
        label: 'Delete image',
        icon: TrashIcon,
        danger: true,
        ...(busy ? { disabledReason: 'Wait for the upload to end.' } : {}),
        onSelect: () => {
          remember();
          setToDelete(i);
        },
      },
    ];
  };

  /** Who names the image, as a popover of links; "Unused" only when it is sure that nobody does. */
  const usedBy = (i: VMImage) => {
    const { users: by, known } = usageOf(i.name, users);
    if (by.length === 0)
      return (
        <span className="sc-vm-sub sc-vm-unused">
          {known ? 'Unused' : readUsers.status === 'loading' ? 'Reading use' : 'Use not known'}
        </span>
      );
    return (
      <Popover label={usersText(by)} variant="ghost" size="sm" title={`Used by, ${i.name}`}>
        <UserList users={by} />
      </Popover>
    );
  };

  const row = (i: VMImage) => {
    const uploading = jobs.some((j) => j.row.name === i.name);
    const removing = deleting.has(i.name);
    const first = i.usableAs[0];
    const bootable = i.usableAs.includes('disk') || i.usableAs.includes('kernel');
    const word = i.unreadable
      ? 'Not checked'
      : first
        ? i.usableAs.map((r) => ROLE_TEXT[r].label).join(', ')
        : 'Not usable';
    const StatusIcon = first && !i.unreadable ? ROLE_ICON[first] : WarningIcon;
    // Two forms: the tags, and in a narrow list (one icon wide status column) the icon alone.
    const status = (
      <span className="sc-vm-status">
        <span className="sc-vm-status__full sc-vm-tags">
          {first && !i.unreadable ? (
            i.usableAs.map((r) => <Tag key={r} label={ROLE_TEXT[r].label} />)
          ) : (
            <Tag label={word} tone="warning" icon={WarningIcon} />
          )}
        </span>
        <span
          className={first && !i.unreadable ? 'sc-vm-status__icon' : 'sc-vm-status__icon is-warning'}
          title={word}
        >
          <StatusIcon className="hs-icon" aria-hidden />
          <span className="hs-visually-hidden">{word}</span>
        </span>
      </span>
    );
    const primary =
      i.fix && canConvert(i) ? (
        <Button
          label="Fix"
          size="sm"
          icon={FixIcon}
          collapsible
          onClick={() => {
            remember();
            setToFix(i);
          }}
        />
      ) : bootable ? (
        <Button
          label="New VM node type"
          size="sm"
          icon={PlusIcon}
          collapsible
          onClick={() => {
            void navigate(newTypeHref(i.name));
          }}
        />
      ) : null;
    const busyWord = uploading ? 'Uploading' : removing ? 'Deleting' : undefined;
    return (
      <ListRow
        key={i.name}
        title={i.name}
        icon={first ? ROLE_ICON[first] : WarningIcon}
        description={i.formatText + (i.virtualBytes ? `, ${formatBytes(i.virtualBytes)} virtual` : '')}
        {...(i.problem ? { detail: i.problem, detailTone: first ? 'neutral' : 'warning' } : {})}
        data={usedBy(i)}
        dataCompact={
          <span className="sc-vm-compact">
            {usedBy(i)}
            <span className="sc-vm-sub">{formatBytes(i.sizeBytes)}</span>
          </span>
        }
        status={status}
        time={<span className="sc-vm-size">{formatBytes(i.sizeBytes)}</span>}
        actions={
          busyWord ? (
            <span className="sc-vm-busy" role="status">
              <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
              {busyWord}
            </span>
          ) : (
            <>
              {/* An empty first cell keeps the menu in its column when a row has no main action. */}
              {primary ?? <span />}
              <Menu
                label={`More actions for ${i.name}`}
                iconOnly
                variant="ghost"
                size="sm"
                entries={entries(i)}
              />
            </>
          )
        }
      />
    );
  };

  const active: ActiveFilter[] = [
    ...filterChip('usable', 'Usable as', usable, USABLE, () => {
      setUsable('');
    }),
    ...filterChip('use', 'Use', use, USE, () => {
      setUse('');
    }),
  ];

  const loading = status === 'loading';
  const total = lib?.diskTotalBytes ?? 1;
  const free = lib?.diskFreeBytes ?? 0;
  const max = lib?.maxUploadBytes ?? 0;

  const onDragOver = (e: DragEvent) => {
    if (!ready || !e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    setDragging(true);
  };
  const onDrop = (e: DragEvent) => {
    if (!ready) return;
    e.preventDefault();
    setDragging(false);
    const f = e.dataTransfer.files[0];
    if (f) {
      remember();
      setUploadFile(f);
    }
  };

  return (
    <div
      className={dragging ? 'hs-page sc-vm-page is-dropping' : 'hs-page sc-vm-page'}
      onDragOver={onDragOver}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) setDragging(false);
      }}
      onDrop={onDrop}
    >
      {header}
      {stale && (
        <StaleNotice
          what="the library"
          asOf={stale.asOf}
          reason={stale.reason}
          refreshing={refreshing}
          onRetry={reload}
        />
      )}
      {kvm.status !== 'loading' && kvm.data?.status !== 'ok' && (
        <Banner
          tone={kvm.data?.status === 'warning' ? 'warning' : 'info'}
          title={kvm.data?.status === 'warning' ? 'vm nodes may not start with KVM.' : 'KVM is not verified.'}
          actions={
            <Button label="Open Diagnostics" size="sm" onClick={() => void navigate('/diagnostics')} />
          }
        >
          {kvm.data?.detail ?? kvm.failure}
        </Banner>
      )}
      {usersFailure && (
        <Banner
          tone="warning"
          title="Could not read who uses the images."
          actions={<Button label="Retry" size="sm" onClick={reloadUsers} />}
        >
          {usersFailure}
        </Banner>
      )}
      {unread.length > 0 && (
        <Banner tone="warning" title={`${usersText(unread)} could not be read.`}>
          <span className="hs-banner__detail">An image they use shows as not known.</span>
          <UserList users={unread} />
        </Banner>
      )}
      <div className="sc-vm-stack">
        <Meter
          label="Disk holding the VM images"
          icon={StorageIcon}
          value={lib ? total - free : null}
          max={total}
          valueText={`${formatBytes(free)} free`}
          detail={`of ${formatBytes(total)}; VM images take ${formatBytes(used)} in ${String(images.length)} files`}
          warnAt={total - max}
          warningLabel="Low space"
          note={`Largest upload allowed: ${formatBytes(max)}`}
          loading={loading}
        />
        {broken > 0 && usable !== 'none' && (
          <Banner
            tone="warning"
            title={`${String(broken)} ${broken === 1 ? 'file needs' : 'files need'} work`}
            actions={
              <Button
                label="Show them"
                size="sm"
                onClick={() => {
                  setUsable('none');
                  listRef.current?.focus();
                }}
              />
            }
          >
            before a vm node can use them.
          </Banner>
        )}
      </div>
      {jobs.length > 0 && (
        <div className="sc-vm-stack">
          {jobs.map((j) => (
            <Progress
              key={j.row.name}
              label={`Uploading ${j.row.name}`}
              value={j.share}
              valueText={`${formatBytes(j.share * j.row.sizeBytes)} of ${formatBytes(j.row.sizeBytes)}`}
              action={
                <Button
                  label="Cancel upload"
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    j.abort.abort();
                  }}
                />
              }
            />
          ))}
          <p className="sc-vm-sub">Keep this tab open until the upload ends.</p>
        </div>
      )}
      <section className="sc-vm-stack" ref={listRef} tabIndex={-1} aria-label="VM images list">
        <FilterBar
          label="Filter VM images"
          search={search}
          onSearch={setSearch}
          searchLabel="Search"
          searchPlaceholder="Name or format"
          filters={
            <>
              <Select
                label="Usable as"
                options={USABLE}
                value={usable}
                onChange={(e) => {
                  setUsable(e.target.value as UsableFilter);
                }}
              />
              <Select
                label="Use"
                options={USE}
                value={use}
                onChange={(e) => {
                  setUse(e.target.value as UseFilter);
                }}
              />
            </>
          }
          sort={
            <Select
              label="Sort"
              options={SORTS}
              value={sort}
              onChange={(e) => {
                setSort(e.target.value as Sort);
              }}
            />
          }
          active={active}
          onClearAll={clear}
          shown={shown.length}
          total={images.length}
          noun="image"
        />
        {loading ? (
          <List label="VM images">
            {[0, 1, 2, 3].map((k) => (
              <ListRowSkeleton key={k} />
            ))}
          </List>
        ) : images.length === 0 ? (
          <EmptyState
            icon={StorageIcon}
            title="No VM images yet"
            actions={
              <Button
                label="Upload image"
                variant="primary"
                icon={UploadIcon}
                onClick={() => {
                  remember();
                  setUploadFile(null);
                }}
              />
            }
          >
            Upload a qcow2 disk, a multiboot kernel or a USB image, or drop a file on this page.
          </EmptyState>
        ) : shown.length === 0 ? (
          <NoMatches what="VM images" hidden={images.length} compact onClear={clear} />
        ) : (
          <List label="VM images">{shown.map(row)}</List>
        )}
        {ready && images.length > 0 && (
          <p className="sc-vm-sub">Drop a file anywhere on this page to upload it.</p>
        )}
      </section>
      {uploadFile !== undefined && lib && (
        <UploadDialog
          open
          onClose={() => {
            setUploadFile(undefined);
            restore();
          }}
          initialFile={uploadFile}
          maxBytes={Math.min(max, free)}
          inspect={inspect}
          onUpload={startUpload}
        />
      )}
      {toDelete && (
        <DeleteImageDialog
          open
          onClose={() => {
            setToDelete(null);
            restore();
          }}
          image={toDelete}
          use={usageOf(toDelete.name, users)}
          onConfirm={() => void startDelete(toDelete)}
        />
      )}
      {toFix && lib && (
        <FixDialog
          open
          onClose={() => {
            setToFix(null);
            restore();
          }}
          image={toFix}
          folder={lib.folder}
        />
      )}
    </div>
  );
}
