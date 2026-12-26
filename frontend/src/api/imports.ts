import { timestampDate } from '@bufbuild/protobuf/wkt';
import type { ImportCalls, Replacement } from '../features/scenarios/dialogs/repositories';
import { managementClient, vcsClient } from './client';
import { call } from './errors';
import { withSession } from './github';
import { beginUpload } from './upload';
import { repositoryBrowse } from './vcs';

/** The confirmation of an occupied id, as the wire names it; none means never overwrite. */
function replacement(r: Replacement | undefined) {
  return r && { replacement: { expectedRevision: r.revision } };
}

/** The calls of the Scenarios page's import dialogs. */
export const importsApi: ImportCalls = {
  importArchive: async (file, id, progress, signal) => {
    const send = await beginUpload({ case: 'scenarioImport', value: { scenarioId: id } }, file);
    return send(progress, signal);
  },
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
  trash: () =>
    call(async () =>
      (await managementClient.listTrash({})).scenarios.map((t) => ({
        name: t.name,
        scenario: t.scenarioId,
        deletedAt: t.deletedAt ? timestampDate(t.deletedAt) : new Date(0),
      })),
    ),
  restore: (name, id) =>
    call(async () => {
      await managementClient.restoreFromTrash({ name, scenarioId: id });
    }),
  purge: (name) =>
    call(async () => {
      await managementClient.purgeFromTrash({ name });
    }),
  browse: repositoryBrowse(),
};
