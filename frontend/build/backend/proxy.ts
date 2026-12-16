import { readFileSync } from 'node:fs';

/**
 * The URL the dev server proxies backend calls to, from config.toml's `[api] address`. A wildcard
 * bind host maps to loopback, and an IPv6 host gets its brackets.
 * @throws Error when the section or the address is missing or not host:port.
 */
export function backendTarget(configToml: string): string {
  const section = /^\[api\]\s*$([\s\S]*?)(?=^\[|\s*$(?![\s\S]))/m.exec(configToml)?.[1];
  const address = section && /^\s*address\s*=\s*"([^"]*)"/m.exec(section)?.[1];
  if (address === undefined || address === '') throw new Error('config.toml has no [api] address');
  // Split on the last colon so a bracketed IPv6 host stays whole.
  const at = address.lastIndexOf(':');
  const port = at < 0 ? '' : address.slice(at + 1);
  if (!/^\d+$/.test(port)) throw new Error(`config.toml [api] address "${address}" is not host:port`);
  const host = address.slice(0, at).replace(/^\[(.*)\]$/, '$1');
  const reachable =
    host === '' || host === '0.0.0.0' || host === '::'
      ? '127.0.0.1'
      : host.includes(':')
        ? `[${host}]`
        : host;
  return `http://${reachable}:${port}`;
}

/**
 * The proxy of the dev server and the preview: the Connect calls and the sockets go to the backend
 * config.toml names. The client's Host and Origin are kept, so the backend judges the browser's
 * own origin; that origin must be in `api.allowed_origins`.
 */
export function backendProxy(configPath: string): Record<string, { target: string; ws?: boolean }> {
  const target = backendTarget(readFileSync(configPath, 'utf8'));
  return { '/heracles.v1.': { target }, '/ws/': { target, ws: true } };
}
