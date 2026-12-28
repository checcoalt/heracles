import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { render, screen, within, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { configFromWire } from '../../../api/nodeConfig';
import { NodeSchema, NodeTypeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { SAMPLE_MODEL } from '../canvas/sampleModel';
import { RunningSummary } from './MoreTabs';
import { NodeConfigDialog } from './NodeConfigDialog';
import { SAMPLE_PROTOCOLS } from './sampleConfig';
import { ProtocolTypeSchema } from '../../../api/generated/heracles/v1/management_pb';
import { SecretField } from './SecretField';

const plc = SAMPLE_MODEL.nodes.find((n) => n.node.type === 'OpenPLC')?.node;
if (!plc) throw new Error('the sample has no OpenPLC');
const CTX = {
  aps: [],
  buses: [{ name: 'can-a', members: [{ node: 'plc-1', iface: 'can0' }] }],
  files: ['files/plc/plc1.st'],
  fileUsers: new Map(),
  dnsNodes: [],
  protocols: SAMPLE_PROTOCOLS,
  networkScript: () => Promise.resolve(''),
};
const tab = (name: string) => screen.getByRole('tab', { name: new RegExp(`^${name}`), hidden: true });

// It mounts the whole dialog: slow under a loaded test run.
describe('NodeConfigDialog', { timeout: 15_000 }, () => {
  it('saves a renamed node with its program', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog
        node={plc}
        taken={new Set(['sw-1'])}
        ctx={CTX}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    const name = screen.getByRole('textbox', { name: 'Name', hidden: true });
    await user.clear(name);
    await user.type(name, 'plc-7');
    await user.click(tab('OpenPLC'));
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Program', hidden: true }),
      'files/plc/plc1.st',
    );
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.name).toBe('plc-7');
    expect(configFromWire(next.wire).openplc).toEqual({ program: 'files/plc/plc1.st', stepMs: null });
  });

  it('leaves out the entries of a list left empty', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog node={plc} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('Security'));
    const add = screen.getByRole('button', { name: 'Add option', hidden: true });
    await user.click(add);
    await user.click(add);
    await user.type(screen.getByRole('textbox', { name: 'option 2', hidden: true }), 'seccomp=unconfined');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(configFromWire(next.wire).securityOpt).toEqual(['seccomp=unconfined']);
  });

  it('keeps an interface another client added while the dialog was open', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const dialog = (node: typeof plc) => (
      <NodeConfigDialog node={node} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />
    );
    const { rerender } = render(dialog(plc));
    await user.click(tab('Interfaces'));
    const [address] = screen.getAllByRole('textbox', { name: /^Address/, hidden: true });
    if (!address) throw new Error('no address');
    await user.clear(address);
    await user.type(address, '10.9.0.9/24');
    rerender(
      dialog({ ...plc, interfaces: [...plc.interfaces, { name: 'eth9', medium: 'ethernet', edge: 'top' }] }),
    );
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.interfaces.map((i) => i.name)).toEqual([...plc.interfaces.map((i) => i.name), 'eth9']);
    expect(next.interfaces[0]?.address).toBe('10.9.0.9/24');
  });

  it('gives the node files and folders, each source with the modes it allows', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog node={plc} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('Container'));
    const table = within(screen.getByRole('group', { name: /^Files and folders/, hidden: true }));
    const cell = (role: string, name: string) => table.getByRole(role, { name, hidden: true });
    const modes = (row: string) =>
      within(cell('combobox', `Access, row ${row}`))
        .getAllByRole('option', { hidden: true })
        .map((o) => o.textContent);
    const add = () => user.click(cell('button', 'Add file or folder'));

    await add();
    await user.selectOptions(cell('combobox', 'Path, row 1'), 'files/plc/plc1.st');
    await user.type(cell('textbox', 'Path in the container, row 1'), '/etc/plc.st');
    expect(modes('1')).toEqual(['Read-only', 'Editable copy']);
    await user.selectOptions(cell('combobox', 'Access, row 1'), 'Editable copy');

    await add();
    await user.selectOptions(cell('combobox', 'Source, row 2'), 'Host folder');
    await user.type(cell('textbox', 'Path, row 2'), '/srv/data');
    await user.type(cell('textbox', 'Path in the container, row 2'), '/data');
    expect(modes('2')).toEqual(['Read-only', 'Edit source']);
    for (const line of ['Read-only: the node cannot change it.', 'changes stay after Stop.'])
      expect(table.getByText(new RegExp(line))).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.wire.binds).toEqual(['files/plc/plc1.st:/etc/plc.st:copy', '/srv/data:/data']);
  });

  it('keeps an interface card open while its name is typed', async () => {
    const user = userEvent.setup();
    const node = {
      ...plc,
      interfaces: ['eth1', 'eth2'].map((name) => ({
        name,
        medium: 'ethernet' as const,
        edge: 'top' as const,
      })),
    };
    render(
      <NodeConfigDialog
        node={node}
        taken={new Set()}
        ctx={CTX}
        initialInterface="eth2"
        onSave={vi.fn()}
        onClose={() => undefined}
      />,
    );
    await user.click(tab('Interfaces'));
    const cards = () => screen.getAllByRole('group').filter((g) => g instanceof HTMLDetailsElement);
    expect(cards().map((c) => c.hasAttribute('open'))).toEqual([false, true]);
    const field = screen.getAllByRole('textbox', { name: 'Name', hidden: true })[1];
    if (!field) throw new Error('no name');
    await user.type(field, '9');
    expect(cards().map((c) => c.hasAttribute('open'))).toEqual([false, true]);
  });

  it('adds a free CAN interface, and shows the bus of one that is on it', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog node={plc} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('Interfaces'));
    await user.click(screen.getByRole('button', { name: 'Add interface', hidden: true }));
    await user.click(screen.getByRole('menuitem', { name: 'CAN interface', hidden: true }));
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.interfaces.at(-1)).toEqual({ name: 'can1', medium: 'can', edge: 'bottom' });
    expect(screen.getAllByText('can-a')[0]?.parentElement?.textContent).toBe('Linked to can-a');
    // The bus is what takes a member off, not this tab.
    expect(screen.getAllByText('Take it off in the dialog of can-a to remove.')).toHaveLength(1);
    expect(screen.getAllByText('Take it off in the dialog of can-a to rename.')).toHaveLength(1);
  });

  it('sets up an Enterprise station: it joins an access point, then asks for its credentials', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const radio = {
      name: 'wlan0',
      medium: 'wifi' as const,
      edge: 'top' as const,
      role: 'ap' as const,
      ssid: 'plant',
      frequencyMhz: 5180,
      security: 'wpa2-enterprise',
    };
    render(
      <NodeConfigDialog
        node={{ ...plc, interfaces: [] }}
        taken={new Set()}
        ctx={{ ...CTX, aps: [{ node: 'ap-1', radio }] }}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    const save = () => user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    await user.click(tab('Interfaces'));
    await user.click(screen.getByRole('button', { name: 'Add interface', hidden: true }));
    await user.click(screen.getByRole('menuitem', { name: 'Wi-Fi radio', hidden: true }));
    await user.click(screen.getByRole('radio', { name: /Station/, hidden: true }));
    await save();
    expect(screen.getByText('Choose the network it joins.')).toBeTruthy();
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Join a network', hidden: true }),
      'plant on ap-1, wpa2-enterprise',
    );
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'EAP method', hidden: true }),
      'PEAP-MSCHAPv2',
    );
    await user.type(screen.getByRole('textbox', { name: 'Identity', hidden: true }), 'plc-1');
    await save();
    expect(onSave).not.toHaveBeenCalled();
    expect(screen.getByText('Enter its password.')).toBeTruthy();
    await user.type(screen.getByLabelText('Password'), 'pw');
    await save();
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.interfaces[0]).toMatchObject({
      role: 'station',
      ssid: 'plant',
      security: 'wpa2-enterprise',
      enterprise: { eap: 'peap-mschapv2', identity: 'plc-1', password: 'pw' },
    });
  });

  it('tells two protocols of one kind apart after one was removed', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog node={plc} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('Protocols'));
    const add = async () => {
      await user.click(screen.getByRole('button', { name: 'Add protocol', hidden: true }));
      await user.click(screen.getByRole('menuitem', { name: 'Modbus TCP', hidden: true }));
    };
    await add();
    await add();
    const [first] = screen.getAllByRole('button', { name: 'Remove Modbus TCP', hidden: true });
    if (!first) throw new Error('no protocol to remove');
    await user.click(first);
    await add();
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(configFromWire(next.wire).protocols.map((p) => p.protocol)).toEqual(['modbus_tcp', 'modbus_tcp']);
    expect(new Set(configFromWire(next.wire).protocols.map((p) => p.id)).size).toBe(2);
  });

  it('adds a protocol ready to run, and gives a client the host its server role had not', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog node={plc} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('Protocols'));
    await user.click(screen.getByRole('button', { name: 'Add protocol', hidden: true }));
    await user.click(screen.getByRole('menuitem', { name: 'MQTT', hidden: true }));
    expect(screen.getByRole<HTMLInputElement>('radio', { name: 'Broker', hidden: true }).checked).toBe(true);
    const port = screen.getByRole<HTMLInputElement>('textbox', { name: /^Port/, hidden: true });
    expect([port.value, port.placeholder]).toEqual(['', '1883']);
    expect(screen.getByText('port 1883')).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: /^Broker host/, hidden: true })).toBeNull();
    await user.click(screen.getByRole('radio', { name: 'Client', hidden: true }));
    await user.type(screen.getByRole('textbox', { name: /^Broker host/, hidden: true }), 'broker-1');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    const [saved] = configFromWire(next.wire).protocols;
    expect(saved).toMatchObject({ protocol: 'mqtt', role: 'client' });
    expect(saved?.settings).toEqual({ host: 'broker-1' });
  });

  it('refuses a setting out of its range, and offers a CANopen binding the CAN interfaces of its node', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const node = {
      ...plc,
      name: 'plc-1',
      wire: create(NodeSchema, {
        runtime: plc.wire.runtime,
        protocols: [
          { protocol: 'canopen', role: 'master', config: { node_id: '5' } },
          { protocol: 'modbus_tcp', role: 'server', config: { port: '502' } },
        ],
      }),
    };
    render(
      <NodeConfigDialog node={node} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('Protocols'));
    const iface = screen.getByRole('combobox', { name: 'CAN interface', hidden: true });
    expect(
      within(iface)
        .getAllByRole('option', { hidden: true })
        .map((o) => o.textContent),
    ).toEqual(['None', 'can0']);
    await user.selectOptions(iface, 'can0');
    const port = screen.getByRole('textbox', { name: /^Port/, hidden: true });
    await user.clear(port);
    await user.type(port, '70000');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).not.toHaveBeenCalled();
    screen.getByText('Enter a whole number, 1 to 65535.');
    await user.clear(port);
    await user.type(port, '1502');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(configFromWire(next.wire).protocols.map((p) => [p.role, p.settings])).toEqual([
      ['master', { iface: 'can0', node_id: '5' }],
      ['server', { port: '1502' }],
    ]);
  });

  it('offers a field of a wired interface the wired ones of the node, and keeps one that is gone', async () => {
    const user = userEvent.setup();
    const goose = create(ProtocolTypeSchema, {
      id: 'goose',
      roles: [{ id: 'publisher' }],
      config: [{ key: 'iface', label: 'Network interface', kind: 'wired_interface', required: true }],
    });
    const wire = create(NodeSchema, {
      runtime: plc.wire.runtime,
      protocols: [{ protocol: 'goose', role: 'publisher', config: { iface: 'eth9' } }],
    });
    render(
      <NodeConfigDialog
        node={{ ...plc, wire }}
        taken={new Set()}
        ctx={{ ...CTX, protocols: [goose] }}
        onSave={vi.fn()}
        onClose={() => undefined}
      />,
    );
    await user.click(tab('Protocols'));
    const iface = screen.getByRole('combobox', { name: 'Network interface', hidden: true });
    expect(
      within(iface)
        .getAllByRole('option', { hidden: true })
        .map((o) => o.textContent),
    ).toEqual(['None', 'eth1', 'eth2', 'eth9']);
  });

  it('resets a configured field to the default of its type, keeping the other edits', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const onSaveType = vi.fn();
    const linux = { runtime: 'image', env: ['LOG=info'], resolver: '10.10.0.53' };
    const descriptor = create(NodeTypeSchema, { id: 'linux', node: linux });
    const wire = create(NodeSchema, { ...linux, type: 'linux', env: ['LOG=debug'], configured: ['env'] });
    const node = { ...plc, name: 'box', type: 'Linux', wire, descriptor };
    render(
      <NodeConfigDialog
        node={node}
        taken={new Set()}
        ctx={CTX}
        onSaveType={onSaveType}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Save to My nodes', hidden: true }));
    expect(onSaveType).toHaveBeenCalledOnce();
    await user.click(tab('Interfaces'));
    const resolver = screen.getByLabelText(/^DNS resolver/);
    await user.clear(resolver);
    await user.type(resolver, '10.10.0.54');
    await user.click(tab('Overview'));
    const reset = (field: string) =>
      screen.queryByRole('button', { name: `Reset ${field} to default`, hidden: true });
    expect(reset('Resolver')).not.toBeNull();
    const env = reset('Environment variables');
    if (!env) throw new Error('env is not listed as changed');
    await user.click(env);
    expect(reset('Environment variables')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof node];
    expect(next.wire).toMatchObject({ env: ['LOG=info'], configured: ['resolver'] });
    expect(configFromWire(next.wire).draft.image.env).toEqual(['LOG=info']);
    expect(configFromWire(next.wire).resolver).toBe('10.10.0.54');
  });

  it('opens on closed interfaces, but for the one it was asked for', async () => {
    const wire = create(NodeSchema, { runtime: 'image', interfaces: [{ name: 'eth1' }, { name: 'eth2' }] });
    const interfaces = [
      { name: 'eth1', medium: 'ethernet' as const, edge: 'top' as const },
      { name: 'eth2', medium: 'ethernet' as const, edge: 'top' as const },
    ];
    const props = { node: { ...plc, wire, interfaces }, taken: new Set<string>(), ctx: CTX, onSave: vi.fn() };
    const open = () =>
      screen
        .getAllByRole('group', { hidden: true })
        .filter((g) => g instanceof HTMLDetailsElement)
        .map((d) => d.open);
    const { unmount } = render(<NodeConfigDialog {...props} onClose={() => undefined} />);
    await userEvent.click(tab('Interfaces'));
    expect(open()).toEqual([false, false]);
    unmount();
    render(<NodeConfigDialog {...props} initialInterface="eth2" onClose={() => undefined} />);
    await userEvent.click(tab('Interfaces'));
    expect(open()).toEqual([false, true]);
  });

  it('edits a Dockerfile in the code editor, and shows it when nothing can change', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const dockerfile = 'FROM alpine:3.20\nRUN true';
    const wire = create(NodeSchema, {
      runtime: 'image',
      image: { source: { case: 'build', value: { dockerfile } } },
    });
    const props = { node: { ...plc, wire }, taken: new Set<string>(), ctx: CTX, onSave };
    const { unmount } = render(<NodeConfigDialog {...props} onClose={() => undefined} />);
    await user.click(tab('Container'));
    screen.getByText('FROM alpine:3.20, 2 lines');
    await user.click(screen.getByRole('button', { name: 'Edit Dockerfile', hidden: true }));
    await user.type(screen.getByRole('textbox', { name: 'Dockerfile', hidden: true }), '{Enter}CMD sh');
    const [close] = within(screen.getByRole('dialog', { name: 'Dockerfile', hidden: true })).getAllByRole(
      'button',
      { name: 'Close', hidden: true },
    );
    if (!close) throw new Error('the editor does not close');
    await user.click(close);
    screen.getByText('FROM alpine:3.20, 3 lines');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.wire.image?.source.value).toMatchObject({ dockerfile: `${dockerfile}\nCMD sh` });
    unmount();

    render(<NodeConfigDialog {...props} locked="Stop it first." onClose={() => undefined} />);
    await user.click(tab('Container'));
    expect(screen.queryByRole('button', { name: 'Load from file', hidden: true })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'View Dockerfile', hidden: true }));
    expect(screen.queryByRole('textbox', { name: 'Dockerfile', hidden: true })).toBeNull();
    expect(screen.getByRole('dialog', { name: 'Dockerfile', hidden: true }).textContent).toContain(
      'RUN true',
    );
  });

  it('edits a variable of several lines without joining them', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const wire = create(NodeSchema, { runtime: 'image', env: ['USERS=ann:1\nbob:2'] });
    render(
      <NodeConfigDialog
        node={{ ...plc, wire }}
        taken={new Set()}
        ctx={CTX}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.click(tab('Container'));
    await user.type(screen.getByRole('textbox', { name: 'Value, row 1', hidden: true }), '{Enter}eve:3');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.wire.env).toEqual(['USERS=ann:1\nbob:2\neve:3']);
  });

  it('links the web address its first published port gives a node', () => {
    const dialog = (publishedPorts: string[]) => (
      <NodeConfigDialog
        node={{ ...plc, wire: create(NodeSchema, { runtime: 'image', publishedPorts }) }}
        taken={new Set()}
        ctx={CTX}
        onSave={vi.fn()}
        onClose={() => undefined}
      />
    );
    const { unmount } = render(dialog(['514:514/udp', '8080:80/tcp']));
    const link = screen.getByRole('link', { name: 'http://localhost:8080', hidden: true });
    expect(link.getAttribute('href')).toBe('http://localhost:8080');
    unmount();
    render(dialog([]));
    expect(screen.queryByText('Web GUI')).toBeNull();
  });

  it('keeps what was saved elsewhere while it was open, writing only its own edits', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const dialog = (node: typeof plc) => (
      <NodeConfigDialog node={node} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />
    );
    const { rerender } = render(dialog(plc));
    await user.click(tab('Interfaces'));
    await user.type(screen.getByLabelText(/^DNS resolver/), '10.10.0.54');
    const wire = create(NodeSchema, { ...plc.wire, gateway: '10.10.0.1', configured: ['gateway'] });
    rerender(dialog({ ...plc, name: 'plc-9', interfaces: [], wire }));
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next).toMatchObject({ name: 'plc-9', interfaces: [] });
    expect(next.wire).toMatchObject({
      resolver: '10.10.0.54',
      gateway: '10.10.0.1',
      configured: ['gateway', 'resolver'],
    });
  });

  it('does not save a node whose image was emptied', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const wire = create(NodeSchema, {
      runtime: 'image',
      image: { source: { case: 'ref', value: 'nginx' } },
    });
    render(
      <NodeConfigDialog
        node={{ ...plc, wire }}
        taken={new Set()}
        ctx={CTX}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.click(tab('Container'));
    await user.clear(screen.getByDisplayValue('nginx'));
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).not.toHaveBeenCalled();
    screen.getByText('Enter an image, such as nginx:1.27.');
  });

  it('shows the packages of an image, and wants the image that replaces it', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const wire = create(NodeSchema, {
      runtime: 'image',
      image: { source: { case: 'packages', value: { base: 'debian:12', apt: ['nmap'] } } },
    });
    render(
      <NodeConfigDialog
        node={{ ...plc, wire }}
        taken={new Set()}
        ctx={CTX}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.click(tab('Container'));
    screen.getByDisplayValue('debian:12');
    screen.getByDisplayValue('nmap');
    expect(screen.queryByRole('group', { name: 'Dockerfile', hidden: true })).toBeNull();
    await user.click(screen.getByRole('radio', { name: /^Dockerfile/, hidden: true }));
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).not.toHaveBeenCalled();
    screen.getByText('Write the Dockerfile, or load one from a file.');
    await waitFor(() => {
      expect(document.activeElement).toBe(
        screen.getByRole('button', { name: 'Write Dockerfile', hidden: true }),
      );
    });
  });

  it.each(['network', 'proxy', 'dns'])('offers no image to a %s node', async (runtime) => {
    render(
      <NodeConfigDialog
        node={{ ...plc, wire: create(NodeSchema, { runtime }) }}
        taken={new Set()}
        ctx={CTX}
        onSave={vi.fn()}
        onClose={() => undefined}
      />,
    );
    await userEvent.click(tab('Container'));
    screen.getByText('It runs the image of Heracles, which cannot be changed.');
    expect(screen.queryByRole('radio', { name: /^Package list/, hidden: true })).toBeNull();
  });

  it('offers what the backend takes: AI actor on plain containers, a resolver set by address', async () => {
    const user = userEvent.setup();
    const show = (wire: MessageInitShape<typeof NodeSchema>) =>
      render(
        <NodeConfigDialog
          node={{ ...plc, wire: create(NodeSchema, wire) }}
          taken={new Set()}
          ctx={CTX}
          onSave={vi.fn()}
          onClose={() => undefined}
        />,
      );
    const actor = () => screen.queryByRole('checkbox', { name: /AI actor/, hidden: true });
    const { unmount } = show({ runtime: 'openplc' });
    expect(actor()).toBeNull();
    unmount();
    show({ runtime: 'image', resolver: '1.1.1.1' });
    expect(actor()).not.toBeNull();
    await user.click(tab('Interfaces'));
    const resolver = screen.getByRole<HTMLSelectElement>('combobox', { name: /^DNS resolver/, hidden: true });
    expect(resolver.value).toBe('1.1.1.1');
  });

  it('moves an interface pin exclusively across all four sides of the node', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog node={plc} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('Interfaces'));
    const first = plc.interfaces[0];
    if (!first) throw new Error('the sample PLC has no interfaces');
    const group = screen.getByRole('group', { name: `Pin side for ${first.name}`, hidden: true });
    const side = (name: string) => within(group).getByRole<HTMLInputElement>('radio', { name, hidden: true });
    expect(side('Top').checked).toBe(first.edge === 'top');
    await user.click(side('Left'));
    expect(['Top', 'Bottom', 'Left', 'Right'].filter((s) => side(s).checked)).toEqual(['Left']);
    await user.click(side('Right'));
    expect(['Top', 'Bottom', 'Left', 'Right'].filter((s) => side(s).checked)).toEqual(['Right']);
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.interfaces[0]?.edge).toBe('right');
  });

  it('refuses a taken name and marks the tab it is on', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <NodeConfigDialog
        node={plc}
        taken={new Set(['sw-1'])}
        ctx={CTX}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.click(tab('Interfaces'));
    await user.click(tab('Overview'));
    const name = screen.getByRole('textbox', { name: 'Name', hidden: true });
    await user.clear(name);
    await user.type(name, 'sw-1');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).not.toHaveBeenCalled();
    expect(screen.getByText('A node is already named sw-1.')).toBeTruthy();
  });

  it('opens on the tab a problem names, and counts the problem there', () => {
    render(
      <NodeConfigDialog
        node={plc}
        taken={new Set()}
        ctx={CTX}
        initialTab="Signals"
        problems={[
          {
            code: 'signal_two_writers',
            target: { kind: 'node', name: plc.name },
            section: 'Signals',
            problem: 'x',
            remedy: 'y',
            severity: 'error',
          },
        ]}
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    );
    expect(tab('Signals').getAttribute('aria-selected')).toBe('true');
    expect(tab('Signals').textContent).toContain('1');
  });

  it('saves a typed secret in its own field, through a rename of the node', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const ap = SAMPLE_MODEL.nodes.find((n) =>
      n.node.interfaces.some((i) => i.medium === 'wifi' && i.role === 'ap'),
    )?.node;
    if (!ap) throw new Error('the sample has no access point');
    render(
      <NodeConfigDialog node={ap} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    const name = screen.getByRole('textbox', { name: 'Name', hidden: true });
    await user.clear(name);
    await user.type(name, 'plant-ap');
    await user.click(tab('Interfaces'));
    const wlan = ap.interfaces.find((i) => i.medium === 'wifi');
    // Interface cards are native details: open the radio's by its title.
    const title = screen.getByText(wlan?.name ?? 'wlan0', { selector: 'summary *' });
    await user.click(title);
    await user.selectOptions(screen.getByRole('combobox', { name: 'Mode', hidden: true }), 'wpa2-psk');
    const replace = screen.queryByRole('button', { name: 'Replace Passphrase', hidden: true });
    if (replace) await user.click(replace);
    await user.type(screen.getByLabelText(/Passphrase/, { selector: 'input' }), 'hunter22');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof ap];
    expect(next.name).toBe('plant-ap');
    expect(next.interfaces.find((i) => i.name === wlan?.name)?.passphrase).toBe('hunter22');
  });

  it('drops the key typed for a removed provider, and leaves the next one its own', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    const provider = { model: 'm', baseUrl: 'https://x' };
    const wire = create(NodeSchema, {
      runtime: 'image',
      actor: true,
      modelProviders: [
        { ...provider, name: 'first' },
        { ...provider, name: 'second', apiKey: '[REDACTED]' },
      ],
    });
    render(
      <NodeConfigDialog
        node={{ ...plc, wire }}
        taken={new Set()}
        ctx={CTX}
        tabs={['actor']}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.type(screen.getByLabelText(/API key/, { selector: 'input' }), 'sk-first');
    await user.click(screen.getByRole('button', { name: 'Remove first', hidden: true }));
    expect(screen.getByRole('button', { name: 'Replace API key', hidden: true })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    const [next] = onSave.mock.calls[0] as [typeof plc];
    expect(next.wire.modelProviders).toMatchObject([{ ...provider, name: 'second', apiKey: '[REDACTED]' }]);
  });

  it('is read only while deployed, its Overview opening with the running node', () => {
    render(
      <NodeConfigDialog
        node={plc}
        taken={new Set()}
        ctx={CTX}
        deployed
        locked="Stop the scenario to change the topology."
        runtime={{ state: 'Running', facts: [['eth1', '10.10.0.11/24']] }}
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    );
    expect(tab('Overview').getAttribute('aria-selected')).toBe('true');
    expect(screen.getByText('Running')).toBeTruthy();
    expect(screen.queryByRole('tab', { name: /^Runtime/, hidden: true })).toBeNull();
    expect(screen.getByText('Stop the scenario to change the topology.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Save', hidden: true })).toBeNull();
  });

  it('draws the CPU of a deployed node against the cores of the host, in rounded figures', () => {
    const usage = { cpuPercent: 142.33333, cores: 8, memoryBytes: 39_321_600, memoryLimitBytes: 536_870_912 };
    render(<RunningSummary info={{ state: 'Running', facts: [], usage }} />);
    const cpu = screen.getByRole('meter', { name: 'CPU' });
    expect(cpu.getAttribute('aria-valuetext')).toBe('142.3%, of 800%, 100% per core');
    expect(cpu.getAttribute('aria-valuemax')).toBe('800');
    const memory = screen.getByRole('meter', { name: 'Memory' });
    expect(memory.getAttribute('aria-valuetext')).toBe('37.5 MiB, of 512 MiB');
  });

  it('keeps What is set jumps and Configure link operable while deployed, and blocks invalid NumberField saves', async () => {
    const user = userEvent.setup();
    const link = SAMPLE_MODEL.links.find((l) => l.a.node === plc.name || l.b.node === plc.name);
    const { unmount } = render(
      <NodeConfigDialog
        node={plc}
        taken={new Set()}
        ctx={CTX}
        links={link ? [link] : []}
        deployed
        locked="Stop the scenario to change the topology."
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    );
    // "What is set" row jumps to Interfaces even while deployed.
    const jump = screen.getByRole('button', { name: /Interfaces/i, hidden: true });
    expect(jump.hasAttribute('disabled')).toBe(false);
    await user.click(jump);
    expect(tab('Interfaces').getAttribute('aria-selected')).toBe('true');
    if (link) {
      const cfgLink = screen.getByRole('button', { name: 'Configure link', hidden: true });
      expect(cfgLink.hasAttribute('disabled')).toBe(false);
      await user.click(cfgLink);
      expect(cfgLink.getAttribute('aria-expanded')).toBe('true');
      expect(screen.getByText(/dialog of a running link changes those in force/)).toBeTruthy();
    }
    unmount();

    // Out-of-range NumberField blocks Save instead of silently saving the prior valid value.
    const onSave = vi.fn();
    render(
      <NodeConfigDialog node={plc} taken={new Set()} ctx={CTX} onSave={onSave} onClose={() => undefined} />,
    );
    await user.click(tab('OpenPLC'));
    const step = screen.getByRole('textbox', { name: /^Step/, hidden: true });
    await user.clear(step);
    await user.type(step, '999999');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).not.toHaveBeenCalled();
    expect(step.getAttribute('aria-invalid')).toBe('true');
  });

  it('keeps a half-filled row of the files in its columns', async () => {
    const user = userEvent.setup();
    render(
      <NodeConfigDialog
        node={plc}
        taken={new Set()}
        ctx={CTX}
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    );
    await user.click(tab('Container'));
    await user.click(screen.getByRole('button', { name: 'Add file or folder', hidden: true }));
    await user.type(
      screen.getByRole('textbox', { name: 'Path in the container, row 1', hidden: true }),
      '/etc/x',
    );
    const cell = (role: string, name: string) =>
      screen.getByRole<HTMLInputElement>(role, { name, hidden: true }).value;
    expect(cell('combobox', 'Path, row 1')).toBe('');
    expect(cell('textbox', 'Path in the container, row 1')).toBe('/etc/x');
  });
});

describe('SecretField Generate', () => {
  it('fills a new random value, shows it once to be copied, and sends it with the save', async () => {
    const onChange = vi.fn();
    function Harness() {
      const [v, setV] = useState('');
      return (
        <SecretField
          label="Passphrase"
          value={v}
          generate={() => 'Gen3rated'}
          onChange={(x) => {
            setV(x);
            onChange(x);
          }}
        />
      );
    }
    render(<Harness />);
    await userEvent.click(screen.getByRole('button', { name: 'Generate Passphrase' }));
    expect(onChange).toHaveBeenLastCalledWith('Gen3rated');
    const field = screen.getByLabelText(/Passphrase/, { selector: 'input' });
    expect(field).toHaveProperty('type', 'text');
    expect(screen.getByText('Copy it now: it is not shown again once saved.')).toBeTruthy();
    await userEvent.type(field, 'x');
    expect(field).toHaveProperty('type', 'password');
  });
});

describe('SecretField set', () => {
  /** A field whose stored value is set, with what it last sent. */
  function Harness({ clearable, onChange }: { clearable?: boolean; onChange: (v: string) => void }) {
    const [v, setV] = useState('[REDACTED]');
    return (
      <SecretField
        label="API key"
        value={v}
        {...(clearable && { clearable })}
        onChange={(x) => {
          setV(x);
          onChange(x);
        }}
      />
    );
  }

  it('shows "Set", never the placeholder, and keeps it until a value is typed', async () => {
    const onChange = vi.fn();
    render(<Harness onChange={onChange} />);
    expect(screen.getByText('Set')).toBeTruthy();
    expect(screen.queryByText('[REDACTED]')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear API key' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Replace API key' }));
    const field = screen.getByLabelText(/API key/, { selector: 'input' });
    expect((field as HTMLInputElement).value).toBe('');
    await userEvent.type(field, 'k');
    await userEvent.clear(field);
    // An emptied field keeps the stored value rather than clearing it.
    expect(onChange).toHaveBeenLastCalledWith('[REDACTED]');
  });

  it('clears an optional secret only on Clear, and Undo keeps it', async () => {
    const onChange = vi.fn();
    render(<Harness clearable onChange={onChange} />);
    await userEvent.click(screen.getByRole('button', { name: 'Clear API key' }));
    expect(onChange).toHaveBeenLastCalledWith('');
    expect(screen.getByText('Cleared when you save')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Undo clearing API key' }));
    expect(onChange).toHaveBeenLastCalledWith('[REDACTED]');
    expect(screen.getByText('Set')).toBeTruthy();
  });
});
