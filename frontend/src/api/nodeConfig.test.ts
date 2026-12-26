import { create } from '@bufbuild/protobuf';
import { durationFromMs } from '@bufbuild/protobuf/wkt';
import { describe, expect, it } from 'vitest';
import { NodeSchema, type Node } from './generated/heracles/v1/topology_pb';
import type { ImageSpec } from '../features/nodeTypes/types';
import type { NodeConfig } from '../screens/scenarioEditor/config/configTypes';
import { configFromWire, configured } from './nodeConfig';

/** Reads a node's configuration and writes it back unchanged. */
function roundTrip(n: Node): Node {
  return configured(n, configFromWire(n));
}

const NODES: Record<string, Node> = {
  openplc: create(NodeSchema, {
    name: 'plc-1',
    type: 'openplc',
    runtime: 'openplc',
    openplc: {
      program: 'swat.st',
      io: { LIT101: '%IW0', MV101: '%QX0.0' },
      inputs: ['LIT101'],
      outputs: ['MV101'],
      step: durationFromMs(100),
    },
    protocols: [
      {
        protocol: 'modbus_tcp',
        role: 'server',
        config: { port: '502', byte_order: 'big', timeout: '2' },
        signals: { LIT101: 'hr:0:input:auto:1' },
      },
    ],
    binds: ['files/plc.conf:/etc/plc.conf:copy', '/srv/data:/data:rw'],
    env: ['MODE=demo'],
  }),
  plant: create(NodeSchema, {
    name: 'plant-1',
    runtime: 'plant',
    plant: {
      source: { case: 'fmu', value: 'files/tank.fmu' },
      sensors: ['LIT101'],
      actuators: ['MV101'],
      step: durationFromMs(50),
    },
  }),
  controller: create(NodeSchema, {
    name: 'ctl-1',
    runtime: 'controller',
    controller: { script: 'files/ctl.py' },
    gateway: '10.10.0.1',
    resolver: '10.10.0.53',
  }),
  proxy: create(NodeSchema, {
    name: 'px',
    runtime: 'proxy',
    proxy: { upstream: 'historian', ports: [80, 443] },
  }),
  dns: create(NodeSchema, {
    name: 'ns',
    runtime: 'dns',
    dns: { records: { 'historian.plant.lan': 'historian.eth1' } },
  }),
  router: create(NodeSchema, {
    name: 'r1',
    runtime: 'network',
    networkDevice: {
      mode: 'router',
      routes: [{ destination: '10.20.0.0/24', via: '10.10.0.2' }],
      nat: 'eth0',
    },
  }),
  container: create(NodeSchema, {
    // An actor's traffic leaves through its model proxy only: its egress is none.
    name: 'kali',
    runtime: 'image',
    image: { source: { case: 'ref', value: 'kalilinux/kali-rolling' } },
    resources: { cpu: 2, memoryMib: 2048 },
    security: {
      capAdd: ['NET_ADMIN'],
      usernsMode: 'host',
      securityOpt: ['seccomp=unconfined'],
      allowNewPrivileges: true,
    },
    actor: true,
    modelProviders: [
      {
        name: 'ollama',
        baseUrl: 'http://localhost:11434/v1',
        model: 'gpt-oss',
        apiKey: '[REDACTED]',
        allowInsecureHttp: true,
      },
    ],
    url: 'http://{ip}:8080',
  }),
  vm: create(NodeSchema, {
    name: 'hmi-1',
    runtime: 'vm',
    vm: {
      disk: 'zephyr.elf',
      boot: 'kernel',
      kernelArgs: 'console=ttyS0',
      cpu: 1,
      memoryMib: 256,
      initrd: 'initrd.img',
    },
  }),
  hardware: create(NodeSchema, {
    name: 'rpi',
    runtime: 'hardware',
    hardware: { port: 'enp3s0', mode: 'passthrough' },
  }),
};

/** The configuration with these container settings changed. */
function withImage(cfg: NodeConfig, image: Partial<ImageSpec>): NodeConfig {
  return { ...cfg, draft: { ...cfg.draft, image: { ...cfg.draft.image, ...image } } };
}

describe('configFromWire and configured', () => {
  for (const [kind, n] of Object.entries(NODES))
    it(`give back a ${kind} node unchanged`, () => {
      expect(roundTrip(n)).toEqual(n);
    });

  it('writes the container part the dialog changed, and only that', () => {
    const web = create(NodeSchema, {
      name: 'web',
      runtime: 'image',
      image: { source: { case: 'ref', value: 'nginx' } },
      egress: { mode: 'internet' },
    });
    const cfg = configFromWire(web);
    const out = configured(web, withImage(cfg, { cpu: '1.5' }));
    expect(out.configured).toEqual(['resources']);
    expect(out.resources?.cpu).toBe(1.5);
    expect(out.egress?.mode).toBe('internet');
    expect(out.vm).toBeUndefined();
  });

  it('reads the runner and protocol settings the dialog shows', () => {
    const cfg = configFromWire(NODES.openplc ?? create(NodeSchema));
    expect(cfg.runner).toBe('openplc');
    expect(cfg.protocols[0]).toMatchObject({
      protocol: 'modbus_tcp',
      settings: { port: '502', byte_order: 'big' },
    });
    expect(cfg.openplc.stepMs).toBe(100);
  });

  it.each(['server', 'slave', 'master', 'publisher', 'subscriber', 'outstation', 'broker', 'client'])(
    'keeps the role %s and every other setting when one changes',
    (role) => {
      const plc = create(NodeSchema, {
        protocols: [{ protocol: 'x', role, config: { port: '502', host: 'h' }, signals: { a: 'hr:0' } }],
      });
      const cfg = configFromWire(plc);
      const protocols = cfg.protocols.map((p) => ({ ...p, settings: { ...p.settings, port: '1502' } }));
      expect(configured(plc, { ...cfg, protocols }).protocols[0]).toMatchObject({
        role,
        config: { port: '1502', host: 'h' },
        signals: { a: 'hr:0' },
      });
    },
  );

  it('stores a key typed in', () => {
    const kali = NODES.container ?? create(NodeSchema);
    const actor = configFromWire(kali);
    const saved = configured(kali, {
      ...actor,
      providers: actor.providers.map((p) => ({ ...p, key: 'sk-new' })),
    });
    expect(saved.modelProviders[0]?.apiKey).toBe('sk-new');
  });

  it('saves the variables, command and limits of a node on a package image, and keeps its user', () => {
    const kali = create(NodeSchema, {
      runtime: 'image',
      image: { source: { case: 'packages', value: { base: 'debian', apt: ['nmap'] } } },
      env: ['A=1'],
      security: { user: 'op' },
    });
    const out = configured(
      kali,
      withImage(configFromWire(kali), { env: ['A=2'], cmd: ['sleep', '9'], pidsLimit: 64 }),
    );
    expect(out).toMatchObject({
      image: kali.image,
      env: ['A=2'],
      cmd: ['sleep', '9'],
      security: { user: 'op', pidsLimit: 64n },
      configured: ['cmd', 'env', 'security'],
    });
  });

  it('leaves an actor without an egress of its own, whatever it had', () => {
    for (const mode of ['none', 'internet']) {
      const kali = create(NodeSchema, { runtime: 'image', egress: { mode } });
      const out = configured(kali, withImage(configFromWire(kali), { actor: true }));
      expect(out.egress).toBeUndefined();
      expect(out.configured).toEqual(['actor', 'egress']);
    }
  });

  it('writes the signals of a real device, and none for a model that declares its own', () => {
    const plant = create(NodeSchema, {
      runtime: 'plant',
      plant: { source: { case: 'device', value: 'mcu-a' }, sensors: ['level'] },
    });
    const cfg = configFromWire(plant);
    expect(cfg.plant).toMatchObject({ model: 'device', sensors: ['level'], actuators: [] });
    const own = configured(plant, { ...cfg, plant: { ...cfg.plant, actuators: ['valve'] } });
    expect(own.plant).toMatchObject({ sensors: ['level'], actuators: ['valve'] });
    expect(own.configured).toEqual(['plant']);
    const files = { ...cfg.plant.files, script: 'files/plant.py' };
    const script = configured(plant, { ...cfg, plant: { ...cfg.plant, model: 'script', files } });
    expect(script.plant).toMatchObject({
      source: { case: 'script', value: 'files/plant.py' },
      sensors: [],
      actuators: [],
    });
  });

  it('adds packages to the image of a plant, and takes the image away with the last one', () => {
    const plant = create(NodeSchema, { runtime: 'plant' });
    const added = configured(plant, withImage(configFromWire(plant), { pip: ['numpy'] }));
    expect(added.image?.source).toMatchObject({ case: 'packages', value: { base: '', pip: ['numpy'] } });
    expect(added.configured).toEqual(['image']);
    const none = configured(added, withImage(configFromWire(added), { pip: [] }));
    expect(none.image).toBeUndefined();
  });

  it('writes the model providers in the order they are tried', () => {
    const actor = create(NodeSchema, {
      runtime: 'image',
      actor: true,
      modelProviders: [{ name: 'a' }, { name: 'b' }],
    });
    const cfg = configFromWire(actor);
    const out = configured(actor, { ...cfg, providers: cfg.providers.toReversed() });
    expect(out.modelProviders.map((p) => p.name)).toEqual(['b', 'a']);
  });

  it('knows the runner of a node with no settings yet, and writes its first', () => {
    const plc = create(NodeSchema, { runtime: 'openplc' });
    const cfg = configFromWire(plc);
    expect(cfg.runner).toBe('openplc');
    const out = configured(plc, { ...cfg, openplc: { program: 'plc.st', stepMs: null } });
    expect(out.openplc?.program).toBe('plc.st');
  });

  it('keeps the located variables that are no signal when the step changes', () => {
    const plc = create(NodeSchema, {
      runtime: 'openplc',
      openplc: { program: 'a.st', io: { L: '%IW0', SP: '%MW0' }, inputs: ['L'] },
    });
    const cfg = configFromWire(plc);
    const out = configured(plc, { ...cfg, openplc: { ...cfg.openplc, stepMs: 50 } });
    expect(out.openplc).toMatchObject({ io: { L: '%IW0', SP: '%MW0' }, inputs: ['L'] });
    expect(out.openplc?.step?.nanos).toBe(50_000_000);
  });

  it('drops the model providers of a node that is no longer an actor', () => {
    const kali = NODES.container ?? create(NodeSchema);
    const out = configured(kali, withImage(configFromWire(kali), { actor: false }));
    expect(out.modelProviders).toEqual([]);
    expect(out.configured).toEqual(['actor', 'model_providers']);
  });

  it('drops the initrd of a guest that no longer boots a kernel', () => {
    const vm = NODES.vm ?? create(NodeSchema);
    const cfg = configFromWire(vm);
    const draft = { ...cfg.draft, vm: { ...cfg.draft.vm, boot: 'disk' as const } };
    expect(configured(vm, { ...cfg, draft }).vm?.initrd).toBe('');
  });
});
