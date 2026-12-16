import { useCallback, useMemo } from 'react';
import type { EditingCalls } from '../../api/editing';
import type { RunCalls } from '../../api/run';
import type { ShellConnector } from './terminal/types';
import { useNavigate, useParams } from 'react-router-dom';
import { Button, EmptyState, PageHeader, Skeleton } from '../../components';
import { ScenariosIcon } from '../../icons';
import { ScenarioEditorScreen, type ScenarioManageCalls } from './ScenarioEditorScreen';
import type { EditorLoad } from '../../api/topology';
import { LoadFailed } from '../../features/loading/LoadFailed';
import { useResource } from '../../hooks/useResource';

export interface ScenarioEditorPageProps {
  /** Opens a scenario for editing; undefined when no scenario has that id. */
  load: (id: string) => Promise<EditorLoad | undefined>;
  /** The run and node calls. */
  runCalls: RunCalls;
  /** Opens node shells of a scenario. */
  shells: (scenario: string) => ShellConnector;
  /** The editing-session calls. */
  editing: EditingCalls;
  /** The scenario calls of the More menu: details, duplicate, export. */
  manage: ScenarioManageCalls;
}

/** Where a scenario row leads: the editor, or a way back when no scenario has that id. */
export function ScenarioEditorPage({ load, runCalls, shells, editing, manage }: ScenarioEditorPageProps) {
  const { id = '' } = useParams();
  const navigate = useNavigate();
  const read = useCallback(() => load(id), [load, id]);
  const shell = useMemo(() => shells(id), [shells, id]);
  const opened = useResource(read);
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
        <LoadFailed what="the scenario" reason={opened.failure} onRetry={opened.reload} />
      </div>
    );
  const data = opened.data;
  if (!data) {
    return (
      <div className="hs-page">
        <PageHeader title="Scenario not found" />
        <EmptyState
          icon={ScenariosIcon}
          title={`No scenario has the id ${id}`}
          actions={
            <Button
              label="Back to scenarios"
              onClick={() => {
                void navigate('/scenarios');
              }}
            />
          }
        >
          It may have been deleted or renamed.
        </EmptyState>
      </div>
    );
  }
  return (
    <ScenarioEditorScreen
      key={data.session}
      scenario={data.scenario}
      opened={data}
      runCalls={runCalls}
      connectShell={shell}
      onReload={opened.reload}
      editing={editing}
      manage={manage}
    />
  );
}
