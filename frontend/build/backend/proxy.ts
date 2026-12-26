import { readFileSync } from 'node:fs';
import type { HttpProxy } from 'vite';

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

/** What the proxy reads of a request to the dev server. */
interface PageRequest {
  headers: { host?: string; origin?: string };
  socket: { localPort?: number };
}

/**
 * Lets a request through as one of the backend's own page, with `target` as its Origin. False, a
 * refusal, when it is not of the page served here: the backend, which sees only the new Origin,
 * could not tell a foreign page. A request without Origin gets none, and the backend judges it.
 */
function asOwnPage(req: PageRequest, target: string): false | undefined {
  const { host = '', origin } = req.headers;
  const port = String(req.socket.localPort);
  if (![`localhost:${port}`, `127.0.0.1:${port}`].includes(host)) return false;
  if (origin === undefined) return undefined;
  if (origin !== `http://${host}`) return false;
  req.headers.origin = target;
  return undefined;
}

/** Breaks off the answer to the page when the backend breaks off its own: the proxy alone does not. */
function passBreaks(proxy: HttpProxy.ProxyServer): void {
  proxy.on('proxyRes', (answer, _req, res) => {
    answer.on('error', () => res.destroy());
  });
}

/**
 * The proxy of the dev server and the preview: the Connect calls, the downloads and the sockets go to
 * the backend config.toml names, with the backend's own Host and Origin, so it needs no allowed origin.
 */
export function backendProxy(configPath: string) {
  const target = backendTarget(readFileSync(configPath, 'utf8'));
  const options = {
    target,
    changeOrigin: true,
    configure: passBreaks,
    bypass: (req: PageRequest) => asOwnPage(req, target),
  };
  return { '/heracles.v1.': options, '/download/': options, '/ws/': { ...options, ws: true } };
}
