import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import {
  SAMPLE_NODE_TYPES,
  SAMPLE_PACKAGES_TYPE,
  sampleNodeTypeBackend,
} from '../../features/nodeTypes/sampleNodeTypes';
import { renderMyNodes } from './testing';

/** Waits for the focus moves the editor schedules. */
const frame = () =>
  new Promise((r) => {
    requestAnimationFrame(r);
  });

/** A backend where someone else saved dvwa after the page read it. */
async function changedElsewhere() {
  const backend = sampleNodeTypeBackend();
  const dvwa = SAMPLE_NODE_TYPES.find((t) => t.id === 'dvwa');
  if (!dvwa) throw new Error('no dvwa sample');
  await backend.update({ ...dvwa, name: 'Theirs' });
  return backend;
}

describe('NodeTypeEditorPage', { timeout: 20_000 }, () => {
  it('shows the type in tabs, with a breadcrumb back to the list', () => {
    renderMyNodes('/my-nodes/weak-ssh-host');
    expect(screen.getByRole('heading', { level: 1, name: 'Weak-Credential SSH Host' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'My nodes' })).toBeTruthy();
    const tabs = screen.getAllByRole('tab').map((t) => t.textContent);
    expect(tabs).toEqual(['General', 'Image', 'Network', 'Storage', 'Resources', 'Security', 'Execution']);
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Id' }).readOnly).toBe(true);
  });

  it('shows a category that is not one of the library as the file has it', () => {
    const [first] = SAMPLE_NODE_TYPES;
    if (!first) throw new Error('no sample');
    renderMyNodes('/my-nodes/odd', { types: [{ ...first, id: 'odd', category: 'mystery' }] });
    const field = screen.getByRole<HTMLSelectElement>('combobox', { name: 'Function' });
    expect(field.value).toBe('mystery');
    expect(field.selectedOptions[0]?.textContent).toBe('Mystery');
  });

  it('sets the environment of a type built from a Dockerfile, as of any other', async () => {
    const { store } = renderMyNodes('/my-nodes/weak-ssh-host?tab=execution');
    await userEvent.click(screen.getByRole('button', { name: /Add variable/ }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Name, row 1' }), 'MODE');
    await userEvent.type(screen.getByRole('textbox', { name: 'Value, row 1' }), 'test');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findAllByText(/Saved Weak-Credential SSH Host/);
    expect(store.snapshot().types.find((t) => t.id === 'weak-ssh-host')?.image.env).toEqual(['MODE=test']);
  });

  it.each([
    ['image', 1],
    ['network', 0],
    ['proxy', 0],
    ['dns', 0],
  ])('offers a type of runtime %s %i commands', (wireRuntime, commands) => {
    const [first] = SAMPLE_NODE_TYPES.filter((t) => t.runtime === 'image');
    if (!first?.image) throw new Error('no sample');
    const type = { ...first, image: { ...first.image, wireRuntime } };
    renderMyNodes(`/my-nodes/${type.id}?tab=execution`, { types: [type] });
    expect(screen.getByRole('button', { name: 'Add variable' })).toBeTruthy();
    expect(screen.queryAllByRole('button', { name: 'Add argument' })).toHaveLength(commands);
  });

  it('picks capabilities from a searchable list and saves them as cap_add', async () => {
    const { store } = renderMyNodes('/my-nodes/weak-ssh-host?tab=security');
    const box = screen.getByRole('combobox', { name: 'Added capabilities' });
    expect(screen.getByText(/turn on the ones it needs\. 1 on\./)).toBeTruthy();
    await userEvent.type(box, 'net_raw');
    await userEvent.keyboard('{ArrowDown}{Enter}');
    await userEvent.click(screen.getByRole('button', { name: /Remove NET_BIND_SERVICE/ }));
    expect(screen.getByText(/1 on\./)).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findAllByText(/Saved Weak-Credential SSH Host/);
    expect(store.snapshot().types.find((t) => t.id === 'weak-ssh-host')?.image.capAdd).toEqual(['NET_RAW']);
  });

  it('edits ports, files and variables as columns, stored as the same strings', async () => {
    const { store } = renderMyNodes('/my-nodes/dvwa?tab=network');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Host, row 1' }).value).toBe('8080');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Protocol, row 1' }).value).toBe('tcp');
    await userEvent.click(screen.getByRole('tab', { name: 'Storage' }));
    // A type has no scenario to pick a file from: its path is written.
    await userEvent.click(screen.getByRole('button', { name: 'Add file or folder' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Path, row 1' }), 'files/app.conf');
    await userEvent.type(
      screen.getByRole('textbox', { name: 'Path in the container, row 1' }),
      '/etc/app.conf',
    );
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Access, row 1' }), 'Editable copy');
    await userEvent.click(screen.getByRole('tab', { name: 'Execution' }));
    await userEvent.click(screen.getByRole('button', { name: 'Add variable' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Name, row 1' }), 'TZ');
    await userEvent.type(screen.getByRole('textbox', { name: 'Value, row 1' }), 'a=b');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findAllByText(/Saved DVWA/);
    const image = store.snapshot().types.find((t) => t.id === 'dvwa')?.image;
    expect(image?.binds).toEqual(['files/app.conf:/etc/app.conf:copy']);
    expect(image?.env).toEqual(['TZ=a=b']);
    expect(image?.ports).toEqual(['8080:80/tcp']);
  });

  it('takes a path that starts with / as a host folder, which has no copy', async () => {
    const { store } = renderMyNodes('/my-nodes/dvwa?tab=storage');
    await userEvent.click(screen.getByRole('button', { name: 'Add file or folder' }));
    const path = () => screen.getByRole<HTMLInputElement>('textbox', { name: 'Path, row 1' });
    const chosen = (name: string) => screen.getByRole<HTMLSelectElement>('combobox', { name }).value;
    expect(path().placeholder).toBe('files/app.conf');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Access, row 1' }), 'Editable copy');
    await userEvent.type(path(), '/srv/data');
    expect(chosen('Source, row 1')).toBe('host');
    expect(chosen('Access, row 1')).toBe('');
    expect(path().placeholder).toBe('/srv/data');
    await userEvent.type(screen.getByRole('textbox', { name: 'Path in the container, row 1' }), '/data');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findAllByText(/Saved DVWA/);
    expect(store.snapshot().types.find((t) => t.id === 'dvwa')?.image.binds).toEqual(['/srv/data:/data']);
  });

  it('counts changes, saves them, and keeps them across tabs', async () => {
    const { store } = renderMyNodes('/my-nodes/dvwa');
    const name = screen.getByRole('textbox', { name: 'Name' });
    await userEvent.clear(name);
    await userEvent.type(name, 'DVWA');
    await userEvent.click(screen.getByRole('tab', { name: 'Network' }));
    await userEvent.click(screen.getByRole('tab', { name: 'General' }));
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Name' }).value).toBe('DVWA');
    expect(screen.getByText('1 unsaved change')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Saved DVWA.', { ignore: '[aria-live]' });
    expect(store.snapshot().types.find((t) => t.id === 'dvwa')?.name).toBe('DVWA');
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
  });

  it('on a failed save lists the errors, counts them on their tab, and links to the field', async () => {
    renderMyNodes('/my-nodes/dvwa');
    await userEvent.click(screen.getByRole('tab', { name: 'Network' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Protocol, row 1' }), '{End}x');
    await userEvent.click(screen.getByRole('tab', { name: 'General' }));
    await userEvent.clear(screen.getByRole('textbox', { name: 'Name' }));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await frame();
    expect(screen.getByText('2 fields need a fix before saving:')).toBeTruthy();
    expect(screen.getByRole('tab', { name: /Network/ }).textContent).toContain('1');
    await userEvent.click(screen.getByRole('link', { name: 'Network: published port 1' }));
    await frame();
    expect(screen.getByRole('tab', { name: /Network/ }).getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Protocol, row 1' }));
  });

  it('shows a field error when the field is left, not while typing', async () => {
    renderMyNodes('/my-nodes/dvwa');
    const name = screen.getByRole('textbox', { name: 'Name' });
    await userEvent.clear(name);
    expect(screen.queryByText('Enter a name.')).toBeNull();
    await userEvent.tab();
    expect(screen.getByText('Enter a name.')).toBeTruthy();
  });

  it('duplicates the type as it is saved, and asks about the changes that are not', async () => {
    const { store, router } = renderMyNodes('/my-nodes/weak-ssh-host');
    const was = store.snapshot().types.find((t) => t.id === 'weak-ssh-host');
    await userEvent.type(screen.getByRole('textbox', { name: /^Description/ }), ' Edited.');
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Duplicate', hidden: true }));
    const dialog = await screen.findByRole('dialog', { name: /^Duplicate/ });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Duplicate type' }));
    const leave = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    const copy = store.snapshot().types.find((t) => t.id === 'weak_credential_ssh_host_copy');
    expect(copy?.description).toBe(was?.description);
    expect(copy?.image).toEqual(was?.image);
    expect(router.state.location.pathname).toBe('/my-nodes/weak-ssh-host');
    await userEvent.click(within(leave).getByRole('button', { name: 'Discard changes' }));
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/my-nodes/weak_credential_ssh_host_copy');
    });
  });

  it('refuses the id of a built-in type for a new type', async () => {
    renderMyNodes('/my-nodes/new');
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), 'Kali');
    await userEvent.click(screen.getByRole('textbox', { name: 'Id' }));
    await userEvent.tab();
    expect(screen.getByText(/A type with this id already exists/)).toBeTruthy();
  });

  it('copies a built-in type from its own name, and refuses the id of another', async () => {
    renderMyNodes('/my-nodes/kali');
    await userEvent.click(screen.getByRole('button', { name: 'Duplicate as a custom type' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Duplicate Kali Linux' }));
    expect(dialog.getByRole<HTMLInputElement>('textbox', { name: 'Name' }).value).toBe('Kali Linux copy');
    const id = dialog.getByRole<HTMLInputElement>('textbox', { name: 'Id' });
    expect(id.value).toBe('kali_linux_copy');
    await userEvent.clear(id);
    await userEvent.type(id, 'openplc');
    await userEvent.tab();
    expect(screen.getByText(/A type with this id already exists/)).toBeTruthy();
  });

  it('loads a Dockerfile again when the same file is chosen', async () => {
    renderMyNodes('/my-nodes/weak-ssh-host?tab=image');
    const input = document.querySelector<HTMLInputElement>('input[type=file]');
    if (!input) throw new Error('no file input');
    // The browser tells of a choice only when it differs from the one the input holds.
    const cleared = vi.fn();
    Object.defineProperty(input, 'value', { set: cleared, configurable: true });
    fireEvent.change(input, { target: { files: [new File(['FROM alpine'], 'Dockerfile')] } });
    await waitFor(() => {
      expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Dockerfile' }).value).toBe(
        'FROM alpine',
      );
    });
    expect(cleared).toHaveBeenCalledWith('');
  });

  it('asks before leaving with unsaved changes', async () => {
    const { router } = renderMyNodes('/my-nodes/dvwa');
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), ' 2');
    void router.navigate('/my-nodes');
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(router.state.location.pathname).toBe('/my-nodes/dvwa');
    void router.navigate('/my-nodes');
    await userEvent.click(await screen.findByRole('button', { name: 'Discard changes' }));
    expect(router.state.location.pathname).toBe('/my-nodes');
  });

  it('creates a virtual machine: the id follows the name, the disk is required', async () => {
    const { router, store } = renderMyNodes('/my-nodes/new?runtime=vm');
    expect(screen.getByText('Not created yet')).toBeTruthy();
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), 'Siemens HMI panel');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Id' }).value).toBe('siemens_hmi_panel');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(screen.getByRole('link', { name: 'Guest: disk' })).toBeTruthy();
    await userEvent.click(screen.getByRole('tab', { name: /Guest/ }));
    await userEvent.click(screen.getByRole('combobox', { name: 'Disk' }));
    await userEvent.click(await screen.findByRole('option', { name: /win10-hmi\.qcow2/, hidden: true }));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Created Siemens HMI panel.');
    expect(router.state.location.pathname).toBe('/my-nodes/siemens_hmi_panel');
    expect(store.snapshot().types.find((t) => t.id === 'siemens_hmi_panel')?.vm.disk).toBe('win10-hmi.qcow2');
  });

  it('starts a virtual machine on the disk VM images passes', () => {
    renderMyNodes('/my-nodes/new?vm=plc-s7.qcow2');
    expect(screen.getByRole('heading', { level: 1, name: 'New virtual machine' })).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Guest' })).toBeTruthy();
    return userEvent.click(screen.getByRole('tab', { name: 'Guest' })).then(() => {
      expect(screen.getByRole<HTMLInputElement>('combobox', { name: 'Disk' }).value).toBe('plc-s7.qcow2');
    });
  });

  it('starts the choice of the boot file over when the boot changes', async () => {
    renderMyNodes('/my-nodes/rtems?tab=guest');
    await userEvent.type(screen.getByRole('combobox', { name: 'Kernel file' }), 'x');
    await userEvent.tab();
    expect(screen.getByText(/^No kernel file named/)).toBeTruthy();
    await userEvent.click(screen.getByRole('radio', { name: /From a disk/ }));
    expect(screen.getByRole('combobox', { name: 'Disk' })).toBeTruthy();
    expect(screen.queryByText(/^No kernel file named/)).toBeNull();
  });

  it('edits the launch traits: kernel boot hides the disk controller and checks the arguments', async () => {
    const { store } = renderMyNodes('/my-nodes/rtems?tab=guest');
    expect(screen.getByRole('radio', { name: /A kernel file/ })).toHaveProperty('checked', true);
    expect(screen.queryByRole('group', { name: 'Disk controller' })).toBeNull();
    const args = screen.getByRole<HTMLInputElement>('textbox', { name: /Kernel arguments/ });
    expect(args.value).toBe('--console=/dev/com1');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /CPU model/ }).placeholder).toBe(
      'qemu32,+nx,+pae',
    );
    await userEvent.click(screen.getByRole('radio', { name: 'KVM' }));
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /CPU model/ }).placeholder).toBe('host');
    await userEvent.click(screen.getByRole('radio', { name: /From a disk/ }));
    expect(screen.getByRole('group', { name: 'Disk controller' })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: /Kernel arguments/ })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findAllByText(/Saved RTEMS RTOS PLC/);
    expect(store.snapshot().types.find((t) => t.id === 'rtems')?.vm).toMatchObject({
      boot: 'disk',
      accel: 'kvm',
      kernelArgs: '',
    });
  });

  it('saves twice in a row, each at the revision the one before made', async () => {
    const { store } = renderMyNodes('/my-nodes/dvwa');
    for (const text of [' 2', ' 3']) {
      await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), text);
      await userEvent.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => {
        expect(store.snapshot().types.find((t) => t.id === 'dvwa')?.name).toMatch(new RegExp(`${text}$`));
      });
    }
    expect(screen.queryByText('This type changed since you opened it.')).toBeNull();
  });

  it('says before a save that comments in the file are lost', async () => {
    renderMyNodes('/my-nodes/dvwa');
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), ' 2');
    expect(screen.getByText(/dvwa\.yaml.*comments/)).toBeTruthy();
  });

  it('keeps refusing a save of what was read, after a delete refused as stale read the library again', async () => {
    const backend = await changedElsewhere();
    const { store } = renderMyNodes('/my-nodes/dvwa', { backend });
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Delete', hidden: true }));
    const dialog = within(screen.getByRole('dialog', { name: /^Delete / }));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete type' }));
    await dialog.findByText('The node type changed.');
    expect(store.snapshot().types.find((t) => t.id === 'dvwa')?.name).toBe('Theirs');
    await userEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), ' 2');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('This type changed since you opened it.')).toBeTruthy();
  });

  it('deletes the type as it is now, once a refused delete read it again', async () => {
    const backend = await changedElsewhere();
    const { router } = renderMyNodes('/my-nodes/dvwa', { backend });
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Delete', hidden: true }));
    const confirm = within(screen.getByRole('dialog', { name: /^Delete / }));
    await userEvent.click(confirm.getByRole('button', { name: 'Delete type' }));
    await confirm.findByText('The node type changed.');
    await userEvent.click(confirm.getByRole('button', { name: 'Delete type' }));
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/my-nodes');
    });
  });

  it('refuses a stale save and offers to reload or overwrite', async () => {
    const backend = await changedElsewhere();
    renderMyNodes('/my-nodes/dvwa', { backend });
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), ' 2');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('This type changed since you opened it.');
    await userEvent.click(screen.getByRole('button', { name: 'Overwrite with mine' }));
    // The toast, not the live region that repeats its text for screen readers.
    await screen.findByText(/Saved DVWA/, { ignore: '[aria-live]' });
  });

  it('reloads the version saved elsewhere, not the one it opened', async () => {
    const backend = await changedElsewhere();
    renderMyNodes('/my-nodes/dvwa', { backend });
    const name = () => screen.getByRole<HTMLInputElement>('textbox', { name: 'Name' });
    await userEvent.type(name(), ' 2');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Reload theirs' }));
    await waitFor(() => {
      expect(name().value).toBe('Theirs');
    });
    expect(screen.queryByText('This type changed since you opened it.')).toBeNull();
    // The next save starts from their revision.
    await userEvent.type(name(), ' too');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText(/Saved Theirs too/, { ignore: '[aria-live]' });
  });

  it('says the type is gone when reloading finds it deleted', async () => {
    const backend = await changedElsewhere();
    renderMyNodes('/my-nodes/dvwa', { backend });
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), ' 2');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    const reload = await screen.findByRole('button', { name: 'Reload theirs' });
    const theirs = (await backend.load()).types.find((t) => t.id === 'dvwa');
    if (theirs) await backend.remove(theirs);
    await userEvent.click(reload);
    expect(await screen.findByText('No custom type "dvwa"')).toBeTruthy();
  });

  it('says when an id is unknown', () => {
    renderMyNodes('/my-nodes/plc_old');
    expect(screen.getByText('No custom type "plc_old"')).toBeTruthy();
  });

  it('shows a built-in id without a form', () => {
    renderMyNodes('/my-nodes/kali');
    expect(screen.getByText('"kali" is a built-in type')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Back to My nodes' }).getAttribute('href')).toBe('/my-nodes');
    expect(screen.queryByRole('tablist')).toBeNull();
  });

  it.each(['network', 'proxy', 'dns'])('offers no image to a type of runtime %s', (wireRuntime) => {
    const [first] = SAMPLE_NODE_TYPES.filter((t) => t.runtime === 'image');
    if (!first?.image) throw new Error('no sample');
    const type = { ...first, image: { ...first.image, wireRuntime } };
    renderMyNodes(`/my-nodes/${type.id}?tab=image`, { types: [type] });
    expect(screen.getByText('It runs the image of Heracles, which cannot be changed.')).toBeTruthy();
    expect(screen.queryByRole('radio', { name: /^Package list/ })).toBeNull();
  });

  it('edits the apt and pip packages of a type built from them', async () => {
    const { store } = renderMyNodes('/my-nodes/snort_sensor?tab=image', {
      types: [...SAMPLE_NODE_TYPES, SAMPLE_PACKAGES_TYPE],
    });
    const base = screen.getByRole('textbox', { name: /^Base image/ });
    expect(base).toHaveProperty('value', 'debian:12-slim');
    await userEvent.click(screen.getByRole('button', { name: 'Remove apt package 2' }));
    await userEvent.click(screen.getByRole('button', { name: 'Add pip package' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'pip package 1' }), 'scapy==2.6.1');
    await userEvent.clear(base);
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await userEvent.click(screen.getByRole('link', { name: 'Image: base image' }));
    await userEvent.type(base, 'debian:13-slim');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findAllByText(/Saved Snort sensor/);
    expect(store.snapshot().types.find((t) => t.id === 'snort_sensor')?.image).toMatchObject({
      base: 'debian:13-slim',
      apt: ['snort', 'iproute2'],
      pip: ['scapy==2.6.1'],
    });
  });
});
