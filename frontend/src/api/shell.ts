import type { ShellConnector } from '../screens/scenarioEditor/terminal/types';

/** Why a shell tab closed, as the dock shows it over the kept output. */
export const SHELL_EXITED = 'The shell exited. The node is still running.';
export const SHELL_DROPPED = 'The shell connection closed. The node may still be running.';
export const SHELL_UNREACHABLE = 'The shell could not connect to the backend.';

/** The node shell WebSocket of the backend (backend/api/shell_handler.go), on the page's own origin. */
export function shellUrl(origin: string, scenario: string, node: string): string {
  const url = new URL(
    `/ws/scenarios/${encodeURIComponent(scenario)}/nodes/${encodeURIComponent(node)}/shell`,
    origin,
  );
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  return url.toString();
}

/** A frame the backend sends: terminal output in base64, a failure, or the shell's end. */
export type ShellFrame =
  { type: 'output'; data: Uint8Array } | { type: 'error'; detail: string } | { type: 'closed' };

/** One frame of the socket; undefined for one this client does not read. */
export function readFrame(text: string): ShellFrame | undefined {
  let msg: unknown;
  try {
    msg = JSON.parse(text);
  } catch {
    return undefined;
  }
  if (typeof msg !== 'object' || msg === null) return undefined;
  const m = msg as { type?: unknown; data?: unknown; detail?: unknown };
  if (m.type === 'output' && typeof m.data === 'string')
    return { type: 'output', data: Uint8Array.from(atob(m.data), (c) => c.charCodeAt(0)) };
  if (m.type === 'error') return { type: 'error', detail: typeof m.detail === 'string' ? m.detail : '' };
  if (m.type === 'closed') return { type: 'closed' };
  return undefined;
}

/** The most input one frame carries: the backend closes the socket on a message over 32 KiB. */
const INPUT_BYTES = 16 * 1024;

/** The input frames of a terminal's keystrokes, UTF-8 in base64: one, or several for a long paste. */
export function inputFrames(data: string): string[] {
  const bytes = new TextEncoder().encode(data);
  const frames: string[] = [];
  for (let at = 0; at < bytes.length; at += INPUT_BYTES) {
    let binary = '';
    for (const b of bytes.subarray(at, at + INPUT_BYTES)) binary += String.fromCharCode(b);
    frames.push(JSON.stringify({ type: 'input', data: btoa(binary) }));
  }
  return frames;
}

/**
 * Opens node shells of `scenario` over the backend's WebSocket. Input sent before the socket opens
 * waits for it; output is decoded as one UTF-8 stream, so a character split across frames stays
 * whole. The first reason the shell ends is the one reported; a close this side asked for reports
 * nothing.
 */
export function shellConnector(scenario: string): ShellConnector {
  return (node, { onOutput, onClose }) => {
    const ws = new WebSocket(shellUrl(window.location.origin, scenario, node));
    const decoder = new TextDecoder();
    const queue: string[] = [];
    let opened = false;
    let ended = false;
    /** Reports the end once, unless this side closed it. */
    const end = (reason: string) => {
      if (ended) return;
      ended = true;
      onClose(reason);
      ws.close();
    };
    /** Sends a frame now, or once the socket opens. */
    const send = (frame: string) => {
      if (ended) return;
      if (opened) ws.send(frame);
      else queue.push(frame);
    };
    ws.onopen = () => {
      opened = true;
      for (const f of queue.splice(0)) ws.send(f);
    };
    ws.onmessage = (e: MessageEvent) => {
      if (ended || typeof e.data !== 'string') return;
      const frame = readFrame(e.data);
      if (frame?.type === 'output') onOutput(decoder.decode(frame.data, { stream: true }));
      else if (frame?.type === 'error') end(frame.detail || SHELL_DROPPED);
      else if (frame?.type === 'closed') end(SHELL_EXITED);
    };
    ws.onclose = () => {
      end(opened ? SHELL_DROPPED : SHELL_UNREACHABLE);
    };
    return {
      send: (data) => {
        for (const f of inputFrames(data)) send(f);
      },
      resize: (rows, cols) => {
        send(JSON.stringify({ type: 'resize', rows, cols }));
      },
      close: () => {
        ended = true;
        ws.close();
      },
    };
  };
}
