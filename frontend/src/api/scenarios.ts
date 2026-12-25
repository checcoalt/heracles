import { phaseFromWire } from './run';
import { count } from '../format/plural';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import type { DeployLog, ScenarioDetails, ScenarioRef, ScenarioSummary } from '../features/scenarios/types';
import type { Removal, Risk } from '../features/scenarios/dialogs/Confirm';
import { controlClient, editingClient, managementClient, vcsClient } from './client';
import { isClean, workFromWire } from './editing';
import { collect, saveBlob } from './download';
import { parseDeployLog, readDeployLog } from './deployLog';
import { call } from './errors';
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
    // A phase this client does not know is shown as stopped: it offers Deploy, which the backend refuses if wrong.
    phase: phaseFromWire(s.phase),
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
export function isLive(phase: string): boolean {
  return phase !== 'stopped' && phase !== 'failed';
}

/** A removal report as the delete dialog reads it. */
export function removalFromWire(r: RemovalReport): Removal {
  const risks: Risk[] = [];
  for (const b of r.branches)
    if (b.unpublished > 0)
      risks.push({
        title: 'Unpublished branch',
        detail: `${b.name} has ${b.capped ? 'at least ' : ''}${count(b.unpublished, 'commit')} that ${b.unpublished === 1 ? 'is' : 'are'} not published.`,
      });
  if (r.uncommitted.length > 0)
    risks.push({
      title: 'Uncommitted changes',
      detail: `${count(r.uncommitted.length, 'file')} changed since the last commit.`,
    });
  const others = r.editingSessions.filter((e) => !e.requester);
  const live = others.filter((e) => e.reachable).length;
  const gone = others.length - live;
  const unsaved = others.some((e) => !e.reachable && !isClean(workFromWire(e.work)));
  const refusal =
    live > 0
      ? `${count(live, 'editing session')} on another device or tab ${live === 1 ? 'is' : 'are'} open on it. Close ${live === 1 ? 'it' : 'them'}, then delete.`
      : gone > 0
        ? `${count(gone, 'editing session')} on another device or tab ${gone === 1 ? 'no longer answers' : 'no longer answer'}.${unsaved ? ' Releasing gives up the changes not saved there.' : ''} Release, then delete.`
        : r.remotePending
          ? 'A push or a pull request is being sent. Wait for it to end, then delete.'
          : undefined;
  const release = live === 0 ? others.map((e) => ({ session: e.sessionId, generation: e.generation })) : [];
  return {
    risks,
    ...(refusal && { refusal }),
    ...(release.length > 0 && { release }),
    token: r.token,
    revision: r.revision,
  };
}

/** Reads a server stream to its end; the stream's own error rejects. */
async function drain(stream: AsyncIterable<unknown>): Promise<void> {
  const events = stream[Symbol.asyncIterator]();
  let step = await events.next();
  while (!step.done) step = await events.next();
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
  /** Copies a scenario's sources under a new id and name. */
  duplicate: (s: ScenarioRef, copy: { id: string; name: string }): Promise<void> =>
    call(async () => {
      await managementClient.duplicateScenario({ scenarioId: s.id, expectedRevision: s.revision, ...copy });
    }),
  /** What a delete would lose, read before the user confirms it. */
  inspectRemoval: (id: string): Promise<Removal> =>
    call(async () => removalFromWire(await vcsClient.inspectRemoval({ scenarioId: id }))),
  /** Releases the unreachable editing sessions a removal report named, at the generations it saw. */
  releaseSessions: (id: string, sessions: NonNullable<Removal['release']>): Promise<void> =>
    call(async () => {
      for (const s of sessions)
        await editingClient.releaseEditingSession({
          scenarioId: id,
          sessionId: s.session,
          generation: s.generation,
        });
    }),
  /** Deletes a scenario in the state the user confirmed; a state that changed since is refused. */
  remove: (id: string, confirmed: Pick<Removal, 'token' | 'revision'>): Promise<void> =>
    call(async () => {
      await managementClient.delete({
        scenarioId: id,
        expectedRevision: confirmed.revision,
        removalToken: confirmed.token,
      });
    }),
  /** Downloads the scenario as <id>.tar.gz, with its secrets only when asked. */
  exportArchive: (id: string, includeSecrets: boolean): Promise<void> =>
    call(async () => {
      saveBlob(await collect(managementClient.export({ scenarioId: id, includeSecrets })), `${id}.tar.gz`);
    }),
  /**
   * Deploys a scenario and resolves when its start is over. A failed start is not a rejection:
   * the list shows it as failed, with the reason. Only a backend or Docker that cannot be reached
   * rejects.
   */
  deploy: (s: ScenarioRef): Promise<void> =>
    call(() => drain(controlClient.deploy({ scenarioId: s.id, expectedRevision: s.revision }))),
  /** Stops a scenario and removes its nodes; also cancels a deploy that is starting. */
  stop: (id: string): Promise<void> => call(() => drain(controlClient.destroy({ scenarioId: id }))),
  /** The log of the latest build or deploy, read and parsed; undefined before the first. */
  deployLog: async (id: string): Promise<DeployLog | undefined> => {
    const text = await readDeployLog(id);
    return text === undefined ? undefined : { text, lines: parseDeployLog(text) };
  },
  /** Saves a deploy log as the backend wrote it, as <id>-deploy.log. */
  saveDeployLog: (id: string, log: DeployLog): void => {
    saveBlob(new Blob([log.text], { type: 'text/plain' }), `${id}-deploy.log`);
  },
  /** Resumes a paused scenario. */
  resume: (id: string): Promise<void> =>
    call(async () => {
      await controlClient.resume({ scenarioId: id });
    }),
  /** The imports of the Import menu. */
  imports: importsApi,
};
