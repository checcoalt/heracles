/** How many steps the history keeps. */
export const HISTORY_LIMIT = 100;

/** One undoable step: the state before it, and what it did ("move of plc-1"). */
interface Step<T> {
  state: T;
  label: string;
}

/** The editor tab's history: the present state, the steps behind it and the undone steps ahead. */
export interface History<T> {
  present: T;
  past: readonly Step<T>[];
  future: readonly Step<T>[];
  /** The state before the live changes not yet settled into a step. */
  base?: T;
}

/** A history that starts at `state`, with nothing to undo. */
export function start<T>(state: T): History<T> {
  return { present: state, past: [], future: [] };
}

/** The history after an edit labeled `label`; the redo steps are dropped and the oldest past one past the limit. */
export function commit<T>(h: History<T>, next: T, label: string): History<T> {
  if (next === h.present) return h;
  const past = [...h.past, { state: h.present, label }];
  return { present: next, past: past.slice(-HISTORY_LIMIT), future: [] };
}

/** The present replaced without a step, for live feedback while a gesture runs. */
export function replace<T>(h: History<T>, next: T): History<T> {
  return { ...h, present: next };
}

/** A live change while a gesture runs: no step yet, but the state before the first one is kept. */
export function live<T>(h: History<T>, next: T): History<T> {
  return { ...h, present: next, base: h.base ?? h.present };
}

/** The live changes since the last step settled into one step labeled `label`; unchanged when there were none. */
export function settle<T>(h: History<T>, label: string): History<T> {
  if (h.base === undefined) return h;
  const past = [...h.past, { state: h.base, label }];
  return { present: h.present, past: past.slice(-HISTORY_LIMIT), future: [] };
}

/**
 * The history with `present` taken from elsewhere and every step carried along by `carry`, so
 * undo and redo still work and keep what came from elsewhere.
 */
export function rebaseHistory<T>(h: History<T>, present: T, carry: (state: T) => T): History<T> {
  const along = (s: Step<T>) => ({ ...s, state: carry(s.state) });
  return { present, past: h.past.map(along), future: h.future.map(along) };
}

/** The history one step back; unchanged when there is nothing to undo. */
export function undo<T>(h: History<T>): History<T> {
  const step = h.past.at(-1);
  if (!step) return h;
  return {
    present: step.state,
    past: h.past.slice(0, -1),
    future: [{ state: h.present, label: step.label }, ...h.future],
  };
}

/** The history one step forward; unchanged when there is nothing to redo. */
export function redo<T>(h: History<T>): History<T> {
  const step = h.future[0];
  if (!step) return h;
  return {
    present: step.state,
    past: [...h.past, { state: h.present, label: step.label }],
    future: h.future.slice(1),
  };
}

/** "Undo move of plc-1", or undefined when there is nothing to undo. */
export function undoLabel<T>(h: History<T>): string | undefined {
  const step = h.past.at(-1);
  return step && `Undo ${step.label}`;
}

/** "Redo move of plc-1", or undefined when there is nothing to redo. */
export function redoLabel<T>(h: History<T>): string | undefined {
  const step = h.future[0];
  return step && `Redo ${step.label}`;
}
