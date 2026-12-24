import { describe, expect, it } from 'vitest';
import { signalWires } from '../canvas/editorData';
import { SAMPLE_MODEL } from '../canvas/sampleModel';
import { renameNode } from '../canvas/rename';
import { checkNode, summaryRows, tabOfKey, tabsFor } from './nodeConfig';
import { sampleConfig } from './sampleConfig';
import { PLANT } from '../topology/sampleTopology';
import { busTaps } from '../topology/wiring';

const plc = SAMPLE_MODEL.nodes.find((n) => n.node.type === 'OpenPLC')?.node;
if (!plc) throw new Error('the sample has no OpenPLC');

describe('nodeConfig', () => {
  it('orders the tabs', () => {
    const cfg = sampleConfig(plc);
    expect(tabsFor(cfg)).toEqual([
      'overview',
      'interfaces',
      'container',
      'security',
      'openplc',
      'signals',
      'protocols',
    ]);
    expect(tabsFor({ ...cfg, runtime: 'vm' })).toEqual(['overview', 'interfaces', 'vm']);
    expect(
      tabsFor({ ...cfg, draft: { ...cfg.draft, image: { ...cfg.draft.image, actor: true } } }),
    ).toContain('actor');
  });

  it('puts each field key in its tab', () => {
    expect(tabOfKey('image.cpu')).toBe('container');
    expect(tabOfKey('image.capAdd.0')).toBe('security');
    expect(tabOfKey('vm.disk')).toBe('vm');
    expect(tabOfKey('iface.1.address')).toBe('interfaces');
    expect(tabOfKey('provider.0.baseUrl')).toBe('actor');
  });

  it('checks the name, the addresses and the providers', () => {
    const cfg = sampleConfig(plc);
    expect(checkNode('plc-1', plc.interfaces, cfg, new Set(['sw-1']), [])).toEqual({});
    expect(checkNode('sw-1', plc.interfaces, cfg, new Set(['sw-1']), []).name).toBe(
      'A node is already named sw-1.',
    );
    expect(checkNode('Plc 1', [], cfg, new Set(), []).name).toMatch(/lowercase/);
    const bad = [
      {
        ...plc.interfaces[0],
        name: 'eth1',
        medium: 'ethernet' as const,
        edge: 'top' as const,
        address: '10.0.0.1',
      },
    ];
    expect(checkNode('plc-1', bad, cfg, new Set(), [])['iface.0.address']).toMatch(/prefix/);
    const http = {
      ...cfg,
      providers: [
        { name: 'local', model: 'm', baseUrl: 'http://x', key: '', exportKey: false, allowHttp: false },
      ],
    };
    expect(checkNode('plc-1', [], http, new Set(), [])['provider.0.baseUrl']).toMatch(/https/);
    expect(
      checkNode(
        'plc-1',
        [],
        { ...http, providers: [{ ...http.providers[0], allowHttp: true } as (typeof http.providers)[0]] },
        new Set(),
        [],
      ),
    ).toEqual({});
  });

  it('summarizes only what is set', () => {
    const cfg = { ...sampleConfig(plc), openplc: { program: 'plc/plc1.st', stepMs: 100 } };
    const rows = summaryRows(plc.interfaces, cfg, () => undefined, []);
    expect(rows.find((r) => r.tab === 'openplc')?.text).toBe('plc/plc1.st, step 100 ms');
    expect(rows.some((r) => r.tab === 'container')).toBe(false);
  });
});

describe('renameNode', () => {
  it('renames a node in its links, the signals of its peers and the bus taps', () => {
    const after = renameNode(SAMPLE_MODEL, 'plc-1', 'plc-9');
    expect(after.nodes.some((n) => n.node.name === 'plc-9')).toBe(true);
    expect(after.links.some((l) => l.a.node === 'plc-1' || l.b.node === 'plc-1')).toBe(false);
    expect(busTaps(after.nodes, 'can-a').map((t) => t.node)).toEqual(['plc-9', 'ecu-1']);
    const withPlant = { ...SAMPLE_MODEL, nodes: [...SAMPLE_MODEL.nodes, { node: PLANT, x: 0, y: 0 }] };
    expect(signalWires(renameNode(withPlant, 'plc-1', 'plc-9'))).toContainEqual({
      from: 'plant-1',
      to: 'plc-9',
      count: 3,
    });
  });
});
