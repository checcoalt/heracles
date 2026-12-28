import { useCallback, useMemo } from 'react';
import type { RunCalls } from '../../api/run';
import type { ShellConnector } from './terminal/types';
import { useParams } from 'react-router-dom';
import { ButtonLink, EmptyState, PageHeader, Skeleton } from '../../components';
import { ScenariosIcon } from '../../icons';
import { ScenarioEditorScreen, type ScenarioManageCalls } from './ScenarioEditorScreen';
import type { OpenScenario } from '../../api/topology';
import { LoadFailed } from '../../features/loading/LoadFailed';
import { useResource } from '../../hooks/useResource';

export interface ScenarioEditorPageProps {
  /** Opens a scenario for editing; undefined when no scenario has that id. */
  load: (id: string) => Promise<OpenScenario | undefined>;
  /** The run and node calls. */
  runCalls: RunCalls;
  /** Opens node shells of a scenario. */
  shells: (scenario: string) => ShellConnector;
  /** The scenario calls of the More menu: details, duplicate, export. */
  manage: ScenarioManageCalls;
}

/** Where a scenario row leads: the editor, or the way back to the list when it cannot open. */
export function ScenarioEditorPage(props: ScenarioEditorPageProps) {
  const { id = '' } = useParams();
  // Keyed by the scenario, so one never shows under the address of another while that loads.
  return <Opening key={id} {...props} id={id} />;
}

/** One scenario, loaded and opened; another one is a new instance. */
function Opening({ id, load, runCalls, shells, manage }: ScenarioEditorPageProps & { id: string }) {
  const read = useCallback(() => load(id), [load, id]);
  const shell = useMemo(() => shells(id), [shells, id]);
  const opened = useResource(read);
  const back = <ButtonLink label="Back to scenarios" to="/scenarios" />;
  if (opened.status === 'loading')
    return (
      <div className="hs-page" role="status" aria-busy="true" aria-label="Opening the scenario">
        <Skeleton width={0.3} />
        <Skeleton width={1} />
        <Skeleton width={0.8} />
      </div>
    );
  if (opened.status === 'failed')
    return (
      <div className="hs-page">
        <LoadFailed what="the scenario" reason={opened.failure} onRetry={opened.reload} action={back} />
      </div>
    );
  const data = opened.data;
  if (!data) {
    return (
      <div className="hs-page">
        <PageHeader title="Scenario not found" />
        <EmptyState icon={ScenariosIcon} title={`No scenario has the id ${id}`} actions={back}>
          It may have been deleted or renamed.
        </EmptyState>
      </div>
    );
  }
  return (
    <ScenarioEditorScreen
      key={data.session}
      opened={data}
      runCalls={runCalls}
      connectShell={shell}
      onReload={opened.reload}
      manage={manage}
    />
  );
}
