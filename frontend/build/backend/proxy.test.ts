import { describe, expect, it } from 'vitest';
import { backendTarget } from './proxy';

const toml = (address: string) =>
  `[paths]\nscenarios_dir = "x"\n\n[api]\naddress = "${address}"\nidle_timeout = "120s"\n\n[deployment]\nx = 1\n`;

describe('backendTarget', () => {
  it('reads the address of the api section', () => {
    expect(backendTarget(toml('127.0.0.1:8080'))).toBe('http://127.0.0.1:8080');
  });

  it('maps a wildcard bind to loopback and brackets an IPv6 host', () => {
    expect(backendTarget(toml(':8080'))).toBe('http://127.0.0.1:8080');
    expect(backendTarget(toml('0.0.0.0:9000'))).toBe('http://127.0.0.1:9000');
    expect(backendTarget(toml('[::1]:8080'))).toBe('http://[::1]:8080');
  });

  it('refuses a config without the address or with one that is not host:port', () => {
    expect(() => backendTarget('[paths]\nx = 1\n')).toThrow('no [api] address');
    expect(() => backendTarget(toml('localhost'))).toThrow('not host:port');
  });

  it('does not take an address from another section', () => {
    expect(() => backendTarget('[other]\naddress = "1.2.3.4:1"\n')).toThrow('no [api] address');
  });
});
