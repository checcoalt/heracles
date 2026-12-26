import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { NodeSchema, type NetworkDeviceConfigSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { describe, expect, it } from 'vitest';
import { SAMPLE_MODEL } from '../canvas/sampleModel';
import { renameNode } from '../canvas/rename';
import { checkNode, summaryRows, tabOfKey, tabsFor } from './nodeConfig';
import { configFromWire } from '../../../api/nodeConfig';
import { busTaps } from '../topology/wiring';

const plc = SAMPLE_MODEL.nodes.find((n) => n.node.type === 'OpenPLC')?.node;
if (!plc) throw new Error('the sample has no OpenPLC');

describe('nodeConfig', () => {
  it('orders the tabs', () => {
    const cfg = configFromWire(plc.wire);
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

  it('has no rules to set for a network node with a program of its own', () => {
    const node = (init: MessageInitShape<typeof NodeSchema>) =>
      configFromWire(create(NodeSchema, { runtime: 'network', ...init }));
    expect(tabsFor(node({ networkDevice: { mode: 'switch' } }))).toContain('network');
    const own = node({ script: 'files/sw.sh' });
    expect(tabsFor(own)).not.toContain('network');
    expect(summaryRows([], own, () => undefined, [])).toEqual([]);
  });

  it('sums up a network device by its mode, whatever it sets', () => {
    const summary = (networkDevice: MessageInitShape<typeof NetworkDeviceConfigSchema>) =>
      summaryRows(
        [],
        configFromWire(create(NodeSchema, { runtime: 'network', networkDevice })),
        () => undefined,
        [],
      );
    expect(summary({ mode: 'switch' })).toEqual([{ tab: 'network', text: 'switch' }]);
    expect(
      summary({ mode: 'firewall', nat: 'eth0', routes: [{ destination: '10.1.0.0/16', via: '10.0.0.1' }] }),
    ).toEqual([{ tab: 'network', text: 'firewall, static, NAT out of eth0' }]);
  });

  it('takes a gateway on a proxy', () => {
    const cfg = configFromWire(
      create(NodeSchema, {
        runtime: 'proxy',
        gateway: '10.30.0.1',
        proxy: { upstream: 'github.com', ports: [443] },
      }),
    );
    const eth1 = { name: 'eth1', medium: 'ethernet', edge: 'top', address: '10.30.0.20/24' } as const;
    expect(checkNode('a', [eth1], cfg, new Set(), [])).toEqual({});
  });

  it('checks what a proxy and a DNS server need', () => {
    const cfg = configFromWire(create(NodeSchema, { runtime: 'proxy' }));
    expect(Object.keys(checkNode('a', [], cfg, new Set(), []))).toEqual(['proxy.upstream', 'proxy.ports']);
    const set = { ...cfg, proxy: { upstream: 'h', ports: ['443', 'x'] } };
    expect(Object.keys(checkNode('a', [], set, new Set(), []))).toEqual(['proxy.ports.1']);
    expect(tabOfKey('proxy.ports.1')).toBe('proxy');
    const dns = configFromWire(create(NodeSchema, { runtime: 'dns', dns: { records: { a: '' } } }));
    expect(Object.keys(checkNode('a', [], dns, new Set(), []))).toEqual(['dns.0.target']);
    expect(tabOfKey('dns.0.target')).toBe('dns');
  });

  it('puts each field key in its tab', () => {
    expect(tabOfKey('image.cpu')).toBe('container');
    expect(tabOfKey('image.capAdd.0')).toBe('security');
    expect(tabOfKey('vm.disk')).toBe('vm');
    expect(tabOfKey('iface.1.address')).toBe('interfaces');
    expect(tabOfKey('provider.0.baseUrl')).toBe('actor');
  });

  it('checks the name, the addresses and the providers', () => {
    const cfg = configFromWire(plc.wire);
    expect(checkNode('plc-1', plc.interfaces, cfg, new Set(['sw-1']), [])).toEqual({});
    expect(checkNode('sw-1', plc.interfaces, cfg, new Set(['sw-1']), []).name).toBe(
      'A node is already named sw-1.',
    );
    expect(checkNode('Plc 1', [], cfg, new Set(), []).name).toMatch(/letter or a digit/);
    for (const name of ['PLC_1', 'my_box-1', 'a.b'])
      expect(checkNode(name, [], cfg, new Set(), [])).toEqual({});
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
    const iface = (name: string, address: string) =>
      checkNode('a', [{ name, medium: 'ethernet', edge: 'top', address }], cfg, new Set(), []);
    expect(iface('wlan-ap', '10.0.0.11/24')).toEqual({});
    expect(Object.keys(iface('eth1', 'fd00::11/64'))).toEqual(['iface.0.address']);
    expect(Object.keys(iface('an-interface-too', '10.0.0.300/24'))).toEqual([
      'iface.0.name',
      'iface.0.address',
    ]);
    expect(iface('htx-1', '')['iface.0.name']).toMatch(/uses this name/);
    const eth = { name: 'eth1', medium: 'ethernet' as const, edge: 'top' as const, address: '10.0.0.5/24' };
    const mac = (m: string) => checkNode('a', [{ ...eth, mac: m }], cfg, new Set(), [])['iface.0.mac'];
    expect(mac('02:42:0a:0a:00:0b')).toBeUndefined();
    expect(mac('zz')).toMatch(/unicast/);
    expect(mac('01:42:0a:0a:00:0b')).toMatch(/unicast/);
    const gateway = (g: string) => checkNode('a', [eth], { ...cfg, gateway: g }, new Set(), []).gateway;
    expect(gateway('10.0.0.1')).toBeUndefined();
    expect(gateway('10.0.1.1')).toMatch(/subnet/);
    expect(gateway('fd00::1')).toMatch(/IPv4 address/);
    expect(checkNode('a', [], { ...cfg, gateway: '10.0.0.999' }, new Set(), []).gateway).toMatch(
      /IPv4 address/,
    );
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

  it('asks for what a DNS record or a mapped signal lacks, and refuses a name given twice', () => {
    const cfg = configFromWire(plc.wire);
    const dns = [
      { name: 'a.lan', target: '10.0.0.1' },
      { name: 'a.lan', target: '' },
      { name: '', target: '10.0.0.2' },
      { name: '', target: '' },
    ];
    expect(checkNode('ns', [], { ...cfg, runner: 'dns', dns }, new Set(), [])).toEqual({
      'dns.1.name': 'Another row has this value.',
      'dns.1.target': 'Enter what the name resolves to.',
      'dns.2.name': 'Enter the name.',
    });
    const signals = [
      { signal: 'LIT101', address: 'hr:0' },
      { signal: '', address: 'hr:1' },
      { signal: 'LIT101', address: 'hr:2' },
    ];
    const protocols = [{ id: '0', protocol: 'x', role: 'server', settings: {}, signals }];
    expect(checkNode('plc', [], { ...cfg, protocols }, new Set(), [])).toEqual({
      'protocol.0.signals.1.signal': 'Enter the signal.',
      'protocol.0.signals.2.signal': 'Another row has this value.',
    });
  });

  it('summarizes only what is set', () => {
    const cfg = { ...configFromWire(plc.wire), openplc: { program: 'files/plc/plc1.st', stepMs: 100 } };
    const rows = summaryRows(plc.interfaces, cfg, () => undefined, []);
    expect(rows.find((r) => r.tab === 'openplc')?.text).toBe('files/plc/plc1.st, step 100 ms');
    expect(rows.some((r) => r.tab === 'container')).toBe(false);
  });
});

describe('renameNode', () => {
  it('renames a node in its links and the bus taps', () => {
    const after = renameNode(SAMPLE_MODEL, 'plc-1', 'plc-9');
    expect(after.nodes.some((n) => n.node.name === 'plc-9')).toBe(true);
    expect(after.links.some((l) => l.a.node === 'plc-1' || l.b.node === 'plc-1')).toBe(false);
    expect(busTaps(after.nodes, 'can-a').map((t) => t.node)).toEqual(['plc-9', 'ecu-1']);
  });
});
