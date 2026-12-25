import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it } from 'vitest';
import {
  Dependency,
  DependencyUnavailableSchema,
  EventKind,
  EventLevel,
  EventSchema,
  NodeMetricsSchema,
  NodeStatusSchema,
  ProblemTargetKind,
  ScenarioProblemSchema,
  SnapshotInfoSchema,
} from './generated/heracles/v1/control_pb';
import {
  lineFromEvent,
  logTime,
  nodeStateFromWire,
  phaseFromWire,
  problemFromWire,
  runError,
  runtimeInfo,
  snapshotFromWire,
  startedNode,
  uptime,
} from './run';

describe('phaseFromWire', () => {
  it('keeps a known phase and reads an unknown one as stopped', () => {
    expect(phaseFromWire('paused')).toBe('paused');
    expect(phaseFromWire('')).toBe('stopped');
    expect(phaseFromWire('exploding')).toBe('stopped');
  });
});

describe('logTime', () => {
  it('pads hours, minutes, seconds and milliseconds', () => {
    expect(logTime(new Date(2026, 11, 16, 4, 5, 6, 7))).toBe('04:05:06.007');
  });
});

describe('lineFromEvent', () => {
  const at = new Date(2026, 11, 16, 14, 2, 11, 204);

  it('keeps the level, component, message and attributes in order', () => {
    const line = lineFromEvent(
      create(EventSchema, {
        kind: EventKind.INFO,
        level: EventLevel.DEBUG,
        component: 'orchestration',
        message: 'plan ready',
        time: timestampFromDate(at),
        attrs: [
          { key: 'networks', value: '1' },
          { key: 'nodes', value: '6' },
        ],
      }),
    );
    expect(line).toEqual({
      time: '14:02:11.204',
      level: 'debug',
      component: 'orchestration',
      message: 'plan ready',
      attrs: { networks: '1', nodes: '6' },
    });
    expect(Object.keys(line.attrs ?? {})).toEqual(['networks', 'nodes']);
  });

  it('reads the severity from the kind when no log record produced the event', () => {
    const of = (kind: EventKind) => lineFromEvent(create(EventSchema, { kind, message: 'm' })).level;
    expect(of(EventKind.ERROR)).toBe('error');
    expect(of(EventKind.WARNING)).toBe('warn');
    expect(of(EventKind.INFO)).toBe('info');
    expect(of(EventKind.UNSPECIFIED)).toBe('info');
  });

  it('leaves out an empty component and an unset time', () => {
    const line = lineFromEvent(create(EventSchema, { level: EventLevel.TRACE, message: 'm' }));
    expect(line).toEqual({ time: '', level: 'trace', message: 'm', attrs: {} });
  });
});

describe('startedNode', () => {
  it('names the node of a "node X started" line only', () => {
    expect(startedNode({ time: '', level: 'info', message: 'node plc-1 started' })).toBe('plc-1');
    expect(startedNode({ time: '', level: 'info', message: 'node plc-1 started late' })).toBeUndefined();
    expect(startedNode({ time: '', level: 'info', message: 'deploying nodes' })).toBeUndefined();
  });
});

describe('problemFromWire', () => {
  it('maps the target kind and the section to the tab that fixes it', () => {
    expect(
      problemFromWire(
        create(ScenarioProblemSchema, {
          code: 'plant_without_io',
          target: { kind: ProblemTargetKind.NODE, name: 'plant-1' },
          section: 'plant',
          message: 'plant-1 has no sensor or actuator.',
          remedy: 'Add one in its Plant section.',
        }),
      ),
    ).toEqual({
      code: 'plant_without_io',
      target: { kind: 'node', name: 'plant-1' },
      section: 'Plant',
      problem: 'plant-1 has no sensor or actuator.',
      remedy: 'Add one in its Plant section.',
    });
    const general = problemFromWire(
      create(ScenarioProblemSchema, {
        target: { kind: ProblemTargetKind.BUS, name: 'can-a' },
        section: 'general',
      }),
    );
    expect(general.section).toBe('Overview');
    const port = create(ScenarioProblemSchema, { code: 'host_port_taken', section: 'container' });
    expect(problemFromWire(port).section).toBe('Container');
    expect(general.target.kind).toBe('bus');
  });

  it('gives no section for one without a tab, and the AI actor tab for the actor', () => {
    const at = (code: string, section: string) =>
      problemFromWire(
        create(ScenarioProblemSchema, { code, section, target: { kind: ProblemTargetKind.NODE, name: 'n' } }),
      );
    expect(at('secret_unset', 'secrets').section).toBeUndefined();
    expect(at('actor_without_model_proxy', 'actor').section).toBe('AI actor');
    expect(at('hardware_missing', 'general').target).toEqual({ kind: 'node', name: 'n' });
  });

  it('leads an unset secret to the tab, and the interface, that holds its field', () => {
    const unset = (field: string) =>
      problemFromWire(
        create(ScenarioProblemSchema, {
          code: 'secret_unset',
          target: { kind: ProblemTargetKind.NODE, name: 'ap-1', field },
          section: 'secrets',
        }),
      );
    expect(unset('Interfaces[Name=wlan0].Radio.Security.Passphrase')).toMatchObject({
      section: 'Interfaces',
      iface: 'wlan0',
    });
    expect(unset('NetworkDevice.VPN.PrivateKey').section).toBe('Network');
    expect(unset('Env[TOKEN#0]').section).toBe('Container');
    expect(unset('ModelProviders[Name=groq].APIKey').section).toBe('AI actor');
    expect(unset('Protocols[mqtt/client#0].Config[password]').section).toBe('Protocols');
    expect(unset('Unknown.Field').section).toBeUndefined();
  });
});

describe('snapshotFromWire', () => {
  it('turns the time into a Date and the size into a number; no time is the epoch', () => {
    const at = new Date('2026-12-16T10:00:00Z');
    expect(
      snapshotFromWire(
        create(SnapshotInfoSchema, { name: 'clean', taken: timestampFromDate(at), sizeBytes: 2048n }),
      ),
    ).toEqual({ name: 'clean', taken: at, sizeBytes: 2048 });
    expect(snapshotFromWire(create(SnapshotInfoSchema, { name: 'x' })).taken.getTime()).toBe(0);
  });
});

describe('uptime', () => {
  it('reads seconds, minutes, then hours and minutes', () => {
    expect(uptime(42)).toBe('Up 42s');
    expect(uptime(185)).toBe('Up 3 min');
    expect(uptime(2 * 3600 + 5 * 60)).toBe('Up 2 h 05 min');
  });
});

describe('runtimeInfo', () => {
  const node = nodeStateFromWire(
    create(NodeStatusSchema, {
      name: 'plc-1',
      image: 'openplc:3',
      state: 'running',
      ip: '10.0.0.2',
      health: 'healthy',
    }),
  );
  const metrics = create(NodeMetricsSchema, {
    cpuPercent: 12.5,
    memBytes: 64n * 1024n * 1024n,
    memLimitBytes: 256n * 1024n * 1024n,
    uptimeSeconds: 90n,
  });

  it('shows the state, the facts and the usage of a running node', () => {
    expect(runtimeInfo(node, false, metrics)).toEqual({
      state: 'Running',
      since: 'Up 1 min',
      facts: [
        ['Address', '10.0.0.2'],
        ['Image', 'openplc:3'],
        ['Health', 'healthy'],
      ],
      cpuPercent: 12.5,
      memoryMib: 64,
      memoryLimitMib: 256,
    });
  });

  it('shows a paused scenario as paused, with no uptime', () => {
    const info = runtimeInfo(node, true, metrics);
    expect(info.state).toBe('Paused');
    expect(info.since).toBeUndefined();
  });

  it('names the exit code of an exited node and leaves out what is not known', () => {
    const exited = { ...node, state: 'exited', exitCode: 137, ip: '', image: '', health: '' };
    expect(runtimeInfo(exited, false)).toEqual({ state: 'Exited with code 137', facts: [] });
    expect(runtimeInfo({ ...exited, state: '' }, false).state).toBe('Starting');
  });

  it('leaves out a memory limit the daemon does not report', () => {
    const info = runtimeInfo(node, false, create(NodeMetricsSchema, { memBytes: 1024n * 1024n }));
    expect(info.memoryMib).toBe(1);
    expect(info.memoryLimitMib).toBeUndefined();
    expect(info.since).toBeUndefined();
  });
});

describe('runError', () => {
  it('tells Docker that does not answer from the backend', () => {
    const down = new ConnectError(
      'dial unix /var/run/docker.sock: connect refused.',
      Code.Unavailable,
      undefined,
      [{ desc: DependencyUnavailableSchema, value: { dependency: Dependency.DOCKER } }],
    );
    const e = runError(down);
    expect(e.failure).toBe('unreachable');
    expect(e.message).toMatch(/^Docker is not reachable: dial unix/);
  });

  it("keeps the backend's own reason otherwise", () => {
    const e = runError(new ConnectError('revision is stale', Code.Aborted));
    expect(e.failure).toBe('conflict');
    expect(e.message).toBe('revision is stale');
  });
});
