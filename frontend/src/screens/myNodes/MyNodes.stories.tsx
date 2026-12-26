import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { MyNodesPage } from './MyNodesPage';
import { NodeTypeEditorPage } from './NodeTypeEditorPage';
import { EMPTY_IMAGE } from '../../features/nodeTypes/defaults';
import { SAMPLE_NODE_TYPES, SAMPLE_PACKAGES_TYPE } from '../../features/nodeTypes/sampleNodeTypes';
import { createNodeTypeStore, NodeTypeStoreContext, type NodeTypeBackend } from './store';
import type { CustomNodeType } from '../../features/nodeTypes/types';
import { sampleLibrary, sampleNodeTypeBackend } from '../../features/nodeTypes/sampleNodeTypes';
import { VmImageChoices } from '../../features/nodeTypes/vmImageChoices';
import { sampleVmChoices } from '../../features/nodeTypes/sampleNodeTypes';

interface PageArgs {
  /** Where the story starts: the list, a type, or a new type. */
  at: string;
  types: readonly CustomNodeType[];
  /** How the backend reads the library; without it, it is read already. */
  load?: NodeTypeBackend['load'];
  /** Someone else saved the types after the page read them. */
  changed?: boolean;
}

/** Both My nodes routes on their own store, as the app mounts them. */
function MyNodes({ at, types, load, changed = false }: PageArgs) {
  const backend = sampleNodeTypeBackend(changed ? types.map((t) => ({ ...t, revision: '9' })) : types);
  const store = load
    ? createNodeTypeStore({ ...backend, load })
    : createNodeTypeStore(backend, sampleLibrary(types));
  const router = createMemoryRouter(
    [
      { path: '/my-nodes', element: <MyNodesPage /> },
      { path: '/my-nodes/:id', element: <NodeTypeEditorPage /> },
    ],
    { initialEntries: [at] },
  );
  return (
    <NodeTypeStoreContext value={store}>
      <VmImageChoices value={sampleVmChoices}>
        <RouterProvider router={router} />
      </VmImageChoices>
    </NodeTypeStoreContext>
  );
}

/** A type with a long name, id and image, and no description. */
const LONG: CustomNodeType = {
  id: 'schneider_modicon_m580_redundant_controller_with_ethernet_ip_gateway',
  name: 'Schneider Modicon M580 redundant controller with an EtherNet/IP gateway and a web HMI',
  description: '',
  icon: '',
  category: 'mystery',
  runtime: 'image',
  url: '',
  resolver: '',
  image: {
    ...EMPTY_IMAGE,
    ref: 'registry.internal.example.org/plant/controllers/modicon-m580-redundant:2026.12.1-rc3',
    // A stored name the capability list no longer has: still listed, and can be removed.
    capAdd: ['NET_RAW', 'LEGACY_VENDOR_CAP'],
    binds: [
      '/srv/heracles/shared/datasets/water-treatment/2026-12/raw:/data/raw',
      'files/plc.conf:/etc/plc.conf:copy',
    ],
    env: ['TZ=UTC', 'MODBUS_UNIT_IDS=1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20', 'LOG_LEVEL=debug'],
  },
  revision: '1',
};

const meta = {
  title: 'Screens/My nodes',
  component: MyNodes,
  parameters: { layout: 'fullscreen' },
  args: { at: '/my-nodes', types: SAMPLE_NODE_TYPES },
} satisfies Meta<typeof MyNodes>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The library: three container images and seven virtual machines. */
export const List: Story = {};
/** A long name, id and image; no description; an unknown function drawn as custom. */
export const ListLongAndMissing: Story = { args: { types: [...SAMPLE_NODE_TYPES, LONG] } };
/** Filters that match nothing. */
export const ListNoResults: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.type(within(canvasElement).getByRole('searchbox', { name: 'Search' }), 'modbus');
  },
};
/** First use: what a custom type is, and New node type. */
export const ListEmpty: Story = { args: { types: [] } };
/** Rows appear after about a second; nothing shows before that. */
export const ListLoading: Story = { args: { load: () => new Promise<never>(() => undefined) } };
export const ListLoadFailed: Story = {
  args: {
    load: () => Promise.reject(new Error('Permission denied reading ~/.heracles/nodes/custom.')),
  },
};

/** A Dockerfile image. */
export const EditImage: Story = { args: { at: '/my-nodes/weak-ssh-host' } };
export const EditRegistryImage: Story = { args: { at: '/my-nodes/dvwa' } };
export const EditLongName: Story = {
  args: { at: `/my-nodes/${LONG.id}`, types: [...SAMPLE_NODE_TYPES, LONG] },
};
/** Save with two errors: the summary above the tabs, the count on Network. */
export const SaveWithErrors: Story = {
  args: { at: '/my-nodes/dvwa' },
  play: async ({ canvasElement }) => {
    const c = within(canvasElement);
    await userEvent.clear(await c.findByRole('textbox', { name: 'Name' }));
    await userEvent.click(c.getByRole('tab', { name: 'Network' }));
    await userEvent.type(c.getByRole('textbox', { name: 'Protocol, row 1' }), 'x');
    await userEvent.click(c.getByRole('button', { name: 'Save' }));
  },
};
/** A type whose icon is a technology logo (si:debian), shown in the picker. */
export const EditWithLogo: Story = { args: { at: '/my-nodes/engineering-workstation' } };
/** The Security tab: the capability list, NET_BIND_SERVICE chosen. */
export const SecurityCapabilities: Story = { args: { at: '/my-nodes/weak-ssh-host?tab=security' } };
/** A stored capability the list no longer has is still chosen and listed. */
export const SecurityUnknownCapability: Story = {
  args: { at: `/my-nodes/${LONG.id}?tab=security`, types: [...SAMPLE_NODE_TYPES, LONG] },
};
/** Ports as Host, Container and Protocol columns. */
export const NetworkPorts: Story = { args: { at: '/my-nodes/dvwa?tab=network' } };
/** A host folder and a scenario file, each with the access its source allows. */
export const StorageFiles: Story = {
  args: { at: `/my-nodes/${LONG.id}?tab=storage`, types: [...SAMPLE_NODE_TYPES, LONG] },
};
export const ExecutionEnvironment: Story = {
  args: { at: `/my-nodes/${LONG.id}?tab=execution`, types: [...SAMPLE_NODE_TYPES, LONG] },
};
/** Launch traits of a disk boot: SATA controller and a graphical display (Windows). */
export const VmGuestDisk: Story = { args: { at: '/my-nodes/windows?tab=guest' } };
/** Launch traits of a kernel boot: kernel file and arguments, emulated i386, no disk controller. */
export const VmGuestKernel: Story = { args: { at: '/my-nodes/rtems?tab=guest' } };
export const EditVm: Story = { args: { at: '/my-nodes/windows' } };
/** The runtime came from the New node type menu. */
export const NewContainerImage: Story = { args: { at: '/my-nodes/new?runtime=image' } };
export const NewVirtualMachine: Story = { args: { at: '/my-nodes/new?runtime=vm' } };
/** Opened from VM images: the disk is chosen already. */
export const NewVmFromDisk: Story = { args: { at: '/my-nodes/new?vm=win10-hmi.qcow2' } };
/** Change something and save: the save is refused as stale, with Reload and Overwrite. */
export const SaveConflict: Story = { args: { at: '/my-nodes/dvwa', changed: true } };
/** An image built from apt and pip packages. */
export const PackageList: Story = {
  args: { at: '/my-nodes/snort_sensor?tab=image', types: [...SAMPLE_NODE_TYPES, SAMPLE_PACKAGES_TYPE] },
};
export const NotFound: Story = { args: { at: '/my-nodes/plc_old' } };
export const BuiltIn: Story = { args: { at: '/my-nodes/kali' } };
