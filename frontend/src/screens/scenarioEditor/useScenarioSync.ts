import { useCallback, useEffect, useRef } from 'react';
import type { OpenScenario } from '../../api/topology';
import { ScenarioSourcePart } from '../../api/generated/heracles/v1/management_pb';
import type { CanvasApi, CanvasModel } from './canvas/useCanvas';
import { useAutosave, type Autosave } from './useAutosave';

/** The parts of a change that touch the canvas: the topology, or a node type it places. */
const CANVAS_PARTS: ReadonlySet<ScenarioSourcePart> = new Set([
  ScenarioSourcePart.DESCRIPTOR,
  ScenarioSourcePart.NODE_TYPES,
]);

/**
 * Keeps the canvas saved and in sync with other clients. Edits are saved as they come; a save that
 * meets a newer copy merges it in and saves the merge. Saves made elsewhere arrive through the
 * scenario's watch and are merged into the canvas as they happen, once a gesture in progress ends;
 * `filesChanged` hears the ones that touched the scenario's files.
 */
export function useScenarioSync(
  opened: OpenScenario,
  engine: CanvasApi,
  filesChanged?: () => void,
): Autosave<CanvasModel> {
  // The latest canvas and autosave, read when a merge lands rather than when it was asked for.
  const canvas = useRef(engine);
  const saver = useRef<Autosave<CanvasModel> | null>(null);
  const waiting = useRef(false);

  /** Brings the newest saved copy into the canvas; it is saved again only if this tab added to it. */
  const pull = useCallback(async () => {
    const theirs = await opened.latest();
    if (!theirs) return;
    const merged = opened.rebase(canvas.current.model, theirs);
    canvas.current.adopt(merged.model, merged.changed);
    if (!merged.pending) saver.current?.accept(merged.model);
  }, [opened]);

  const autosave = useAutosave(engine.model, opened.save, pull);
  useEffect(() => {
    canvas.current = engine;
    saver.current = autosave;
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

  const files = useRef(filesChanged);
  useEffect(() => {
    files.current = filesChanged;
  });
  useEffect(
    () =>
      opened.watch((_revision, parts) => {
        // A change that does not say what it touched may have touched anything.
        if (parts.length === 0 || parts.some((p) => CANVAS_PARTS.has(p))) pullSoon();
        if (parts.length === 0 || parts.includes(ScenarioSourcePart.FILES)) files.current?.();
      }),
    [opened, pullSoon],
  );

  return autosave;
}
