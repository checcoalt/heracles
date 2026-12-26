import {
  Button,
  CategoryMix,
  Identifier,
  ListRow,
  Menu,
  RelativeTime,
  StatusBadge,
  type CategoryCount,
  type MenuEntry,
} from '../../components';
import {
  CloseIcon,
  DeployIcon,
  DownloadIcon,
  DuplicateIcon,
  EditIcon,
  ExternalIcon,
  LogIcon,
  PlayIcon,
  RepositoryIcon,
  StopIcon,
  TrashIcon,
  useNamedIcon,
  type IconComponent,
} from '../../icons';
import type { NodeTypeCount, ScenarioActions, ScenarioSummary } from '../../features/scenarios/types';

export interface ScenarioRowProps extends ScenarioActions {
  scenario: ScenarioSummary;
}

/** The scenario's nodes summed by library category. */
export function categoryCounts(types: readonly NodeTypeCount[]): CategoryCount[] {
  const by = new Map<string, number>();
  for (const t of types) by.set(t.category, (by.get(t.category) ?? 0) + t.count);
  return [...by].map(([category, count]) => ({ category, count }));
}

const noop = () => undefined;

/** The one run action the phase allows: Deploy, Stop, Resume or Cancel; busy while stopping. */
function runAction(
  s: ScenarioSummary,
  a: ScenarioActions,
): { label: string; icon: IconComponent; busy?: boolean; run: () => void } {
  switch (s.phase) {
    case 'running':
      return {
        label: 'Stop',
        icon: StopIcon,
        run: () => {
          a.onStop(s.id);
        },
      };
    case 'starting':
      return {
        label: 'Cancel',
        icon: CloseIcon,
        run: () => {
          a.onCancel(s.id);
        },
      };
    // A transition in progress: the action it is doing, busy, until the phase settles.
    case 'stopping':
      return { label: 'Stop', icon: StopIcon, busy: true, run: noop };
    case 'paused':
      return {
        label: 'Resume',
        icon: PlayIcon,
        run: () => {
          a.onResume(s.id);
        },
      };
    case 'stopped':
    case 'failed':
      return {
        label: 'Deploy',
        icon: DeployIcon,
        run: () => {
          a.onDeploy(s.id);
        },
      };
  }
}

/** One scenario in the list: opens the editor, shows its nodes and state, runs it. */
export function ScenarioRow({ scenario: s, ...actions }: ScenarioRowProps) {
  // One that cannot be read can only be stopped, if it runs, and deleted.
  const broken = s.loadError !== undefined;
  const run = broken && (s.phase === 'stopped' || s.phase === 'failed') ? undefined : runAction(s, actions);
  const icon = useNamedIcon(s.icon);
  const nodes = s.nodeTypes.reduce((n, t) => n + t.count, 0);
  const mix = categoryCounts(s.nodeTypes);
  const edits: MenuEntry[] = [
    {
      kind: 'item',
      label: 'Edit details',
      icon: EditIcon,
      onSelect: () => {
        actions.onEdit(s.id);
      },
    },
    {
      kind: 'item',
      label: 'Duplicate',
      icon: DuplicateIcon,
      onSelect: () => {
        actions.onDuplicate(s.id);
      },
    },
    {
      kind: 'item',
      label: 'Export',
      icon: DownloadIcon,
      onSelect: () => {
        actions.onExport(s.id);
      },
    },
    ...(s.github
      ? [
          {
            kind: 'item',
            label: 'Open on GitHub',
            icon: ExternalIcon,
            href: `https://github.com/${s.github}`,
          } as const,
        ]
      : []),
    { kind: 'separator' },
  ];
  const entries: MenuEntry[] = [
    ...(!run || run.busy
      ? []
      : [
          { kind: 'item' as const, label: run.label, icon: run.icon, onSelect: run.run },
          ...(s.phase === 'paused'
            ? [
                {
                  kind: 'item' as const,
                  label: 'Stop',
                  icon: StopIcon,
                  onSelect: () => {
                    actions.onStop(s.id);
                  },
                },
              ]
            : []),
          { kind: 'separator' as const },
        ]),
    ...(broken ? [] : edits),
    {
      kind: 'item',
      label: 'Delete',
      icon: TrashIcon,
      danger: true,
      onSelect: () => {
        actions.onDelete(s.id);
      },
    },
  ];

  const detail = broken
    ? `Cannot be read: ${s.loadError ?? ''}`
    : s.phase === 'failed' && s.failure
      ? s.failure
      : undefined;
  const showLog =
    !broken && s.phase === 'failed' && s.failure ? (
      <Button
        label="Show log"
        icon={LogIcon}
        variant="ghost"
        size="sm"
        onClick={() => {
          actions.onShowLog(s.id);
        }}
      />
    ) : undefined;

  return (
    <ListRow
      title={s.name}
      href={`/scenarios/${s.id}`}
      onOpen={() => {
        actions.onOpen(s.id);
      }}
      icon={icon}
      meta={
        <>
          <Identifier value={s.id} copy={false} />
          {s.github && (
            <span data-tip={`Linked to GitHub: ${s.github}`}>
              <RepositoryIcon className="hs-icon" aria-hidden />
              <span className="hs-visually-hidden">Linked to GitHub: {s.github}</span>
            </span>
          )}
          <span className="hs-visually-hidden">
            {nodes} {nodes === 1 ? 'node' : 'nodes'}, {s.links} {s.links === 1 ? 'link' : 'links'}
          </span>
        </>
      }
      description={s.description ?? 'No description'}
      detail={detail}
      detailAction={showLog}
      detailTone={broken || s.phase === 'failed' ? 'danger' : 'neutral'}
      data={<CategoryMix counts={mix} />}
      dataCompact={<CategoryMix counts={mix} compact maxLines={1} />}
      status={<StatusBadge status={s.phase} collapsible />}
      time={<RelativeTime value={s.updatedAt} label="Updated" />}
      actions={
        <>
          {run && (
            <Button
              label={run.label}
              icon={run.icon}
              busy={run.busy ?? false}
              size="sm"
              aria-label={`${run.label} ${s.name}`}
              onClick={run.run}
            />
          )}
          <Menu label={`Actions for ${s.name}`} iconOnly variant="ghost" size="sm" entries={entries} />
        </>
      }
    />
  );
}
