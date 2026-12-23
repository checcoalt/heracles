import { render } from '@testing-library/react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { ToastProvider } from '../../components';
import { MyNodesPage } from './MyNodesPage';
import { NodeTypeEditorPage } from './NodeTypeEditorPage';
import { SAMPLE_NODE_TYPES } from '../../features/nodeTypes/sampleNodeTypes';
import { createNodeTypeStore, NodeTypeStoreContext, type NodeTypeBackend } from './store';
import type { CustomNodeType } from '../../features/nodeTypes/types';
import { sampleLibrary, sampleNodeTypeBackend } from '../../features/nodeTypes/sampleNodeTypes';
import { VmImageChoices } from '../../features/nodeTypes/vmImageChoices';
import { SAMPLE_VM_CHOICES } from '../../features/nodeTypes/sampleNodeTypes';

/** Both My nodes routes on a fresh store, starting at `at`. */
export function renderMyNodes(
  at: string,
  {
    types = SAMPLE_NODE_TYPES,
    backend = sampleNodeTypeBackend(types),
    read = true,
  }: {
    types?: readonly CustomNodeType[];
    backend?: NodeTypeBackend;
    /** The library is read already; false reads it from the backend. */
    read?: boolean;
  } = {},
) {
  const store = createNodeTypeStore(backend, read ? sampleLibrary(types) : undefined);
  const router = createMemoryRouter(
    [
      { path: '/my-nodes', element: <MyNodesPage /> },
      { path: '/my-nodes/:id', element: <NodeTypeEditorPage /> },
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
