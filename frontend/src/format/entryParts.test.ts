import { describe, expect, it } from 'vitest';
import { errorColumn, joinBind, joinEnv, joinPort, splitBind, splitEnv, splitPort } from './entryParts';

describe('entry parts', () => {
  it('round-trips the stored strings', () => {
    for (const e of ['TZ=UTC', 'A=b=c', 'A=', 'NOEQ'])
      expect(joinEnv(splitEnv(e))).toBe(e === 'NOEQ' ? 'NOEQ=' : e);
    for (const b of ['files/a:/a', 'files/a:/a:copy', '/a:/b', '/a:/b:rw', 'x'])
      expect(joinBind(splitBind(b))).toBe(b === 'x' ? 'x:' : b);
    for (const p of ['8080:80/tcp', '53:53/udp', '1:2', '80'])
      expect(joinPort(splitPort(p))).toBe(p === '80' ? '80:' : p);
  });
  it('splits into the columns', () => {
    expect(splitEnv('A=b=c')).toEqual({ name: 'A', value: 'b=c' });
    expect(splitBind('files/a:/etc/a:copy')).toEqual({
      source: 'scenario',
      path: 'files/a',
      target: '/etc/a',
      access: 'copy',
    });
    expect(splitBind('/a:/b:ro')).toEqual({ source: 'host', path: '/a', target: '/b', access: '' });
    expect(splitPort('8080:80/tcp')).toEqual({ host: '8080', container: '80', protocol: 'tcp' });
  });
  it('joins an empty row to an empty entry', () => {
    expect(joinEnv({ name: '', value: '' })).toBe('');
    expect(joinBind({ source: 'host', path: '', target: '', access: '' })).toBe('');
    expect(joinPort({ host: '', container: '', protocol: '' })).toBe('');
  });
  it('puts a message on the cell it is about', () => {
    expect(errorColumn('ports', 'Use tcp or udp after the slash, as in 8080:80/tcp.')).toBe('protocol');
    expect(errorColumn('ports', 'Write the host port, a colon, then the container port.')).toBe('host');
    expect(errorColumn('binds', 'Write the whole path in the container, as in /etc/app.conf.')).toBe(
      'target',
    );
    expect(errorColumn('binds', 'Choose a file, or write the path of a folder.')).toBe('path');
    expect(errorColumn('env', 'Write KEY=value.')).toBe('name');
  });

  it('writes a host path absolute, and never makes a host path a scenario file', () => {
    expect(joinBind({ source: 'host', path: 'srv/data', target: '/data', access: 'rw' })).toBe(
      '/srv/data:/data:rw',
    );
    expect(joinBind({ source: 'scenario', path: '/srv/a', target: '/a', access: '' })).toBe('/srv/a:/a');
  });
});
