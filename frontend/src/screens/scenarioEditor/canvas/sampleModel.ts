import { SAMPLE_DRAWINGS } from '../drawings/sampleDrawings';
import { LINKS, NEAR_BUSES, NEAR_NODES } from '../topology/sampleTopology';
import type { CanvasModel } from './useCanvas';

/** The sample topology with its drawings, nothing selected: for the screen, stories and tests. */
export const SAMPLE_MODEL: CanvasModel = {
  nodes: NEAR_NODES.map((n) => ({ ...n, selected: false })),
  links: LINKS,
  buses: NEAR_BUSES,
  drawings: SAMPLE_DRAWINGS,
};
