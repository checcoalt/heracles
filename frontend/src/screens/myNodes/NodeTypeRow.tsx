import { Identifier, ListRow, Menu, categoryLabel, colorCategory, type MenuEntry } from '../../components';
import {
  BoxesIcon,
  DuplicateIcon,
  EditIcon,
  FileIcon,
  MonitorIcon,
  TrashIcon,
  useNamedIcon,
} from '../../icons';
import { count } from '../../format/plural';
import type { CustomNodeType } from '../../features/nodeTypes/types';

/** What a row can ask the page to do. */
export interface NodeTypeActions {
  onOpen: (id: string) => void;
  onDuplicate: (id: string) => void;
  onViewYaml: (id: string) => void;
  onDelete: (id: string) => void;
}

export interface NodeTypeRowProps extends NodeTypeActions {
  type: CustomNodeType;
}

/** The function of a type: a dot in its category color, then its name. */
export function FunctionLabel({ category }: { category: string }) {
  return (
    <span className="sc-mn-fn">
      <span className={`sc-mn-fn__dot sc-mn-fn__dot--${colorCategory(category)}`} aria-hidden />
      {categoryLabel(category)}
    </span>
  );
}

/** Where the type comes from, in a few words: the image, the first Dockerfile line, the disk. */
export function sourceText(t: CustomNodeType): string {
  if (t.vm) return t.vm.disk;
  const i = t.image;
  if (!i) return '';
  if (i.source === 'ref') return i.ref;
  if (i.source === 'packages') return count(i.apt.length + i.pip.length, 'package');
  return i.dockerfile.split('\n').find((l) => l.trim().toUpperCase().startsWith('FROM')) ?? 'Dockerfile';
}

/** The runtime and the source, on two lines. */
function RuntimeCell({ type }: { type: CustomNodeType }) {
  const Icon = type.runtime === 'vm' ? MonitorIcon : BoxesIcon;
  return (
    <span className="sc-mn-runtime">
      <span className="sc-mn-runtime__kind">
        <Icon className="hs-icon" aria-hidden />
        {type.runtime === 'vm' ? 'VM' : 'Image'}
      </span>
      <span className="sc-mn-runtime__source" data-tip={sourceText(type)}>
        {sourceText(type)}
      </span>
    </span>
  );
}

/** One custom node type in the list: opens the editor; the menu duplicates, shows YAML, deletes. */
export function NodeTypeRow({ type: t, ...actions }: NodeTypeRowProps) {
  const broken = t.loadError !== undefined;
  // One without a revision has a name or a mode to put right on disk.
  const deletable = !broken || t.revision !== '';
  const icon = useNamedIcon(t.icon || (t.runtime === 'vm' ? 'Monitor' : 'Box'));
  const edits: MenuEntry[] = [
    {
      kind: 'item',
      label: 'Edit',
      icon: EditIcon,
      onSelect: () => {
        actions.onOpen(t.id);
      },
    },
    {
      kind: 'item',
      label: 'Duplicate',
      icon: DuplicateIcon,
      onSelect: () => {
        actions.onDuplicate(t.id);
      },
    },
    {
      kind: 'item',
      label: 'View YAML',
      icon: FileIcon,
      onSelect: () => {
        actions.onViewYaml(t.id);
      },
    },
    { kind: 'separator' },
  ];
  return (
    <ListRow
      title={t.name}
      href={`/my-nodes/${t.id}`}
      onOpen={() => {
        actions.onOpen(t.id);
      }}
      icon={icon}
      meta={<Identifier value={t.id} copy={false} />}
      description={broken ? `Cannot be used: ${t.loadError ?? ''}` : t.description || 'No description'}
      data={
        <span className="sc-mn-row-data">
          {!broken && <FunctionLabel category={t.category} />}
          {!broken && <RuntimeCell type={t} />}
        </span>
      }
      dataCompact={
        <span className="sc-mn-row-data sc-mn-row-data--compact">
          {!broken && <FunctionLabel category={t.category} />}
          {!broken && <span>{t.runtime === 'vm' ? 'VM' : 'Image'}</span>}
        </span>
      }
      actions={
        deletable && (
          <Menu
            label={`Actions for ${t.name}`}
            iconOnly
            variant="ghost"
            size="sm"
            entries={[
              ...(broken ? [] : edits),
              {
                kind: 'item',
                label: 'Delete',
                icon: TrashIcon,
                danger: true,
                onSelect: () => {
                  actions.onDelete(t.id);
                },
              },
            ]}
          />
        )
      }
    />
  );
}
