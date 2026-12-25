import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { oneAtATime } from '../../api/oneAtATime';
import type { OpenScenario } from '../../api/topology';
import type { CanvasApi, CanvasModel } from './canvas/useCanvas';
import { useAutosave, type Autosave } from './useAutosave';

/**
 * Keeps the canvas saved and in sync with other clients. Edits are saved as they come; a save that
 * meets a newer copy merges it in and saves the merge. Saves made elsewhere arrive through the
 * scenario's watch and are merged into the canvas as they happen, once a gesture in progress ends.
 * `filesChanged` hears each of them, met by a save or by the watch, to read again what else is on
 * screen. `deleted` says that the scenario is gone.
 */
export function useScenarioSync(
  opened: OpenScenario,
  engine: CanvasApi,
  filesChanged: () => void,
): Autosave<CanvasModel> & { deleted: boolean } {
  // The latest canvas and autosave, read when a merge lands rather than when it was asked for.
  const canvas = useRef(engine);
  const saver = useRef<Autosave<CanvasModel> | null>(null);
  const files = useRef(filesChanged);
  const waiting = useRef(false);

  /**
   * Brings the newest saved copy into the canvas; it is saved again only if this tab added to it.
   * One read at a time, so an older answer never lands last.
   */
  const pull = useMemo(
    () =>
      // eslint-disable-next-line react-hooks/refs -- the refs are read when a copy lands, not here
      oneAtATime(async () => {
        const theirs = await opened.latest();
        if (!theirs) return;
        const merged = opened.rebase(canvas.current.model, theirs);
        canvas.current.adopt(merged.model, merged.changed);
        if (!merged.pending) saver.current?.accept(merged.model);
      }),
    [opened],
  );

  // The save after a merge makes the revision this tab's own: the watch may not report the merged one.
  const merge = useCallback(async () => {
    await pull();
    files.current();
  }, [pull]);

  const autosave = useAutosave(engine.model, opened.save, merge);
  useEffect(() => {
    canvas.current = engine;
    saver.current = autosave;
    files.current = filesChanged;
  });

  // A save made elsewhere: merged now, or once the gesture in progress ends.
  const pullSoon = useCallback(() => {
    if (canvas.current.gesturing) waiting.current = true;
    else void pull().catch(() => undefined);
  }, [pull]);
  useEffect(() => {
    if (engine.gesturing || !waiting.current) return;
    waiting.current = false;
    void pull().catch(() => undefined);
  }, [engine.gesturing, pull]);

  const [deleted, setDeleted] = useState(false);
  useEffect(
    () =>
      opened.watch(
        () => {
          pullSoon();
          files.current();
        },
        () => {
          setDeleted(true);
        },
      ),
    [opened, pullSoon],
  );

  return { ...autosave, deleted };
}
