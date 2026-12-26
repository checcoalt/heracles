import { mkdtempSync, writeFileSync } from 'node:fs';
import { createServer, request, type IncomingHttpHeaders, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer as createVite, type ViteDevServer } from 'vite';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { backendProxy } from './proxy';

/** A backend that keeps the headers it receives, breaks off BROKEN midway, and accepts every WebSocket. */
let backend: Server;
let vite: ViteDevServer;
let seen: IncomingHttpHeaders | undefined;
let target = '';
let page = '';

beforeAll(async () => {
  backend = createServer((req, res) => {
    seen = req.headers;
    if (req.url !== BROKEN) return res.end('answered');
    res.write('half a fi', () => res.destroy());
  });
  backend.on('upgrade', (req, socket) => {
    seen = req.headers;
    socket.end('HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n');
  });
  await new Promise<void>((done) => backend.listen(0, '127.0.0.1', done));
  target = `127.0.0.1:${String((backend.address() as AddressInfo).port)}`;
  const config = join(mkdtempSync(join(tmpdir(), 'heracles-proxy-')), 'config.toml');
  writeFileSync(config, `[api]\naddress = "${target}"\n`);
  vite = await createVite({
    configFile: false,
    logLevel: 'silent',
    optimizeDeps: { noDiscovery: true },
    server: { host: '127.0.0.1', port: 0, proxy: backendProxy(config) },
  });
  await vite.listen();
  page = `127.0.0.1:${String((vite.httpServer?.address() as AddressInfo).port)}`;
});

afterAll(async () => {
  await vite.close();
  backend.close();
});

/** Sends one request to the dev server and returns its status; `seen` holds what the backend got. */
function send(path: string, headers: Record<string, string>): Promise<number | undefined> {
  seen = undefined;
  return new Promise((done, failed) => {
    const req = request(`http://${page}${path}`, { headers });
    req.on('response', (res) => {
      res.resume();
      done(res.statusCode);
    });
    req.on('upgrade', (res, socket) => {
      socket.destroy();
      done(res.statusCode);
    });
    req.on('error', failed);
    req.end();
  });
}

const CALL = '/heracles.v1.ControlService/List';
const DOWNLOAD = '/download/scenarios/demo/archive?include_secrets=true';
const BROKEN = '/download/scenarios/demo/runs/r1/archive';
const SOCKET = '/ws/scenarios/demo/nodes/plc/shell';
const upgrade = {
  Connection: 'Upgrade',
  Upgrade: 'websocket',
  'Sec-WebSocket-Version': '13',
  'Sec-WebSocket-Key': 'dGhlIHNhbXBsZSBub25jZQ==',
};

describe('backendProxy', () => {
  it("gives the backend its own Host and Origin for the page's calls and sockets", async () => {
    expect(await send(CALL, { Origin: `http://${page}` })).toBe(200);
    expect(seen).toMatchObject({ host: target, origin: `http://${target}` });
    expect(await send(SOCKET, { ...upgrade, Origin: `http://${page}` })).toBe(101);
    expect(seen).toMatchObject({ host: target, origin: `http://${target}`, upgrade: 'websocket' });
  });

  it('adds no Origin to a request without one, so the backend still judges its site', async () => {
    for (const path of [CALL, DOWNLOAD]) {
      expect(await send(path, { 'Sec-Fetch-Site': 'cross-site' })).toBe(200);
      expect(seen?.origin).toBeUndefined();
      expect(seen?.['sec-fetch-site']).toBe('cross-site');
    }
  });

  it('breaks off a download the backend breaks off, so half a file never looks whole', async () => {
    const answer = await fetch(`http://${page}${BROKEN}`);
    await expect(answer.text()).rejects.toThrow();
  });

  it('never speaks for a foreign page, nor for a name that resolves to this host', async () => {
    const port = page.split(':')[1] ?? '';
    const rebound = { Host: `evil.example:${port}`, Origin: `http://evil.example:${port}` };
    for (const foreign of [{ Origin: 'https://evil.example' }, rebound]) {
      expect(await send(CALL, foreign)).toBeGreaterThanOrEqual(400);
      expect(seen).toBeUndefined();
      expect(await send(SOCKET, { ...upgrade, ...foreign })).toBeGreaterThanOrEqual(400);
      expect(seen).toBeUndefined();
    }
  });
});
