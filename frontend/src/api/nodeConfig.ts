import { clone, create, equals } from '@bufbuild/protobuf';
import type { Duration } from '@bufbuild/protobuf/wkt';
import { durationOf, msOf } from './duration';
import { fromDraft, toDraft } from '../features/nodeTypes/nodeTypeForm';
import type { NodeConfig, RunnerKind } from '../screens/scenarioEditor/config/configTypes';
import {
  ContainerSecuritySchema,
  ControllerSchema,
  DnsConfigSchema,
  HardwareMode,
  HardwareSpecSchema,
  ModelProviderSchema,
  NodeSchema,
  NodeTypeSchema,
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
import { nodeToWire, typeFromWire } from './nodeTypes';

/*
 * A node's configuration, as the configuration dialog edits it, from and to the backend's node.
 * The dialog shows some settings in a simpler form than the backend keeps (a step as
 * milliseconds); writing back starts from the node as it
 * was, so what the dialog does not show is kept.
 */

/** Milliseconds of a step, or null when the node takes the default. */
function stepOf(d: Duration | undefined): number | null {
  return d ? msOf(d) : null;
}

/** A step to write: unset for the default. */
function stepTo(ms: number | null): Duration | undefined {
  return ms === null ? undefined : durationOf(ms);
}

/** The runner a node's settings make it: the one whose part it carries. */
export function runnerOfNode(n: Node): RunnerKind | undefined {
  if (n.openplc) return 'openplc';
  if (n.plant) return 'plant';
  if (n.controller) return 'controller';
  if (n.proxy) return 'proxy';
  if (n.dns) return 'dns';
  if (n.networkDevice || n.runtime === Runtime.NETWORK) return 'network';
  return undefined;
}

/** A node's configuration as the dialog edits it. */
export function configFromWire(n: Node): NodeConfig {
  const runtime = n.runtime === Runtime.VM ? 'vm' : n.runtime === Runtime.HARDWARE ? 'hardware' : 'container';
  const runner = runtime === 'container' ? runnerOfNode(n) : undefined;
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
    draft: toDraft(typeFromWire(create(NodeTypeSchema, { id: n.name, node: n }))),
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
    network: networkFromWire(n.networkDevice, n.runtime === Runtime.NETWORK || runner === 'network'),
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

/** The node fields the container and VM part of the dialog edits. */
const DRAFT_FIELDS = [
  'image',
  'vm',
  'publishedPorts',
  'binds',
  'actor',
  'cmd',
  'env',
  'egress',
  'resources',
  'security',
] as const;
type DraftField = (typeof DRAFT_FIELDS)[number];

/** A node holding only field `k` of `n`, so two nodes can be compared on that field alone. */
function pick(n: Node, k: DraftField): Node {
  return create(NodeSchema, { [k]: n[k] });
}

/** `node` with a configuration written on it, and the fields that makes its own marked configured. */
export function configured(node: Node, cfg: NodeConfig): Node {
  const out = clone(NodeSchema, node);
  applyConfig(out, cfg);
  out.configured = configuredFields(node, out);
  return out;
}

/**
 * Writes a configuration onto `node`, the node as it was: what the dialog shows is replaced and what
 * it does not show is kept.
 */
export function applyConfig(node: Node, cfg: NodeConfig): void {
  // Each part is written only when it differs from how the node reads: the dialog shows some
  // settings in a simpler form, and writing an unchanged part back would spell out its defaults.
  const original = clone(NodeSchema, node);
  const read = configFromWire(original);
  const edited = (k: keyof NodeConfig) => JSON.stringify(cfg[k]) !== JSON.stringify(read[k]);
  if (edited('url')) node.url = cfg.url;
  if (edited('gateway')) node.gateway = cfg.gateway;
  if (edited('resolver')) node.resolver = cfg.resolver;

  // The container or VM part, through the same mapping as My nodes.
  const asRead = nodeToWire(fromDraft(read.draft, { revision: '' }), original);
  const built = nodeToWire(fromDraft(cfg.draft, { revision: '' }), original);
  const changed = (k: DraftField) => !equals(NodeSchema, pick(asRead, k), pick(built, k));
  for (const k of DRAFT_FIELDS) if (changed(k)) Object.assign(node, { [k]: built[k] });
  const had = node.security;
  if (edited('usernsMode') || edited('securityOpt') || edited('allowNewPrivileges')) {
    const security = had ? clone(ContainerSecuritySchema, had) : create(ContainerSecuritySchema);
    security.usernsMode = cfg.usernsMode;
    security.securityOpt = [...cfg.securityOpt];
    security.allowNewPrivileges = cfg.allowNewPrivileges;
    node.security = security;
  }

  if (edited('seedFiles'))
    node.seedFiles = cfg.seedFiles.flatMap((line) => {
      const [src = '', dst = ''] = line.trim().split(/\s+/);
      return src ? [create(SeedFileSchema, { src, dst })] : [];
    });

  const names = (list: readonly { signal: string }[]) => list.map((x) => x.signal).filter(Boolean);
  const signalsEdited = edited('inputs') || edited('outputs');
  if ((cfg.runner === 'openplc' || node.openplc) && (edited('openplc') || signalsEdited)) {
    const o = node.openplc ?? create(OpenPlcSourceSchema);
    o.program = cfg.openplc.program;
    o.step = stepTo(cfg.openplc.stepMs);
    o.inputs = names(cfg.inputs);
    o.outputs = names(cfg.outputs);
    o.io = Object.fromEntries(
      [...cfg.inputs, ...cfg.outputs].filter((x) => x.signal && x.at).map((x) => [x.signal, x.at]),
    );
    node.openplc = o;
  }
  if ((cfg.runner === 'plant' || node.plant) && (edited('plant') || signalsEdited)) {
    const p = node.plant ?? create(PlantSchema);
    p.source = { case: cfg.plant.model, value: cfg.plant.file };
    p.step = stepTo(cfg.plant.stepMs);
    p.actuators = names(cfg.inputs);
    p.sensors = names(cfg.outputs);
    node.plant = p;
  }
  if ((cfg.runner === 'controller' || node.controller) && (edited('controller') || signalsEdited)) {
    const c = node.controller ?? create(ControllerSchema);
    c.script = cfg.controller.script;
    c.step = stepTo(cfg.controller.stepMs);
    c.inputs = names(cfg.inputs);
    c.outputs = names(cfg.outputs);
    node.controller = c;
  }
  if ((cfg.runner === 'proxy' || node.proxy) && edited('proxy'))
    node.proxy = create(ProxyConfigSchema, {
      upstream: cfg.proxy.upstream,
      ports: cfg.proxy.ports.map(Number).filter((p) => Number.isInteger(p) && p > 0),
    });
  if ((cfg.runner === 'dns' || node.dns) && edited('dns'))
    node.dns = create(DnsConfigSchema, {
      records: Object.fromEntries(cfg.dns.filter((r) => r.name).map((r) => [r.name, r.target])),
    });
  if ((cfg.runner === 'network' || node.networkDevice) && edited('network'))
    node.networkDevice = networkToWire(cfg.network, node.networkDevice);
  if (cfg.runtime === 'hardware' && edited('hardware')) {
    const h = node.hardware ? clone(HardwareSpecSchema, node.hardware) : create(HardwareSpecSchema);
    h.port = cfg.hardware.port;
    h.mode = cfg.hardware.mode === 'passthrough' ? HardwareMode.PASSTHROUGH : HardwareMode.MACVLAN;
    node.hardware = h;
  }

  node.protocols = cfg.protocols.map((p) =>
    create(ProtocolBindingSchema, {
      protocol: p.protocol,
      role: p.role,
      config: { ...p.settings },
      signals: Object.fromEntries(p.signals.filter((s) => s.signal).map((s) => [s.signal, s.address])),
    }),
  );

  const providers = new Map(node.modelProviders.map((p) => [p.name, p]));
  node.modelProviders = cfg.providers.map((p) => {
    const kept = providers.get(p.name);
    if (kept && JSON.stringify(read.providers.find((r) => r.name === p.name)) === JSON.stringify(p))
      return kept;
    return create(ModelProviderSchema, {
      name: p.name,
      model: p.model,
      baseUrl: p.baseUrl,
      apiKey: p.key,
      exportKey: p.exportKey,
      allowInsecureHttp: p.allowHttp,
    });
  });
}
