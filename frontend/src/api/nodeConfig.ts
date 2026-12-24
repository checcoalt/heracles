import { clone, create } from '@bufbuild/protobuf';
import type { Duration } from '@bufbuild/protobuf/wkt';
import { durationOf, msOf } from './duration';
import { newDraft } from '../features/nodeTypes/nodeTypeForm';
import type { NodeConfig, RunnerKind } from '../screens/scenarioEditor/config/configTypes';
import {
  ContainerSecuritySchema,
  ControllerSchema,
  DnsConfigSchema,
  HardwareMode,
  HardwareSpecSchema,
  ModelProviderSchema,
  NodeSchema,
  OpenPlcSourceSchema,
  PlantSchema,
  ProtocolBindingSchema,
  ProxyConfigSchema,
  Runtime,
  SeedFileSchema,
  type Node,
} from './generated/heracles/v1/topology_pb';
import { configuredFields } from './configured';
import { networkFromWire, networkToWire } from './networkConfig';
import { imageFromWire, vmFromWire, writeImage, writeVm } from './nodeTypes';
import { same } from './same';

/*
 * A node's configuration, as the configuration dialog edits it, from and to the backend's node.
 * The dialog shows some settings in a simpler form than the backend keeps (a step as
 * milliseconds); writing back starts from the node as it was, so what the dialog does not show is kept.
 */

/** Milliseconds of a step, or null when the node takes the default. */
function stepOf(d: Duration | undefined): number | null {
  return d ? msOf(d) : null;
}

/** Sets a runner's step, unset for the default. */
function setStep(runner: { step?: Duration | undefined }, ms: number | null): void {
  if (ms === null) delete runner.step;
  else runner.step = durationOf(ms);
}

const RUNNERS: Partial<Record<Runtime, RunnerKind>> = {
  [Runtime.OPENPLC]: 'openplc',
  [Runtime.PLANT]: 'plant',
  [Runtime.CONTROLLER]: 'controller',
  [Runtime.PROXY]: 'proxy',
  [Runtime.DNS]: 'dns',
  [Runtime.NETWORK]: 'network',
};

/** A node's configuration as the dialog edits it. */
export function configFromWire(n: Node): NodeConfig {
  const runtime = n.runtime === Runtime.VM ? 'vm' : n.runtime === Runtime.HARDWARE ? 'hardware' : 'container';
  const runner = RUNNERS[n.runtime];
  const sec = n.security;
  const plant = n.plant?.source;
  const io = n.openplc?.io ?? {};
  // A runner's signals, by the side they are on; OpenPLC also places each at a located variable.
  const signals = (inputs: readonly string[], outputs: readonly string[]) => ({
    inputs: inputs.map((signal) => ({ signal, at: io[signal] ?? '' })),
    outputs: outputs.map((signal) => ({ signal, at: io[signal] ?? '' })),
  });
  const sides = n.openplc
    ? signals(n.openplc.inputs, n.openplc.outputs)
    : n.controller
      ? signals(n.controller.inputs, n.controller.outputs)
      : n.plant
        ? // A plant reads its actuators and writes its sensors.
          signals(n.plant.actuators, n.plant.sensors)
        : { inputs: [], outputs: [] };
  return {
    runtime,
    ...(runner && { runner }),
    url: n.url,
    gateway: n.gateway,
    resolver: n.resolver,
    draft: { ...newDraft(runtime === 'vm' ? 'vm' : 'image'), image: imageFromWire(n), vm: vmFromWire(n) },
    seedFiles: n.seedFiles.map((f) => `${f.src} ${f.dst}`),
    usernsMode: sec?.usernsMode ?? '',
    allowNewPrivileges: sec?.allowNewPrivileges ?? false,
    securityOpt: sec?.securityOpt ?? [],
    openplc: { program: n.openplc?.program ?? '', stepMs: stepOf(n.openplc?.step) },
    plant: {
      model: plant?.case ?? 'script',
      file: plant?.value ?? '',
      stepMs: stepOf(n.plant?.step),
    },
    controller: { script: n.controller?.script ?? '', stepMs: stepOf(n.controller?.step) },
    proxy: { upstream: n.proxy?.upstream ?? '', ports: (n.proxy?.ports ?? []).map(String) },
    dns: Object.entries(n.dns?.records ?? {}).map(([name, target]) => ({ name, target })),
    network: networkFromWire(n.networkDevice, runner === 'network'),
    ownProgram: n.script !== '' || (n.cmd.length > 0 && !n.networkDevice),
    hardware: {
      port: n.hardware?.port ?? '',
      mode: n.hardware?.mode === HardwareMode.PASSTHROUGH ? 'passthrough' : 'macvlan',
    },
    ...sides,
    protocols: n.protocols.map((b, i) => ({
      id: String(i),
      protocol: b.protocol,
      role: b.role,
      settings: { ...b.config },
      signals: Object.entries(b.signals).map(([signal, address]) => ({ signal, address })),
    })),
    providers: n.modelProviders.map((p) => ({
      name: p.name,
      model: p.model,
      baseUrl: p.baseUrl,
      key: p.apiKey,
      exportKey: p.exportKey,
      allowHttp: p.allowInsecureHttp,
    })),
  };
}

/** `node` with a configuration written on it, and the fields that makes its own marked configured. */
export function configured(node: Node, cfg: NodeConfig): Node {
  const out = clone(NodeSchema, node);
  applyConfig(out, cfg);
  out.configured = configuredFields(node, out);
  return out;
}

/** Writes onto `node` the parts of a configuration that differ from how it reads: the rest is kept. */
function applyConfig(node: Node, cfg: NodeConfig): void {
  const read = configFromWire(node);
  const edited = (...keys: (keyof NodeConfig)[]) => keys.some((k) => !same(cfg[k], read[k]));
  if (edited('url')) node.url = cfg.url;
  if (edited('gateway')) node.gateway = cfg.gateway;
  if (edited('resolver')) node.resolver = cfg.resolver;

  if (edited('draft')) {
    if (cfg.runtime === 'vm') writeVm(node, cfg.draft.vm);
    else writeImage(node, cfg.draft.image);
  }
  if (edited('usernsMode', 'securityOpt', 'allowNewPrivileges')) {
    node.security ??= create(ContainerSecuritySchema);
    node.security.usernsMode = cfg.usernsMode;
    node.security.securityOpt = [...cfg.securityOpt];
    node.security.allowNewPrivileges = cfg.allowNewPrivileges;
  }

  if (edited('seedFiles'))
    node.seedFiles = cfg.seedFiles.flatMap((line) => {
      const [src = '', dst = ''] = line.trim().split(/\s+/);
      return src ? [create(SeedFileSchema, { src, dst })] : [];
    });

  if (cfg.runner && edited(cfg.runner)) writeRunner(node, cfg, cfg.runner);
  if (cfg.runtime === 'hardware' && edited('hardware')) {
    node.hardware ??= create(HardwareSpecSchema);
    node.hardware.port = cfg.hardware.port;
    node.hardware.mode =
      cfg.hardware.mode === 'passthrough' ? HardwareMode.PASSTHROUGH : HardwareMode.MACVLAN;
  }

  if (edited('protocols'))
    node.protocols = cfg.protocols.map((p) =>
      create(ProtocolBindingSchema, {
        protocol: p.protocol,
        role: p.role,
        config: { ...p.settings },
        signals: Object.fromEntries(p.signals.filter((s) => s.signal).map((s) => [s.signal, s.address])),
      }),
    );
  // Only an actor has providers.
  if (!node.actor) node.modelProviders = [];
  else if (edited('providers'))
    node.modelProviders = cfg.providers.map((p) =>
      create(ModelProviderSchema, {
        name: p.name,
        model: p.model,
        baseUrl: p.baseUrl,
        apiKey: p.key,
        exportKey: p.exportKey,
        allowInsecureHttp: p.allowHttp,
      }),
    );
}

/** Writes the settings of a node's runner; its signals are read from its code, so they stay as they are. */
function writeRunner(node: Node, cfg: NodeConfig, runner: RunnerKind): void {
  switch (runner) {
    case 'openplc':
      node.openplc ??= create(OpenPlcSourceSchema);
      node.openplc.program = cfg.openplc.program;
      setStep(node.openplc, cfg.openplc.stepMs);
      return;
    case 'plant':
      node.plant ??= create(PlantSchema);
      node.plant.source = { case: cfg.plant.model, value: cfg.plant.file };
      setStep(node.plant, cfg.plant.stepMs);
      return;
    case 'controller':
      node.controller ??= create(ControllerSchema);
      node.controller.script = cfg.controller.script;
      setStep(node.controller, cfg.controller.stepMs);
      return;
    case 'proxy':
      node.proxy = create(ProxyConfigSchema, {
        upstream: cfg.proxy.upstream,
        ports: cfg.proxy.ports.map(Number).filter((p) => Number.isInteger(p) && p > 0),
      });
      return;
    case 'dns':
      node.dns = create(DnsConfigSchema, {
        records: Object.fromEntries(cfg.dns.filter((r) => r.name).map((r) => [r.name, r.target])),
      });
      return;
    case 'network':
      node.networkDevice = networkToWire(cfg.network, node.networkDevice);
  }
}
