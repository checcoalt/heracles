import { editingClient } from './client';
import { call } from './errors';
import {
  EditingCanvasState,
  type EditingBufferState,
  type EditingWork as WireWork,
} from './generated/heracles/v1/editing_pb';

/** What a tab holds that is not saved: the canvas, and the files open in an editor. */
export interface EditingWork {
  canvasSaved: boolean;
  buffers: readonly { path: string; state: EditingBufferState }[];
}

/** Whether a tab could leave without losing anything. */
export function isClean(work: EditingWork): boolean {
  return work.canvasSaved && work.buffers.length === 0;
}

/** The work a session reported, as this client reads it; none reported reads as clean. */
export function workFromWire(w: WireWork | undefined): EditingWork {
  return {
    canvasSaved: w?.canvas !== EditingCanvasState.UNSAVED,
    buffers: (w?.buffers ?? []).map((b) => ({ path: b.path, state: b.state })),
  };
}

/** The work as the backend reads it. */
export function workToWire(work: EditingWork) {
  return {
    buffers: work.buffers.map((b) => ({ path: b.path, state: b.state })),
    canvas: work.canvasSaved ? EditingCanvasState.SAVED : EditingCanvasState.UNSAVED,
  };
}

/** The calls of an editing session, as the editor uses them. */
export interface EditingCalls {
  open: (scenario: string, session: string, client: string, work: EditingWork) => Promise<void>;
  update: (scenario: string, session: string, sequence: bigint, work: EditingWork) => Promise<void>;
  touch: (scenario: string, session: string) => Promise<void>;
  /** Closes the session; `leaving` sends it even as the page unloads. */
  close: (scenario: string, session: string, leaving?: boolean) => Promise<void>;
}

export const editingApi: EditingCalls = {
  open: (scenarioId, sessionId, clientId, work) =>
    call(async () => {
      await editingClient.openEditingSession({ scenarioId, sessionId, clientId, work: workToWire(work) });
    }),
  update: (scenarioId, sessionId, sequence, work) =>
    call(async () => {
      await editingClient.updateEditingSession({ scenarioId, sessionId, sequence, work: workToWire(work) });
    }),
  touch: (scenarioId, sessionId) =>
    call(async () => {
      await editingClient.touchEditingSession({ scenarioId, sessionId });
    }),
  close: async (scenarioId, sessionId, leaving = false) => {
    if (!leaving) {
      await call(async () => {
        await editingClient.closeEditingSession({ scenarioId, sessionId });
      });
      return;
    }
    // A page that is unloading cannot wait for an answer: the request is sent to outlive it.
    await fetch('/heracles.v1.EditingService/CloseEditingSession', {
      method: 'POST',
      keepalive: true,
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ scenarioId, sessionId }),
    }).catch(() => undefined);
  },
};
