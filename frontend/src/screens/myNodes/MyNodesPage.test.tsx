import { create } from '@bufbuild/protobuf';
import { act, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { NodeTypeSchema } from '../../api/generated/heracles/v1/topology_pb';
import { SAMPLE_NODE_TYPES, sampleNodeTypeBackend } from '../../features/nodeTypes/sampleNodeTypes';
import { renderMyNodes } from './testing';

/** Opens a row's menu. */
async function openMenu(name: string) {
  const trigger = screen.getByRole('button', { name: `Actions for ${name}` });
  await userEvent.click(trigger);
  const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
  if (!menu) throw new Error('no menu');
  return menu;
}

/** Opens a row's menu and picks `item`. */
async function rowAction(name: string, item: string) {
  const menu = await openMenu(name);
  await userEvent.click(within(menu).getByRole('menuitem', { name: item, hidden: true }));
}

describe('MyNodesPage', { timeout: 20_000 }, () => {
  it('is the page h1 and lists every type as a link to its editor', () => {
    renderMyNodes('/my-nodes');
    expect(screen.getByRole('heading', { level: 1, name: 'My nodes' })).toBeTruthy();
    const list = screen.getByRole('list', { name: 'Node types' });
    expect(within(list).getAllByRole('link')).toHaveLength(SAMPLE_NODE_TYPES.length);
    expect(screen.getByText(/3 container images, 7 virtual machines/)).toBeTruthy();
  });

  it('opens a type in the editor', async () => {
    const { router } = renderMyNodes('/my-nodes');
    await userEvent.click(screen.getByRole('link', { name: 'VyOS router' }));
    expect(router.state.location.pathname).toBe('/my-nodes/vyos');
    expect(await screen.findByRole('heading', { level: 1, name: 'VyOS router' })).toBeTruthy();
  });

  it('filters by runtime, and says when nothing matches', async () => {
    renderMyNodes('/my-nodes');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Runtime' }), 'image');
    expect(within(screen.getByRole('list', { name: 'Node types' })).getAllByRole('link')).toHaveLength(3);
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'windows');
    expect(screen.getByText('No node types match these filters')).toBeTruthy();
    await userEvent.click(screen.getAllByRole('button', { name: 'Clear filters' }).at(-1) ?? document.body);
    expect(within(screen.getByRole('list', { name: 'Node types' })).getAllByRole('link')).toHaveLength(10);
  });

  it('filters the types without a category, under the name their rows and the editor give it', async () => {
    const [first] = SAMPLE_NODE_TYPES;
    if (!first) throw new Error('no sample');
    const own = { ...first, id: 'own', name: 'Own', category: '' };
    const { router } = renderMyNodes('/my-nodes', { types: [...SAMPLE_NODE_TYPES, own] });
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Function' }), 'Uncategorized');
    const list = screen.getByRole('list', { name: 'Node types' });
    expect(within(list).getAllByRole('link')).toEqual([within(list).getByRole('link', { name: 'Own' })]);
    expect(within(list).getAllByText('Uncategorized').length).toBeGreaterThan(0);
    expect(screen.getByRole('button', { name: /Uncategorized/ })).toBeTruthy();
    await router.navigate('/my-nodes/own');
    const field = await screen.findByRole<HTMLSelectElement>('combobox', { name: 'Function' });
    expect(field.selectedOptions[0]?.textContent).toBe('Uncategorized');
  });

  it('says why a type cannot be used, offering only to delete it', async () => {
    const [first] = SAMPLE_NODE_TYPES;
    if (!first) throw new Error('no sample');
    const broken = { ...first, id: 'old', name: 'old', loadError: 'unknown runtime "vmx"' };
    const misnamed = {
      ...broken,
      id: 'Old VM',
      name: 'Old VM',
      revision: '',
      loadError: 'invalid node type id',
    };
    const { router } = renderMyNodes('/my-nodes', { types: [...SAMPLE_NODE_TYPES, broken, misnamed] });
    expect(screen.getByText(/3 container images, 7 virtual machines/)).toBeTruthy();
    // Its file has a name the backend cannot delete either.
    expect(screen.queryByRole('button', { name: 'Actions for Old VM' })).toBeNull();
    expect(screen.getByText('Cannot be used: unknown runtime "vmx"')).toBeTruthy();
    const menu = await openMenu('old');
    expect(
      within(menu)
        .getAllByRole('menuitem', { hidden: true })
        .map((i) => i.textContent),
    ).toEqual(['Delete']);
    await router.navigate('/my-nodes/old');
    expect(await screen.findByText(/unknown runtime "vmx"/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Save/ })).toBeNull();
  });

  it('asks for the runtime first when creating', async () => {
    const { router } = renderMyNodes('/my-nodes');
    await userEvent.click(screen.getByRole('button', { name: 'New node type' }));
    await userEvent.click(screen.getByRole('menuitem', { name: /Virtual machine/, hidden: true }));
    expect(router.state.location.search).toBe('?runtime=vm');
    expect(await screen.findByRole('heading', { level: 1, name: 'New virtual machine' })).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Guest' })).toBeTruthy();
  });

  it('deletes a type after saying what it does to the nodes placed from it', async () => {
    const { store } = renderMyNodes('/my-nodes');
    await rowAction('VyOS router', 'Delete');
    const dialog = screen.getByRole('dialog', { name: 'Delete VyOS router?' });
    expect(within(dialog).getByText(/Scenarios keep the copy they carry/)).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete type' }));
    await screen.findAllByText('Deleted VyOS router.');
    expect(store.snapshot().types.some((t) => t.id === 'vyos')).toBe(false);
  });

  it('reads the library again when a delete is refused, so the next one is of the type as it is', async () => {
    const backend = sampleNodeTypeBackend();
    const vyos = SAMPLE_NODE_TYPES.find((t) => t.id === 'vyos');
    if (!vyos) throw new Error('no vyos sample');
    await backend.update({ ...vyos, description: 'Changed elsewhere.' });
    const { store } = renderMyNodes('/my-nodes', { backend });
    await rowAction('VyOS router', 'Delete');
    const dialog = within(screen.getByRole('dialog', { name: 'Delete VyOS router?' }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete type' }));
    expect(await dialog.findByText('The node type changed.')).toBeTruthy();
    expect(await screen.findByText('Changed elsewhere.')).toBeTruthy();
    await userEvent.click(dialog.getByRole('button', { name: 'Delete type' }));
    await screen.findAllByText('Deleted VyOS router.');
    expect(store.snapshot().types.some((t) => t.id === 'vyos')).toBe(false);
  });

  it('shows the file of a type as it is on disk, under its path', async () => {
    const backend = { ...sampleNodeTypeBackend(), file: vi.fn() };
    backend.file.mockResolvedValue({ yaml: '# by hand\nruntime: vm\n', path: '/srv/types/vyos.yaml' });
    renderMyNodes('/my-nodes', { backend });
    await rowAction('VyOS router', 'View YAML');
    const drawer = within(screen.getByRole('dialog', { name: 'vyos.yaml' }));
    expect(await drawer.findByText('/srv/types/vyos.yaml')).toBeTruthy();
    expect(document.querySelector('pre')?.textContent).toContain('# by hand');
    expect(backend.file).toHaveBeenCalledWith('vyos');
  });

  it('lists a type a scenario editor saved, without reading the library again', async () => {
    const load = vi.fn(sampleNodeTypeBackend().load);
    const { store } = renderMyNodes('/my-nodes', { backend: { ...sampleNodeTypeBackend(), load } });
    const node = {
      runtime: 'image',
      ui: { label: 'Field probe' },
      image: { source: { case: 'ref', value: 'p:1' } },
    };
    await act(() => store.adopt(create(NodeTypeSchema, { id: 'field_probe', node } as never)));
    expect(screen.getByRole('link', { name: 'Field probe' })).toBeTruthy();
    expect(load).not.toHaveBeenCalled();
  });

  it('duplicates a type under a free id and opens the copy', async () => {
    const { router } = renderMyNodes('/my-nodes');
    await rowAction('pfSense firewall', 'Duplicate');
    const dialog = screen.getByRole('dialog', { name: 'Duplicate pfSense firewall' });
    const id = within(dialog).getByRole('textbox', { name: 'Id' });
    await userEvent.clear(id);
    await userEvent.type(id, 'opnsense');
    await userEvent.tab();
    expect(within(dialog).getByText(/already exists/)).toBeTruthy();
    await userEvent.clear(id);
    await userEvent.type(id, 'pfsense_lab');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Duplicate type' }));
    await screen.findByRole('heading', { level: 1, name: 'pfSense firewall copy' }, { timeout: 10_000 });
    expect(router.state.location.pathname).toBe('/my-nodes/pfsense_lab');
  });

  it('explains the first use when the library is empty', () => {
    renderMyNodes('/my-nodes', { types: [] });
    expect(screen.getByText('No custom node types yet')).toBeTruthy();
    expect(screen.queryByRole('search')).toBeNull();
  });

  it('shows a failed load with its reason and Retry', async () => {
    const load = () => Promise.reject(new Error('Permission denied.'));
    renderMyNodes('/my-nodes', { backend: { ...sampleNodeTypeBackend(), load }, read: false });
    expect(await screen.findByText('Could not load your node types')).toBeTruthy();
    expect(screen.getByText(/Permission denied/)).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
  });
});
