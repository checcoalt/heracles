import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { durationFromMs } from '@bufbuild/protobuf/wkt';
import { describe, expect, it } from 'vitest';
import {
  Capability,
  EgressMode,
  HardwareMode,
  NodeSchema,
  Runtime,
  VmBoot,
  type Node,
} from './generated/heracles/v1/topology_pb';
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
    runtime: Runtime.OPENPLC,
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
        config: { port: '502', interval: '0.5', timeout: '2' },
        signals: { LIT101: 'hr:0:input:auto:1' },
      },
    ],
    seedFiles: [{ src: 'files/plc.conf', dst: '/etc/plc.conf' }],
    env: ['MODE=demo'],
  }),
  plant: create(NodeSchema, {
    name: 'plant-1',
    runtime: Runtime.PLANT,
    plant: {
      source: { case: 'fmu', value: 'files/tank.fmu' },
      sensors: ['LIT101'],
      actuators: ['MV101'],
      step: durationFromMs(50),
    },
  }),
  controller: create(NodeSchema, {
    name: 'ctl-1',
    runtime: Runtime.CONTROLLER,
    controller: { script: 'files/ctl.py', inputs: ['LIT101'], outputs: ['P101'] },
    gateway: '10.10.0.1',
    resolver: '10.10.0.53',
  }),
  proxy: create(NodeSchema, {
    name: 'px',
    runtime: Runtime.PROXY,
    proxy: { upstream: 'historian', ports: [80, 443] },
  }),
  dns: create(NodeSchema, {
    name: 'ns',
    runtime: Runtime.DNS,
    dns: { records: { 'historian.plant.lan': 'historian.eth1' } },
  }),
  router: create(NodeSchema, {
    name: 'r1',
    runtime: Runtime.NETWORK,
    networkDevice: { router: true, routes: [{ destination: '10.20.0.0/24', via: '10.10.0.2' }], nat: 'eth0' },
  }),
  container: create(NodeSchema, {
    // An actor's traffic leaves through its model proxy only: its egress is none.
    name: 'kali',
    runtime: Runtime.IMAGE,
    image: { source: { case: 'ref', value: 'kalilinux/kali-rolling' } },
    resources: { cpu: 2, memoryMib: 2048 },
    security: {
      capAdd: [Capability.NET_ADMIN],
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
    runtime: Runtime.VM,
    vm: {
      disk: 'zephyr.elf',
      boot: VmBoot.KERNEL,
      kernelArgs: 'console=ttyS0',
      cpu: 1,
      memoryMib: 256,
      initrd: 'initrd.img',
    },
  }),
  hardware: create(NodeSchema, {
    name: 'rpi',
    runtime: Runtime.HARDWARE,
    hardware: { port: 'enp3s0', mode: HardwareMode.PASSTHROUGH },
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
      runtime: Runtime.IMAGE,
      image: { source: { case: 'ref', value: 'nginx' } },
      egress: { mode: EgressMode.INTERNET },
    });
    const cfg = configFromWire(web);
    const out = configured(web, withImage(cfg, { cpu: '1.5' }));
    expect(out.configured).toEqual(['resources']);
    expect(out.resources?.cpu).toBe(1.5);
    expect(out.egress?.mode).toBe(EgressMode.INTERNET);
    expect(out.vm).toBeUndefined();
  });

  it('reads the runner, signals and protocol settings the dialog shows', () => {
    const cfg = configFromWire(NODES.openplc ?? create(NodeSchema));
    expect(cfg.runner).toBe('openplc');
    expect(cfg.inputs).toEqual([{ signal: 'LIT101', at: '%IW0' }]);
    expect(cfg.protocols[0]).toMatchObject({
      protocol: 'modbus_tcp',
      settings: { port: '502', interval: '0.5' },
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
      runtime: Runtime.IMAGE,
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
    for (const mode of [EgressMode.NONE, EgressMode.INTERNET]) {
      const kali = create(NodeSchema, { runtime: Runtime.IMAGE, egress: { mode } });
      const out = configured(kali, withImage(configFromWire(kali), { actor: true }));
      expect(out.egress).toBeUndefined();
      expect(out.configured).toEqual(['actor', 'egress']);
    }
  });

  it('knows the runner of a node with no settings yet, and writes its first', () => {
    const plc = create(NodeSchema, { runtime: Runtime.OPENPLC });
    const cfg = configFromWire(plc);
    expect(cfg.runner).toBe('openplc');
    const out = configured(plc, { ...cfg, openplc: { program: 'plc.st', stepMs: null } });
    expect(out.openplc?.program).toBe('plc.st');
  });

  it('tells a network node with a program of its own from one with rules', () => {
    const own = (n: MessageInitShape<typeof NodeSchema>) =>
      configFromWire(create(NodeSchema, { runtime: Runtime.NETWORK, ...n })).ownProgram;
    expect(own({ script: 'ip link' })).toBe(true);
    expect(own({ cmd: ['sleep', '9'] })).toBe(true);
    expect(own({})).toBe(false);
  });

  it('keeps the located variables that are no signal when the step changes', () => {
    const plc = create(NodeSchema, {
      runtime: Runtime.OPENPLC,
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
