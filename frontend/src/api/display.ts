import Rfb from '@novnc/novnc';
import type { DisplayConnector } from '../screens/display/types';
import { TRY_AGAIN_LATER, nodeSocketUrl } from './nodeSocket';

/** Why a display ended when the backend did not say. */
export const DISPLAY_ENDED = 'The connection closed. The VM may have stopped.';
export const DISPLAY_UNREACHABLE = 'The display could not connect to the backend.';

/**
 * Opens a vm's display with noVNC over the backend's WebSocket, scaled to its element: bytes are the
 * VNC stream, a text message is the backend's error, which is reported as the reason of the end.
 */
export const openDisplay: DisplayConnector = (scenario, node, host, { onConnect, onEnd, hintId }) => {
  const ws = new WebSocket(nodeSocketUrl(window.location.origin, scenario, node, 'display'));
  let opened = false;
  let ended = false;
  let failure: string | undefined;
  let retry = false;
  ws.addEventListener('open', () => {
    opened = true;
  });
  // Listening before noVNC does keeps the backend's text out of the VNC stream
  ws.addEventListener('message', (e: MessageEvent<unknown>) => {
    if (typeof e.data !== 'string') return;
    failure = e.data;
    e.stopImmediatePropagation();
  });
  ws.addEventListener('close', (e) => {
    retry = e.code === TRY_AGAIN_LATER;
  });

  const rfb = new Rfb(host, ws);
  rfb.scaleViewport = true;
  rfb.background = 'transparent';
  // A guest that draws no pointer of its own would leave the user without one
  rfb.showDotCursor = true;
  rfb.addEventListener('connect', onConnect);
  rfb.addEventListener('disconnect', () => {
    if (ended) return;
    ended = true;
    onEnd({ reason: failure ?? (opened ? DISPLAY_ENDED : DISPLAY_UNREACHABLE), retry });
  });

  // noVNC leaves its canvas out of the Tab order and without a name
  const canvas = host.querySelector('canvas');
  if (canvas) {
    canvas.tabIndex = 0;
    canvas.setAttribute('role', 'application');
    canvas.setAttribute('aria-label', `Screen of ${node}`);
    canvas.setAttribute('aria-describedby', hintId);
  }

  return {
    focus: () => {
      rfb.focus();
    },
    releaseKeys: () => {
      // noVNC releases what is held down when the window loses the keyboard, and only then
      window.dispatchEvent(new Event('blur'));
    },
    sendCtrlAltDel: () => {
      rfb.sendCtrlAltDel();
    },
    close: () => {
      if (ended) return;
      ended = true;
      rfb.disconnect();
    },
  };
};
