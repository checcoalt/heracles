import { useMemo, type ReactNode } from 'react';
import { dockerApi } from '../api/docker';
import { observedRunsApi } from '../api/observedRuns';
import { nodeTypesApi } from '../api/nodeTypes';
import { vmImagesApi } from '../api/vmImages';
import { VmImageChoices } from '../features/nodeTypes/vmImageChoices';
import { isLive, scenariosApi } from '../api/scenarios';
import { tutorialsApi } from '../api/tutorials';
import { useResource } from '../hooks/useResource';
import { DockerPage } from '../screens/docker/DockerPage';
import { ObservedRunsPage } from '../screens/observedRuns/ObservedRunsPage';
import { createNodeTypeStore, NodeTypeStoreContext } from '../screens/myNodes/store';
import { RunPage } from '../screens/observedRuns/RunPage';
import { TutorialChapterPage } from '../screens/tutorials/TutorialChapterPage';

/**
 * The scenarios by id, name and run state, for the pages that show a scenario's name next to
 * something else. Empty until the list answers, and when it does not: those pages then show ids.
 */
function useScenarioRefs(): readonly { id: string; name: string; running: boolean }[] {
  const { data } = useResource(scenariosApi.load);
  return useMemo(
    // "Running" here means its containers are alive: removing one of them would break the scenario.
    () => (data ?? []).map((s) => ({ id: s.id, name: s.name, running: isLive(s.phase) })),
    [data],
  );
}

/** The Docker page on the backend, with the scenarios its resources belong to. */
export function DockerRoute() {
  return <DockerPage {...dockerApi} scenarios={useScenarioRefs()} />;
}

/** The Observed runs list on the backend, with the names of the scenarios. */
export function ObservedRunsRoute() {
  return <ObservedRunsPage {...observedRunsApi} scenarios={useScenarioRefs()} />;
}

/** The page of one observed run on the backend. */
export function RunRoute() {
  return <RunPage {...observedRunsApi} scenarios={useScenarioRefs()} />;
}

/** The chapter page on the backend, with the ids already taken so Try it proposes a free one. */
export function TutorialChapterRoute() {
  const { data } = useResource(scenariosApi.load);
  const taken = useMemo(() => new Set((data ?? []).map((s) => s.id)), [data]);
  const { load: loadCatalog, ...calls } = tutorialsApi;
  return <TutorialChapterPage {...calls} loadCatalog={loadCatalog} taken={taken} />;
}

// One library for the list and the editor, read on first use and kept while the app is open.
const nodeTypeStore = createNodeTypeStore(nodeTypesApi);

/** The My nodes pages on the backend's library. */
export function NodeTypesRoute({ children }: { children: ReactNode }) {
  return (
    <NodeTypeStoreContext value={nodeTypeStore}>
      <VmLibrary>{children}</VmLibrary>
    </NodeTypeStoreContext>
  );
}

/** The VM images library for the disk, kernel and USB pickers below it, read when it opens. */
export function VmLibrary({ children }: { children: ReactNode }) {
  const { data } = useResource(vmImagesApi.load);
  const choices = useMemo(() => data?.images ?? [], [data]);
  return <VmImageChoices value={choices}>{children}</VmImageChoices>;
}
