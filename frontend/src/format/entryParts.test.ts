import { describe, expect, it } from 'vitest';
import {
  errorColumn,
  joinEnv,
  joinMount,
  joinPort,
  joinSeed,
  splitEnv,
  splitMount,
  splitPort,
  splitSeed,
} from './entryParts';

describe('entry parts', () => {
  it('round-trips the stored strings', () => {
    for (const e of ['TZ=UTC', 'A=b=c', 'A=', 'NOEQ'])
      expect(joinEnv(splitEnv(e))).toBe(e === 'NOEQ' ? 'NOEQ=' : e);
    for (const m of ['data:/srv:ro', '/a:/b', '/a:/b:rw', 'x'])
      expect(joinMount(splitMount(m))).toBe(m === 'x' ? 'x:' : m);
    for (const p of ['8080:80/tcp', '53:53/udp', '1:2', '80'])
      expect(joinPort(splitPort(p))).toBe(p === '80' ? '80:' : p);
  });
  it('splits into the columns', () => {
    expect(splitEnv('A=b=c')).toEqual({ name: 'A', value: 'b=c' });
    expect(splitMount('data:/srv:ro')).toEqual({ host: 'data', container: '/srv', mode: 'ro' });
    expect(splitMount('/a:/b')).toEqual({ host: '/a', container: '/b', mode: '' });
    expect(splitPort('8080:80/tcp')).toEqual({ host: '8080', container: '80', protocol: 'tcp' });
  });
  it('joins an empty row to an empty entry', () => {
    expect(joinEnv({ name: '', value: '' })).toBe('');
    expect(joinMount({ host: '', container: '', mode: '' })).toBe('');
    expect(joinPort({ host: '', container: '', protocol: '' })).toBe('');
  });
  it('puts a message on the cell it is about', () => {
    expect(errorColumn('ports', 'Use tcp or udp after the slash, as in 8080:80/tcp.')).toBe('protocol');
    expect(errorColumn('ports', 'Write the host port, a colon, then the container port.')).toBe('host');
    expect(errorColumn('mounts', 'A path from the scenario is always read-only; remove :rw.')).toBe('mode');
    expect(errorColumn('env', 'Write KEY=value.')).toBe('name');
  });

  it('splits a seed file at the first whitespace and joins with one space', () => {
    expect(splitSeed('historian/config.yaml /etc/historian.yaml')).toEqual({
      file: 'historian/config.yaml',
      path: '/etc/historian.yaml',
    });
    expect(splitSeed('a.txt\t /etc/a b.txt')).toEqual({ file: 'a.txt', path: '/etc/a b.txt' });
    expect(splitSeed('only')).toEqual({ file: 'only', path: '' });
    expect(joinSeed({ file: 'a', path: '/b' })).toBe('a /b');
    expect(joinSeed({ file: '', path: '' })).toBe('');
  });
});
