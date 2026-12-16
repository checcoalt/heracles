import { render } from '@testing-library/react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { ToastProvider } from '../../components';
import { MyNodesPage, type MyNodesPageProps } from './MyNodesPage';
import { NodeTypeEditorPage, type NodeTypeEditorPageProps } from './NodeTypeEditorPage';
import { SAMPLE_NODE_TYPES } from '../../features/nodeTypes/sampleNodeTypes';
import { createNodeTypeStore, NodeTypeStoreContext } from './store';
import type { CustomNodeType } from '../../features/nodeTypes/types';
import { sampleNodeTypeBackend } from '../../features/nodeTypes/sampleNodeTypes';
import { VmImageChoices } from '../../features/nodeTypes/vmImageChoices';
import { SAMPLE_VM_CHOICES } from '../../features/nodeTypes/sampleNodeTypes';

/** Both My nodes routes on a fresh store, starting at `at`. */
export function renderMyNodes(
  at: string,
  {
    types = SAMPLE_NODE_TYPES,
    list = {},
    editor = {},
  }: {
    types?: readonly CustomNodeType[];
    list?: MyNodesPageProps;
    editor?: NodeTypeEditorPageProps;
  } = {},
) {
  const store = createNodeTypeStore(sampleNodeTypeBackend(types), types);
  const router = createMemoryRouter(
    [
      { path: '/my-nodes', element: <MyNodesPage {...list} /> },
      { path: '/my-nodes/:id', element: <NodeTypeEditorPage {...editor} /> },
    ],
    { initialEntries: [at] },
  );
  render(
    <NodeTypeStoreContext value={store}>
      <VmImageChoices value={SAMPLE_VM_CHOICES}>
        <ToastProvider>
          <RouterProvider router={router} />
        </ToastProvider>
      </VmImageChoices>
    </NodeTypeStoreContext>,
  );
  return { router, store };
}
