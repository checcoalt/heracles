import { lineFromEvent, PHASES } from './run';
import { count } from '../format/plural';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { logText, type LogLine } from '../components';
import type {
  ScenarioDetails,
  ScenarioPhase,
  ScenarioRef,
  ScenarioSummary,
} from '../features/scenarios/types';
import type { Removal, Risk } from '../features/scenarios/dialogs/Confirm';
import { controlClient, managementClient, vcsClient } from './client';
import { collect, drain, saveBlob } from './download';
import { ApiError, call } from './errors';
import { importsApi } from './imports';
import type { Summary } from './generated/heracles/v1/control_pb';
import type { RemovalReport } from './generated/heracles/v1/vcs_pb';

/** What scenario `id` is called and how it is shown; one without a name shows its id. */
export function detailsFromWire(id: string, s: Omit<ScenarioDetails, 'id'>): ScenarioDetails {
  return {
    id,
    name: s.name || id,
    ...(s.description && { description: s.description }),
    ...(s.icon && { icon: s.icon }),
  };
}

/**
 * One scenario of the list as the pages read it. The wire names a node type by its id only, so the
 * id stands in for the label until the page joins it with the node type library. A scenario whose
 * sources carry no time shows the epoch, which sorts it last.
 */
export function summaryFromWire(s: Summary): ScenarioSummary {
  const github = s.githubRepository;
  return {
    ...detailsFromWire(s.id, s),
    nodeTypes: s.nodeTypes.map((t) => ({
      type: t.type,
      label: t.type,
      category: t.category,
      count: t.count,
    })),
    links: s.linkCount,
    revision: s.revision,
    phase: PHASES[s.phase],
    updatedAt: (s.updatedAt ? timestampDate(s.updatedAt) : new Date(0)).toISOString(),
    ...(github && { github: `${github.owner}/${github.name}` }),
    ...(s.failure && { failure: s.failure }),
    ...(s.loadError && { loadError: s.loadError }),
  };
}

/**
 * Whether a scenario in this phase has containers alive on the host. Paused ones are frozen, not
 * gone, and a scenario that is starting, pausing or stopping still holds its containers: only
 * stopped and failed have none.
 */
export function isLive(phase: ScenarioPhase): boolean {
  return phase !== 'stopped' && phase !== 'failed';
}

/** A removal report as the delete and replace dialogs read it. */
export function removalFromWire(r: RemovalReport): Removal {
  const risks: Risk[] = [];
  if (r.storageDamaged)
    risks.push({
      title: 'Damaged Git storage',
      detail: 'Its history cannot be read, so commits that exist only here may go with it.',
    });
  for (const b of r.branches)
    if (b.unpublished > 0)
      risks.push({
        title: 'Unpublished branch',
        detail: `${b.name} has ${count(b.unpublished, 'commit')} that ${b.unpublished === 1 ? 'is' : 'are'} not published.`,
      });
  if (r.uncommitted.length > 0)
    risks.push({
      title: 'Uncommitted changes',
      detail: `${count(r.uncommitted.length, 'file')} changed since the last commit.`,
    });
  return {
    risks,
    ...(r.remotePending && {
      refusal: 'A push or a pull request is being sent. Wait for it to end, then delete.',
    }),
    revision: r.revision,
  };
}

/** The calls of the Scenarios page, as its props name them. */
export const scenariosApi = {
  /** Lists every scenario with its state. */
  load: (): Promise<ScenarioSummary[]> =>
    call(async () => (await controlClient.list({})).summaries.map(summaryFromWire)),
  /** Creates an empty scenario. */
  create: (s: { id: string; name: string; description: string; icon: string }): Promise<void> =>
    call(async () => {
      await managementClient.createScenario({
        scenarioId: s.id,
        name: s.name,
        description: s.description,
        icon: s.icon,
      });
    }),
  /**
   * Saves the description and the icon, and resolves to the revision the write produced; the
   * backend keeps a scenario's name as created.
   */
  edit: (s: ScenarioRef, v: { description: string; icon: string }): Promise<string> =>
    call(
      async () =>
        (await managementClient.updateMetadata({ scenarioId: s.id, expectedRevision: s.revision, ...v }))
          .revision,
    ),
  /** Copies a scenario as it is, passwords included, under a new id and name. */
  duplicate: (id: string, copy: { id: string; name: string }): Promise<void> =>
    call(async () => {
      await managementClient.duplicateScenario({ scenarioId: id, ...copy });
    }),
  /** What a delete would lose, read before the user confirms it. */
  inspectRemoval: (id: string): Promise<Removal> =>
    call(async () => removalFromWire(await vcsClient.inspectRemoval({ scenarioId: id }))),
  /** Moves a scenario to the trash at the revision the user confirmed; one that changed since is refused. */
  remove: (id: string, revision: string): Promise<void> =>
    call(async () => {
      await managementClient.delete({ scenarioId: id, expectedRevision: revision });
    }),
  /** Downloads the scenario as <id>.tar.gz, with its secrets only when asked. */
  exportArchive: (id: string, includeSecrets: boolean): Promise<void> =>
    call(async () => {
      saveBlob(await collect(managementClient.export({ scenarioId: id, includeSecrets })), `${id}.tar.gz`);
    }),
  /**
   * Deploys a scenario and resolves when it is up, or when it was stopped meanwhile. A deploy that
   * is refused or fails rejects with the reason.
   */
  deploy: (s: ScenarioRef): Promise<void> =>
    call(() => drain(controlClient.deploy({ scenarioId: s.id, expectedRevision: s.revision }))),
  /**
   * Stops a scenario and removes its nodes; also cancels a deploy that is starting. Rejects when
   * something was left on the host.
   */
  stop: (id: string): Promise<void> => call(() => drain(controlClient.destroy({ scenarioId: id }))),
  /** The records of the last deploy; undefined before the first. */
  deployLog: (id: string): Promise<LogLine[] | undefined> =>
    call(async () => {
      const log: LogLine[] = [];
      for await (const e of controlClient.downloadDeployLog({ scenarioId: id })) log.push(lineFromEvent(e));
      return log;
    }).catch((e: unknown) => {
      if (e instanceof ApiError && e.failure === 'not-found') return undefined;
      throw e;
    }),
  /** Saves a deploy log as it reads on screen, as <id>-deploy.log. */
  saveDeployLog: (id: string, log: readonly LogLine[]): void => {
    saveBlob(new Blob([logText(log)], { type: 'text/plain' }), `${id}-deploy.log`);
  },
  /** Resumes a paused scenario. */
  resume: (id: string): Promise<void> =>
    call(async () => {
      await controlClient.resume({ scenarioId: id });
    }),
  /** The imports of the Import menu. */
  imports: importsApi,
};
