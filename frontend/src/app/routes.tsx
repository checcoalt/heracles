import { createBrowserRouter, Navigate, type RouteObject } from 'react-router-dom';
import { diagnosticsApi } from '../api/diagnostics';
import { scenariosApi } from '../api/scenarios';
import { settingsApi } from '../api/settings';
import { tutorialsApi } from '../api/tutorials';
import { vmImagesApi } from '../api/vmImages';
import { DiagnosticsPage } from '../screens/diagnostics/DiagnosticsPage';
import { DISPLAY_ROUTE } from '../features/display/displayPath';
import { VmImageChoices } from '../features/nodeTypes/vmImageChoices';
import { MyNodesPage } from '../screens/myNodes/MyNodesPage';
import { NodeTypeEditorPage } from '../screens/myNodes/NodeTypeEditorPage';
import { ErrorPage } from '../screens/ErrorPage';
import { NotFoundPage } from '../screens/NotFoundPage';
import { ScenariosPage } from '../screens/scenarios/ScenariosPage';
import { SettingsPage } from '../screens/settings/SettingsPage';
import { TutorialsPage } from '../screens/tutorials/TutorialsPage';
import { VMImagesPage } from '../screens/vmImages/VMImagesPage';
import { AppShell } from './AppShell/AppShell';
import {
  DockerRoute,
  imageUploads,
  nodeTypeStore,
  NodeTypesRoute,
  ObservedRunsRoute,
  RunRoute,
  TutorialChapterRoute,
} from './wired';

/**
 * The pages of the app. The editor and the guide load on first visit, so the other pages do not pay
 * for the terminal and the guide's text.
 */
export const pages: RouteObject[] = [
  { index: true, element: <Navigate to="/scenarios" replace /> },
  { path: 'scenarios', element: <ScenariosPage {...scenariosApi} /> },
  {
    path: 'scenarios/:id',
    lazy: async () => {
      // The editor and its calls are one chunk, loaded when a scenario is first opened.
      const [{ ScenarioEditorPage }, { editorApi }, { runApi }, { shellConnector }] = await Promise.all([
        import('../screens/scenarioEditor/ScenarioEditorPage'),
        import('../api/topology'),
        import('../api/run'),
        import('../api/shell'),
      ]);
      const load = (id: string) => editorApi.load(id, nodeTypeStore.adopt);
      return {
        Component: function ScenarioEditorRoute() {
          return (
            <VmImageChoices value={vmImagesApi.choices}>
              <ScenarioEditorPage
                load={load}
                runCalls={runApi}
                shells={shellConnector}
                manage={scenariosApi}
              />
            </VmImageChoices>
          );
        },
      };
    },
  },
  { path: 'tutorials', element: <TutorialsPage load={tutorialsApi.load} /> },
  { path: 'tutorials/:slug', element: <TutorialChapterRoute /> },
  { path: 'observed-runs', element: <ObservedRunsRoute /> },
  { path: 'observed-runs/:scenario/:run', element: <RunRoute /> },
  {
    path: 'my-nodes',
    element: (
      <NodeTypesRoute>
        <MyNodesPage />
      </NodeTypesRoute>
    ),
  },
  {
    path: 'my-nodes/:id',
    element: (
      <NodeTypesRoute>
        <NodeTypeEditorPage />
      </NodeTypesRoute>
    ),
  },
  { path: 'docker', element: <DockerRoute /> },
  { path: 'vm-images', element: <VMImagesPage {...vmImagesApi} uploads={imageUploads} /> },
  { path: 'diagnostics', element: <DiagnosticsPage {...diagnosticsApi} /> },
  { path: 'settings/:group?', element: <SettingsPage {...settingsApi} /> },
  {
    path: 'docs/*',
    lazy: async () => ({ Component: (await import('../screens/docs/DocsRoute')).DocsRoute }),
  },
  { path: '*', element: <NotFoundPage /> },
];

// A page that fails keeps the navigation: its error shows inside the shell. The outer error
// element is the last resort, for a failure of the shell itself.
export const router = createBrowserRouter([
  {
    // A vm's screen fills a browser tab of its own, without the shell; noVNC loads with it.
    path: DISPLAY_ROUTE,
    errorElement: <ErrorPage />,
    hydrateFallbackElement: <p className="hs-visually-hidden">Loading the display</p>,
    lazy: async () => {
      const [{ DisplayPage }, { openDisplay }] = await Promise.all([
        import('../screens/display/DisplayPage'),
        import('../api/display'),
      ]);
      return {
        Component: function DisplayRoute() {
          return <DisplayPage connect={openDisplay} />;
        },
      };
    },
  },
  {
    path: '/',
    element: <AppShell />,
    errorElement: <ErrorPage />,
    hydrateFallbackElement: <p className="hs-visually-hidden">Loading Heracles</p>,
    children: [{ errorElement: <ErrorPage />, children: pages }],
  },
]);
