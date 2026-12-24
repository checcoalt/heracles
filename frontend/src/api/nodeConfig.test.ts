import { clone, create } from '@bufbuild/protobuf';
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
import { applyConfig, configFromWire } from './nodeConfig';

/** Reads a node's configuration and writes it back unchanged. */
function roundTrip(n: Node): Node {
  const out = clone(NodeSchema, n);
  applyConfig(out, configFromWire(n));
  return out;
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

describe('configFromWire and applyConfig', () => {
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
    const out = clone(NodeSchema, web);
    applyConfig(out, { ...cfg, draft: { ...cfg.draft, image: { ...cfg.draft.image, cpu: '1.5' } } });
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
      applyConfig(plc, { ...cfg, protocols });
      expect(plc.protocols[0]).toMatchObject({
        role,
        config: { port: '1502', host: 'h' },
        signals: { a: 'hr:0' },
      });
    },
  );

  it('stores a key typed in', () => {
    const kali = clone(NodeSchema, NODES.container ?? create(NodeSchema));
    const actor = configFromWire(kali);
    applyConfig(kali, { ...actor, providers: actor.providers.map((p) => ({ ...p, key: 'sk-new' })) });
    expect(kali.modelProviders[0]?.apiKey).toBe('sk-new');
  });
});
