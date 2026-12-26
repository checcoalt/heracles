import { describe, expect, it } from 'vitest';
import {
  bindError,
  changedFields,
  checkDraft,
  fromDraft,
  idFromName,
  newDraft,
  portError,
  resolverError,
  tabOf,
  toDraft,
} from './nodeTypeForm';
import { SAMPLE_NODE_TYPES } from './sampleNodeTypes';
import type { ImageSpec } from './types';

const ctx = { isNew: true, taken: new Set(['dvwa']) };
const base = { revision: '0' };

describe('idFromName', () => {
  it('lowercases, joins words with _ and starts with a letter', () => {
    expect(idFromName('Siemens HMI panel')).toBe('siemens_hmi_panel');
    expect(idFromName('  3D printer! ')).toBe('d_printer');
    expect(idFromName('')).toBe('');
  });
});

describe('field checks', () => {
  it('ports: host:container with an optional tcp or udp', () => {
    expect(portError('8080:80')).toBeUndefined();
    expect(portError('2222:22/udp')).toBeUndefined();
    expect(portError('80:8080/http')).toMatch(/tcp or udp/);
    expect(portError('80')).toMatch(/host port/);
    expect(portError('0:80')).toMatch(/host port/);
  });
  it('files and folders: a source, an absolute path in the container and a mode', () => {
    for (const ok of ['/srv:/data', '/srv:/data:rw', 'files/a:/etc/a', 'files/a:/etc/a:copy'])
      expect(bindError(ok)).toBeUndefined();
    expect(bindError(':/data')).toMatch(/Choose a file/);
    for (const bad of ['files/a:', 'files/a:etc/a', 'files/a:/', '/srv:/data/../x', 'files/a:/etc/'])
      expect(bindError(bad)).toMatch(/in the container/);
    expect(bindError('/srv/a:b:/data')).toMatch(/colon/);
  });
  it('allowed destinations: a host or an IPv4 subnet, then one port', () => {
    const allow = (dest: string) => {
      const d = newDraft('image');
      const image = { ...d.image, egress: 'allowlist' as const, allow: [dest] };
      return checkDraft({ ...d, image }, ctx)['image.allow.0'];
    };
    expect(allow('pypi.org:443')).toBeUndefined();
    expect(allow('10.0.0.0/8:502')).toBeUndefined();
    expect(allow('fd00::1:443')).toMatch(/host/);
    expect(allow('pypi.org')).toMatch(/host/);
    for (const host of ['http//x', 'a b', '10.0.0.0/33', '999.1.1.1', '-x.org'])
      expect(allow(`${host}:443`)).toMatch(/host/);
  });
  it('user: a name or a number, with its group after a colon', () => {
    const user = (value: string) => {
      const d = newDraft('image');
      return checkDraft({ ...d, image: { ...d.image, user: value } }, ctx)['image.user'];
    };
    for (const ok of ['', ' root ', '1000:1000', 'www-data:adm']) expect(user(ok)).toBeUndefined();
    for (const bad of ['a b', 'a:', 'a:b:c']) expect(user(bad)).toMatch(/uid:gid/);
  });
  it('resolver: empty, an IPv4 address or a node name', () => {
    expect(resolverError('')).toBeUndefined();
    expect(resolverError('1.1.1.1')).toBeUndefined();
    expect(resolverError('dns-1')).toBeUndefined();
    expect(resolverError('DNS_1.eth1')).toBeUndefined();
    expect(resolverError('fd00::1')).toMatch(/IPv4/);
    expect(resolverError('999.1.1.1')).toMatch(/IPv4/);
    expect(resolverError('a b')).toMatch(/IPv4/);
  });
});

describe('checkDraft', () => {
  it('a new image needs a name, a free valid id and an image', () => {
    const e = checkDraft({ ...newDraft('image'), id: 'dvwa' }, ctx);
    expect(Object.keys(e).sort()).toEqual(['id', 'image.ref', 'name']);
    expect(checkDraft({ ...newDraft('image'), id: 'Bad-Id' }, ctx).id).toMatch(/lowercase/);
  });
  it('a stored type keeps its legacy id unchecked', () => {
    const t = SAMPLE_NODE_TYPES.find((x) => x.id === 'weak-ssh-host');
    if (!t) throw new Error('sample missing');
    expect(checkDraft(toDraft(t), { isNew: false, taken: new Set() })).toEqual({});
  });
  it('checks each entry and the allowlist as a whole', () => {
    const d = newDraft('image');
    const e = checkDraft(
      {
        ...d,
        name: 'x',
        id: 'x',
        image: { ...d.image, ref: 'nginx', ports: ['1:1', ''], egress: 'allowlist' },
      },
      ctx,
    );
    expect(e['image.ports.1']).toMatch(/Fill this in/);
    expect(e['image.ports.0']).toBeUndefined();
    expect(e['image.allow']).toMatch(/at least one/);
  });
  it('an actor has no allowlist to check', () => {
    const d = newDraft('image');
    const e = checkDraft(
      { ...d, name: 'x', id: 'x', image: { ...d.image, ref: 'n', actor: true, egress: 'allowlist' } },
      ctx,
    );
    expect(e).toEqual({});
  });
  it('checks the environment of an image built from a Dockerfile too', () => {
    const d = newDraft('image');
    const image = { ...d.image, source: 'dockerfile' as const, dockerfile: 'FROM x', env: ['A=1', 'bad'] };
    expect(checkDraft({ ...d, name: 'x', id: 'x', image }, ctx)).toEqual({
      'image.env.1': 'Write KEY=value.',
    });
  });
  it('takes any name of a variable, one with dots included', () => {
    const d = newDraft('image');
    const image = { ...d.image, ref: 'x', env: ['discovery.type=single-node', '=x'] };
    expect(checkDraft({ ...d, name: 'x', id: 'x', image }, ctx)).toEqual({
      'image.env.1': 'Write KEY=value.',
    });
  });
  it('a package list needs a base image and a package, no entry left empty', () => {
    const d = newDraft('image');
    const check = (change: Partial<ImageSpec>) =>
      checkDraft({ ...d, name: 'x', id: 'x', image: { ...d.image, source: 'packages', ...change } }, ctx);
    expect(Object.keys(check({}))).toEqual(['image.base', 'image.apt']);
    expect(check({ base: 'debian:12', pip: ['scapy'] })).toEqual({});
    expect(Object.keys(check({ base: 'debian:12', apt: ['nmap', ' '] }))).toEqual(['image.apt.1']);
  });
  it('asks of an image only what the runtime of the node takes', () => {
    const d = newDraft('image');
    const check = (wireRuntime: string, change: Partial<ImageSpec> = {}) =>
      checkDraft({ ...d, name: 'x', id: 'x', image: { ...d.image, wireRuntime, ...change } }, ctx);
    // A plant and a controller run the image of Heracles, with or without packages.
    expect(check('plant', { source: 'packages' })).toEqual({});
    expect(check('openplc')).toEqual({});
    expect(check('network')).toEqual({});
  });
  it('a vm needs a disk', () => {
    expect(checkDraft({ ...newDraft('vm'), name: 'x', id: 'x' }, ctx)['vm.disk']).toMatch(/disk/);
  });
});

describe('tabOf', () => {
  it('maps a field key to its tab', () => {
    expect(tabOf('name', 'image')).toBe('general');
    expect(tabOf('image.ports.2', 'image')).toBe('network');
    expect(tabOf('image.apt.0', 'image')).toBe('image');
    expect(tabOf('image.cpu', 'image')).toBe('resources');
    expect(tabOf('image.env.0', 'image')).toBe('execution');
    expect(tabOf('vm.disk', 'vm')).toBe('guest');
    expect(tabOf('vm.readyPort', 'vm')).toBe('readiness');
    expect(tabOf('resolver', 'vm')).toBe('network');
  });
});

describe('draft round trip', () => {
  it('saves only the part of its runtime', () => {
    const t = fromDraft({ ...newDraft('vm'), name: 'X', id: 'x' }, base);
    expect(t.vm).toBeDefined();
    expect(t.image).toBeUndefined();
  });
  it('a Dockerfile keeps command, environment and user beside it; lists lose empty entries', () => {
    const d = newDraft('image');
    const image = {
      ...d.image,
      source: 'dockerfile' as const,
      dockerfile: 'FROM x',
      ref: 'left:over',
      cmd: ['a'],
      env: ['A=1'],
      user: 'root',
      ports: [' 1:1 ', ''],
      capAdd: ['net_raw'],
    };
    const t = fromDraft({ ...d, name: 'X', id: 'x', image }, base);
    expect(t.image).toMatchObject({
      ref: '',
      cmd: ['a'],
      env: ['A=1'],
      user: 'root',
      ports: ['1:1'],
      capAdd: ['NET_RAW'],
    });
  });
  it('counts the changed fields', () => {
    const d = toDraft(SAMPLE_NODE_TYPES[0] ?? fromDraft(newDraft('image'), base));
    expect(changedFields(d, d)).toEqual([]);
    expect(changedFields(d, { ...d, name: 'Y', image: { ...d.image, ports: [] } })).toEqual([
      'name',
      'image.ports',
    ]);
  });
});
