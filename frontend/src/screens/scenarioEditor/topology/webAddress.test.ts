import { afterEach, describe, expect, it, vi } from 'vitest';
import { webAddress } from './webAddress';

describe('the web address of a node', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('is on the host the page was opened from', () => {
    vi.stubGlobal('location', { hostname: '192.168.1.20' });
    expect(webAddress(['8080:80'])).toBe('http://192.168.1.20:8080');
  });

  it('is the host port of its first published TCP port', () => {
    expect(webAddress(['8088:80/tcp', '8043:443/tcp'])).toBe('http://localhost:8088');
    expect(webAddress(['9000:9000'])).toBe('http://localhost:9000');
    expect(webAddress(['514:514/udp', '3100:3100'])).toBe('http://localhost:3100');
  });

  it('is none without one, nor while the first is being typed', () => {
    for (const ports of [[], ['514:514/udp'], [''], [':80'], ['x:80', '8080:80']])
      expect(webAddress(ports)).toBeUndefined();
  });
});
