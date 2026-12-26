import type { ShellConnector } from '../screens/scenarioEditor/terminal/types';
import { SESSION_ENDED, nodeSocketUrl } from './nodeSocket';

/** Why a shell tab closed, as the dock shows it over the kept output. */
export const SHELL_ENDED = 'The session ended.';
export const SHELL_DROPPED = 'The shell connection closed. The node may still be running.';
export const SHELL_UNREACHABLE = 'The shell could not connect to the backend.';

/** The most input one message carries: the backend closes the socket on a message over 32 KiB. */
const INPUT_BYTES = 16 * 1024;

/**
 * Opens node shells of `scenario` over the backend's WebSocket: bytes both ways, the terminal's size
 * and the backend's errors as text. Input sent before the socket opens waits for it; output is
 * decoded as one UTF-8 stream, so a character split across messages stays whole. The first reason
 * the shell ends is the one reported; a close this side asked for reports nothing.
 */
export function shellConnector(scenario: string): ShellConnector {
  return (node, { onOutput, onClose }) => {
    const ws = new WebSocket(nodeSocketUrl(window.location.origin, scenario, node, 'shell'));
    ws.binaryType = 'arraybuffer';
    const decoder = new TextDecoder();
    const queue: (string | Uint8Array<ArrayBuffer>)[] = [];
    let opened = false;
    let ended = false;
    /** Reports the end once, unless this side closed it. */
    const end = (reason: string) => {
      if (ended) return;
      ended = true;
      onClose(reason);
      ws.close();
    };
    /** Sends a message now, or once the socket opens. */
    const send = (message: string | Uint8Array<ArrayBuffer>) => {
      if (ended) return;
      if (opened) ws.send(message);
      else queue.push(message);
    };
    ws.addEventListener('open', () => {
      opened = true;
      for (const m of queue.splice(0)) ws.send(m);
    });
    ws.addEventListener('message', (e: MessageEvent<string | ArrayBuffer>) => {
      if (ended) return;
      if (typeof e.data === 'string') end(e.data);
      else onOutput(decoder.decode(e.data, { stream: true }));
    });
    ws.addEventListener('close', (e) => {
      if (e.code === SESSION_ENDED) end(SHELL_ENDED);
      else end(opened ? SHELL_DROPPED : SHELL_UNREACHABLE);
    });
    return {
      send: (data) => {
        const bytes = new TextEncoder().encode(data);
        for (let at = 0; at < bytes.length; at += INPUT_BYTES) send(bytes.slice(at, at + INPUT_BYTES));
      },
      resize: (rows, cols) => {
        send(JSON.stringify({ rows, cols }));
      },
      close: () => {
        ended = true;
        ws.close();
      },
    };
  };
}
