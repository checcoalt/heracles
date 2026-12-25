import { expect, test, type Page, type WebSocketRoute } from '@playwright/test';

const DISPLAY = '/scenarios/swat-stage1/nodes/eng-ws/display';

/** The greeting of a VNC server, and what it says of a 64 by 48 screen of true color named "vm". */
const VERSION = Buffer.from('RFB 003.008\n');
const SCREEN = Buffer.concat([
  Buffer.from([0, 64, 0, 48, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0, 0, 0, 0, 2]),
  Buffer.from('vm'),
]);

/** A key the page sent: its X11 keysym, pressed or released. */
interface KeyEvent {
  keysym: number;
  down: boolean;
}

/** The keysyms these journeys look for. */
const CTRL = 0xffe3;
const ALT = 0xffe9;
const SHIFT = 0xffe1;
const TAB = 0xff09;
const DELETE = 0xffff;

/** A VNC server without a password on one socket: it keeps the keys and never draws. */
function serveVnc(ws: WebSocketRoute, keys: KeyEvent[]): void {
  const answers = [Buffer.from([1, 1]), Buffer.from([0, 0, 0, 0]), SCREEN];
  ws.onMessage((message) => {
    const data = Buffer.from(message as Buffer);
    // The handshake: the client's version, its choice of security, then its hello.
    const answer = answers.shift();
    if (answer) {
      ws.send(answer);
      return;
    }
    // A key event is 8 bytes: 4, down, two of padding, the keysym. noVNC sends each one alone.
    if (data.length === 8 && data[0] === 4) keys.push({ keysym: data.readUInt32BE(4), down: data[1] === 1 });
  });
  ws.send(VERSION);
}

/** Opens the display page on sockets that `serve` plays. */
async function openDisplay(page: Page, serve: (ws: WebSocketRoute) => void): Promise<void> {
  await page.routeWebSocket(/\/ws\/scenarios\/.*\/display$/, serve);
  // noVNC takes a socket whose own class has every member; Playwright's inherits them.
  await page.addInitScript(() => {
    const inherited = Object.getPrototypeOf(WebSocket.prototype) as object;
    for (const [name, member] of Object.entries(Object.getOwnPropertyDescriptors(inherited)))
      if (name !== 'constructor') Object.defineProperty(WebSocket.prototype, name, member);
  });
  await page.goto(DISPLAY);
}

test('the display gives every key to the vm, and leaves it on one combination', async ({ page }) => {
  const keys: KeyEvent[] = [];
  await openDisplay(page, (ws) => {
    serveVnc(ws, keys);
  });
  const screen = page.getByRole('application', { name: 'Screen of eng-ws' });
  await expect(page.getByRole('status')).toHaveText('Connected');
  await expect(page).toHaveTitle('eng-ws - swat-stage1 - Heracles');
  await expect(screen).toBeFocused();

  await page.keyboard.press('Tab');
  await expect(screen).toBeFocused();
  await expect.poll(() => keys).toContainEqual({ keysym: TAB, down: true });

  await page.getByRole('button', { name: 'Ctrl+Alt+Del' }).click();
  await expect(screen).toBeFocused();
  await expect.poll(() => keys).toContainEqual({ keysym: DELETE, down: true });

  keys.length = 0;
  await page.keyboard.press('Control+Alt+Shift+KeyG');
  await expect(page.getByRole('banner')).toBeFocused();
  // The vm holds none of the modifiers down, and never got the G.
  for (const keysym of [CTRL, ALT, SHIFT])
    await expect.poll(() => keys.filter((k) => k.keysym === keysym).at(-1)?.down).toBe(false);
  expect(keys.map((k) => k.keysym).filter((k) => k < 0xff00)).toEqual([]);
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await expect(screen).toBeFocused();
});

test('a vm that is still starting opens by itself, and a lost display on request', async ({ page }) => {
  const reason = 'the vm is not ready yet; try again when it has booted';
  let up = false;
  const open: WebSocketRoute[] = [];
  await openDisplay(page, (ws) => {
    if (up) {
      open.push(ws);
      serveVnc(ws, []);
      return;
    }
    ws.send(reason);
    void ws.close({ code: 1013 });
  });
  await expect(page.getByRole('status')).toHaveText('Starting');
  await expect(page.getByText(reason)).toBeVisible();
  up = true;
  await expect(page.getByRole('status')).toHaveText('Connected');

  for (const ws of open) await ws.close({ code: 1000 });
  await expect(page.getByRole('status')).toHaveText('Not connected');
  await page.getByRole('button', { name: 'Connect again' }).click();
  await expect(page.getByRole('status')).toHaveText('Connected');
});
