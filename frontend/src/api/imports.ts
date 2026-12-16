import { timestampDate } from '@bufbuild/protobuf/wkt';
import type { ImportCalls, RecoveryArchive, Replacement } from '../features/scenarios/dialogs/repositories';
import { vcsClient } from './client';
import { call } from './errors';
import { withSession } from './github';
import type { Recovery } from './generated/heracles/v1/vcs_pb';
import { uploadFile } from './upload';
import { repositoryBrowse } from './vcs';

/** A recovery archive as the restore dialog lists it. */
export function recoveryFromWire(r: Recovery): RecoveryArchive {
  return {
    name: r.name,
    scenario: r.scenario || r.name,
    reason: r.reason,
    createdAt: r.createdAt ? timestampDate(r.createdAt) : new Date(0),
    sizeBytes: Number(r.size),
    branches: r.branches.length,
    damaged: r.damaged,
  };
}

/** The confirmation of an occupied id, as the wire names it; none means never overwrite. */
function replacement(r: Replacement | undefined) {
  return r && { replacement: { expectedRevision: r.revision, removalToken: r.token, editingSession: '' } };
}

/** The calls of the Scenarios page's import dialogs. */
export const importsApi: ImportCalls = {
  importArchive: (file, id, progress, signal) =>
    uploadFile({ case: 'scenarioImport', value: { scenarioId: id } }, file, progress, signal),
  importLocal: (from, id, replace) =>
    call(async () => {
      await vcsClient.importScenario({
        repositoryPath: from.path,
        branch: from.branch,
        scenarioPath: from.scenarioPath,
        scenarioId: id,
        ...replacement(replace),
      });
    }),
  importGitHub: (from, id, replace) =>
    call(() =>
      withSession(async (headers) => {
        await vcsClient.importRemoteScenario(
          {
            owner: from.owner,
            name: from.name,
            branch: from.branch,
            scenarioPath: from.scenarioPath,
            scenarioId: id,
            ...replacement(replace),
          },
          { headers },
        );
      }),
    ),
  recoveries: () =>
    call(async () => {
      const r = await vcsClient.listRecoveries({});
      return { configured: r.configured, archives: r.recoveries.map(recoveryFromWire) };
    }),
  restore: (name, id) =>
    call(async () => {
      await vcsClient.restoreRecovery({ name, scenarioId: id });
    }),
  browse: repositoryBrowse(),
};
