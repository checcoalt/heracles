import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { durationFromMs } from '@bufbuild/protobuf/wkt';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../../components';
import { settingsApi } from '../../../api/settings';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { SAMPLE_MODEL } from '../canvas/sampleModel';
import { useLocalFiles } from '../files/useLocalFiles';
import { NodeSourcesContext } from './configContext';
import type { DeclaredSignals } from './configTypes';
import type { SignalsRead } from './sectionProps';
import { NodeConfigDialog } from './NodeConfigDialog';
import { SAMPLE_PROTOCOLS } from './sampleConfig';
import type { TopologyNodeData } from '../topology/types';

const sample = SAMPLE_MODEL.nodes[0]?.node;
if (!sample) throw new Error('the sample is empty');

const STORED: Record<string, string> = { 'files/tank.py': 'SENSORS = ()\n', 'files/model.fmu': 'zip' };

/** A read of the signals that has ended, with what plc-1 declares. */
function read(plc?: DeclaredSignals, over: Partial<SignalsRead> = {}): SignalsRead {
  return {
    status: 'ready',
    failure: '',
    stale: undefined,
    reload: () => undefined,
    data: new Map(plc ? [['plc-1', plc]] : []),
    ...over,
  };
}

/** The dialog of a node over the files of this tab and the signals read. */
function Forms(p: {
  node: TopologyNodeData;
  signals: SignalsRead;
  onUpload?: () => Promise<void>;
  onSave: (n: TopologyNodeData) => void;
}) {
  const local = useLocalFiles(
    Object.keys(STORED).map((path) => ({ path, size: 9 })),
    [],
    STORED,
  );
  const ctx = {
    aps: [],
    buses: [],
    files: local.files.map((f) => f.path),
    fileUsers: new Map(),
    dnsNodes: [],
    protocols: SAMPLE_PROTOCOLS,
    networkScript: () => Promise.resolve(''),
  };
  return (
    <NodeSourcesContext
      value={{
        fileCalls: { ...local, maxUploadBytes: 1024, ...(p.onUpload && { onUpload: p.onUpload }) },
        signals: p.signals,
      }}
    >
      <NodeConfigDialog
        node={p.node}
        taken={new Set()}
        ctx={ctx}
        onSave={p.onSave}
        onClose={() => undefined}
      />
    </NodeSourcesContext>
  );
}

/** Opens a node's dialog; `saved` presses Save and gives the node it saved, undefined when it refused. */
function open(wire: MessageInitShape<typeof NodeSchema>, signals = read(), onUpload?: () => Promise<void>) {
  const onSave = vi.fn();
  const node = {
    ...sample,
    id: 'plc-1',
    name: 'plc-1',
    interfaces: [],
    wire: create(NodeSchema, wire),
  } as TopologyNodeData;
  render(
    <ToastProvider>
      <Forms node={node} signals={signals} onSave={onSave} {...(onUpload && { onUpload })} />
    </ToastProvider>,
  );
  const saved = async () => {
    await userEvent.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    return (onSave.mock.calls[0] as [TopologyNodeData] | undefined)?.[0].wire;
  };
  return { saved };
}

const tab = (name: string) =>
  userEvent.click(screen.getByRole('tab', { name: new RegExp(`^${name}`), hidden: true }));
const button = (name: string | RegExp) => screen.getByRole('button', { name, hidden: true });
const field = (name: string | RegExp) =>
  screen.getByRole<HTMLInputElement>('textbox', { name, hidden: true });
const pick = (name: string) => screen.getByRole<HTMLSelectElement>('combobox', { name, hidden: true });

/** The file chooser of a field, which its Upload opens. */
const chooser = (label: string) => screen.getByLabelText<HTMLInputElement>(`${label} to upload`);

beforeEach(() => {
  vi.spyOn(settingsApi, 'load').mockResolvedValue({
    saved: {},
    running: { 'hardware.ports.uplink-a': 'enp3s0', 'hardware.devices.mcu-a': '/dev/ttyACM0' },
    images: [],
  });
});

// It mounts the whole dialog: slow under a loaded test run.
describe('the forms of a node', { timeout: 15_000 }, () => {
  it('says what an empty process limit and 0 do, and shows a stored 0', async () => {
    open({ runtime: 'image', image: { source: { case: 'ref', value: 'x' } }, security: { pidsLimit: 0n } });
    await tab('Security');
    expect(field(/^Process limit/).value).toBe('0');
    expect(screen.getByText('Empty: the default limit. 0: no limit.')).toBeTruthy();
  });

  it('marks what is wrong in the allowed destinations', async () => {
    const egress = { mode: 'allowlist', allow: ['pypi.org'] };
    const { saved } = open({ runtime: 'image', image: { source: { case: 'ref', value: 'x' } }, egress });
    expect(await saved()).toBeUndefined();
    expect(field('destination 1').getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText('Write a host or an IPv4 subnet, a colon, then a port.')).toBeTruthy();
    await userEvent.click(button('Remove destination 1'));
    expect(screen.getByText('Add at least one host:port, or choose None.')).toBeTruthy();
  });

  it('wants the logical name of a host port, and offers those of this host', async () => {
    const { saved } = open({ runtime: 'hardware', hardware: { port: 'x' } });
    await tab('Hardware');
    expect(await screen.findByText(/This host has uplink-a\./)).toBeTruthy();
    expect(screen.getByRole<HTMLOptionElement>('option', { hidden: true }).value).toBe('uplink-a');
    const port = screen.getByRole('combobox', { name: 'Host port', hidden: true });
    await userEvent.clear(port);
    await userEvent.type(port, 'uplink-a');
    expect((await saved())?.hardware?.port).toBe('uplink-a');
  });

  it.each<[string, MessageInitShape<typeof NodeSchema>, string]>([
    [
      'a user',
      { runtime: 'image', image: { source: { case: 'ref', value: 'x' } }, security: { user: 'a b' } },
      'Write a name or a number, as in root or uid:gid.',
    ],
    ['a host port', { runtime: 'hardware', hardware: {} }, 'Enter the name of the port.'],
    ['a script', { runtime: 'controller', controller: { step: durationFromMs(100) } }, 'Choose the script.'],
  ])('marks %s the backend would refuse, and does not save', async (_, wire, message) => {
    const { saved } = open(wire);
    expect(await saved()).toBeUndefined();
    expect(screen.getByText(message)).toBeTruthy();
  });

  it('edits the packages of a node, and offers a plant only those', async () => {
    const { saved } = open({
      runtime: 'plant',
      plant: { source: { case: 'script', value: 'files/tank.py' } },
    });
    await tab('Container');
    expect(screen.queryByRole('radio', { name: /Dockerfile/, hidden: true })).toBeNull();
    await userEvent.click(button('Add pip package'));
    await userEvent.type(field('pip package 1'), 'numpy');
    expect((await saved())?.image?.source).toMatchObject({ case: 'packages', value: { pip: ['numpy'] } });
  });

  it('moves a model provider up and down, its key with it', async () => {
    const provider = { model: 'm', baseUrl: 'https://x' };
    const { saved } = open({
      runtime: 'image',
      image: { source: { case: 'ref', value: 'x' } },
      actor: true,
      modelProviders: [
        { ...provider, name: 'one', apiKey: '[REDACTED]' },
        { ...provider, name: 'two' },
        { ...provider, name: 'three' },
      ],
    });
    await tab('AI actor');
    for (const end of ['Move up one', 'Move down three']) {
      expect(button(end).getAttribute('aria-disabled')).toBe('true');
      await userEvent.click(button(end));
    }
    expect(screen.getByText('1. one')).toBeTruthy();
    expect(screen.getByText('3. three')).toBeTruthy();
    await userEvent.click(button('Move down one'));
    expect(screen.getByText('2. one')).toBeTruthy();
    // The focus stays on the provider that moved, to move it again.
    expect(button('Move down one').matches(':focus')).toBe(true);
    await userEvent.click(button('Move up three'));
    const providers = (await saved())?.modelProviders;
    expect(providers?.map((p) => [p.name, p.apiKey])).toEqual([
      ['two', ''],
      ['three', ''],
      ['one', '[REDACTED]'],
    ]);
  });
});

describe('the Signals tab', { timeout: 15_000 }, () => {
  const rows = () =>
    within(screen.getByRole('table', { hidden: true }))
      .getAllByRole('row', { hidden: true })
      .slice(1)
      .map((r) =>
        within(r)
          .getAllByRole<HTMLInputElement>('textbox', { hidden: true })
          .map((c) => c.value),
      );

  it('shows what the program of a PLC declares, with its variables', async () => {
    const declared = {
      list: [
        { name: 'level', output: false, address: '%ID0' },
        { name: 'valve', output: true, address: '%QX0.0' },
      ],
      memory: [{ name: 'setpoint', address: '%MD0' }],
    };
    open({ runtime: 'openplc', openplc: { program: 'files/p.zip' } }, read(declared));
    await tab('Signals');
    expect(rows()).toEqual([
      ['level', 'Input', '%ID0'],
      ['valve', 'Output', '%QX0.0'],
      ['setpoint', 'Memory', '%MD0'],
    ]);
    expect(screen.getByText('Read from files/p.zip: change it there to change them.')).toBeTruthy();
  });

  it('says why a script declares none, that they are being read, and that the read failed', async () => {
    const wire = { runtime: 'controller', controller: { script: 'files/ctl.py' } };
    const show = async (signals: SignalsRead) => {
      document.body.replaceChildren();
      open(wire, signals);
      await tab('Signals');
    };
    await show(read({ list: [], error: 'files/ctl.py does not exist' }));
    expect(screen.getByText('files/ctl.py does not exist')).toBeTruthy();
    await show(read(undefined, { status: 'loading', data: undefined }));
    expect(screen.getByText('Reading signals...')).toBeTruthy();
    await show(read(undefined, { status: 'failed', data: undefined, failure: 'Docker is down' }));
    expect(screen.getByText('Docker is down')).toBeTruthy();
  });

  it('does not show the signals of the file that was replaced', async () => {
    const plant = { source: { case: 'fmu' as const, value: 'files/old.fmu' } };
    open({ runtime: 'plant', plant }, read({ list: [{ name: 'level', output: true }] }));
    await tab('Plant');
    await userEvent.selectOptions(pick('FMU'), 'files/model.fmu');
    await tab('Signals');
    expect(screen.queryByRole('table', { hidden: true })).toBeNull();
    expect(screen.getByText('Save the node to read the signals of files/model.fmu.')).toBeTruthy();
  });

  it('edits the sensors and actuators of a real device', async () => {
    const { saved } = open({
      runtime: 'plant',
      plant: { source: { case: 'script', value: 'files/tank.py' } },
    });
    await tab('Plant');
    await userEvent.click(screen.getByRole('radio', { name: 'Real device', hidden: true }));
    expect(await saved()).toBeUndefined();
    expect(screen.getByText('Enter the name of the device.')).toBeTruthy();
    await userEvent.type(screen.getByRole('combobox', { name: 'Device', hidden: true }), 'mcu-a');
    await tab('Signals');
    await userEvent.click(button('Add sensor'));
    await userEvent.type(field('sensor 1'), 'level');
    await userEvent.click(button('Add actuator'));
    expect(await saved()).toBeUndefined();
    expect(field('actuator 1').getAttribute('aria-invalid')).toBe('true');
    await userEvent.type(field('actuator 1'), 'valve');
    expect((await saved())?.plant).toMatchObject({
      source: { case: 'device', value: 'mcu-a' },
      sensors: ['level'],
      actuators: ['valve'],
    });
  });
});

describe('the file of a node', { timeout: 15_000 }, () => {
  const PLANT = {
    runtime: 'plant',
    plant: { source: { case: 'script' as const, value: 'files/plant.py' }, step: durationFromMs(100) },
  };

  it('writes a new script from a template, under the name the node expects, and picks it', async () => {
    const { saved } = open(PLANT);
    await tab('Plant');
    // The type names a file the scenario does not have yet.
    expect(pick('Script').selectedOptions[0]?.textContent).toBe('files/plant.py (not in the scenario)');
    expect(screen.queryByRole('button', { name: 'Edit script', hidden: true })).toBeNull();
    await userEvent.click(button('New script'));
    const name = within(screen.getByRole('dialog', { name: 'New script' })).getByRole('textbox', {
      name: 'Name',
    });
    expect(name).toHaveProperty('value', 'plant.py');
    await userEvent.clear(name);
    await userEvent.type(name, 'tank.py');
    await userEvent.click(button('Create'));
    expect(screen.getByText('src/files/ already has an entry named tank.py.')).toBeTruthy();
    await userEvent.clear(name);
    await userEvent.type(name, 'lake.py');
    await userEvent.click(button('Create'));
    const text = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'files/lake.py' });
    for (const part of ['SENSORS =', 'ACTUATORS =', 'def initial(', 'def derivatives(', 'def outputs('])
      expect(text.value).toContain(part);
    await userEvent.click(
      within(screen.getByRole('dialog', { name: 'files/lake.py' })).getByText('Close', {
        selector: '.hs-dialog__footer *',
      }),
    );
    expect(pick('Script').value).toBe('files/lake.py');
    expect((await saved())?.plant?.source.value).toBe('files/lake.py');
  });

  it('starts a controller from a scan', async () => {
    open({ runtime: 'controller', controller: { script: 'files/controller.py' } });
    await tab('Controller');
    await userEvent.click(button('New script'));
    await userEvent.click(button('Create'));
    const text = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'files/controller.py' });
    for (const part of ['INPUTS =', 'OUTPUTS =', 'def scan(io, dt):']) expect(text.value).toContain(part);
  });

  it('edits the script it runs, asking about unsaved text before closing', async () => {
    open({ ...PLANT, plant: { source: { case: 'script', value: 'files/tank.py' } } });
    await tab('Plant');
    await userEvent.click(button('Edit script'));
    const text = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'files/tank.py' });
    await userEvent.type(text, '# mine');
    const editor = within(screen.getByRole('dialog', { name: 'files/tank.py' }));
    const [close] = editor.getAllByRole('button', { name: 'Close' });
    if (!close) throw new Error('no Close');
    await userEvent.click(close);
    await userEvent.click(editor.getByRole('button', { name: 'Save and close' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'files/tank.py' })).toBeNull();
    });
    // The node dialog is still open, with the script as it was saved.
    await userEvent.click(button('Edit script'));
    expect(
      (await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'files/tank.py' })).value,
    ).toContain('# mine');
  });

  it('uploads a file and picks it, asking first when it replaces one', async () => {
    open({
      runtime: 'plant',
      plant: { source: { case: 'fmu', value: 'files/model.fmu' } },
    });
    await tab('Plant');
    expect(screen.queryByRole('button', { name: 'New script', hidden: true })).toBeNull();
    await userEvent.upload(chooser('FMU'), new File(['x'], 'pump.fmu'));
    await waitFor(() => {
      expect(pick('FMU').value).toBe('files/pump.fmu');
    });
    await userEvent.upload(chooser('FMU'), new File(['y'], 'model.fmu'));
    expect(pick('FMU').value).toBe('files/pump.fmu');
    await userEvent.click(button('Replace'));
    await waitFor(() => {
      expect(pick('FMU').value).toBe('files/model.fmu');
    });
    await userEvent.upload(chooser('FMU'), new File(['x'.repeat(2048)], 'big.fmu'));
    expect(screen.getByText('big.fmu is too large to upload.')).toBeTruthy();
    expect(pick('FMU').value).toBe('files/model.fmu');
  });

  /** An upload that ends when the test says. */
  function heldUpload() {
    let resolve: () => void = () => undefined;
    const held = new Promise<void>((done) => (resolve = done));
    const end = () =>
      act(async () => {
        resolve();
        await held;
      });
    return { onUpload: () => held, end };
  }

  it('picks a file whose upload ends late, leaving what was edited meanwhile', async () => {
    const { onUpload, end } = heldUpload();
    const controller = { script: 'files/tank.py', step: durationFromMs(100) };
    const { saved } = open({ runtime: 'controller', controller }, read(), onUpload);
    await tab('Controller');
    await userEvent.upload(chooser('Script'), new File(['x'], 'late.py'));
    const step = field(/^Step/);
    await userEvent.clear(step);
    await userEvent.type(step, '250');
    await userEvent.tab();
    await end();
    const node = await saved();
    expect(node?.controller).toMatchObject({ script: 'files/late.py', step: durationFromMs(250) });
  });

  it('leaves alone a file picked before an upload ends', async () => {
    const { onUpload, end } = heldUpload();
    open(PLANT, read(), onUpload);
    await tab('Plant');
    await userEvent.upload(chooser('Script'), new File(['x'], 'late.py'));
    await userEvent.selectOptions(pick('Script'), 'files/tank.py');
    await end();
    expect(pick('Script').value).toBe('files/tank.py');
  });

  it('leaves alone a plant whose model was changed before an upload ends', async () => {
    const { onUpload, end } = heldUpload();
    open(PLANT, read(), onUpload);
    await tab('Plant');
    await userEvent.upload(chooser('Script'), new File(['x'], 'late.py'));
    await userEvent.click(screen.getByRole('radio', { name: 'FMU', hidden: true }));
    await end();
    expect(pick('FMU').value).toBe('');
    await userEvent.click(screen.getByRole('radio', { name: 'Python script', hidden: true }));
    expect(pick('Script').value).toBe('files/plant.py');
  });

  it('keeps the file of each model while another is chosen, and saves the chosen one', async () => {
    const { saved } = open(PLANT);
    await tab('Plant');
    await userEvent.click(screen.getByRole('radio', { name: 'FMU', hidden: true }));
    await userEvent.selectOptions(pick('FMU'), 'files/model.fmu');
    await userEvent.click(screen.getByRole('radio', { name: 'Python script', hidden: true }));
    expect(pick('Script').value).toBe('files/plant.py');
    await userEvent.click(screen.getByRole('radio', { name: 'FMU', hidden: true }));
    expect((await saved())?.plant?.source).toEqual({ case: 'fmu', value: 'files/model.fmu' });
  });

  it('takes the program of a PLC as an archive only', async () => {
    open({ runtime: 'openplc' });
    await tab('OpenPLC');
    expect(chooser('Program').accept).toBe('.zip');
    expect(screen.queryByRole('button', { name: 'New script', hidden: true })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit script', hidden: true })).toBeNull();
  });
});
