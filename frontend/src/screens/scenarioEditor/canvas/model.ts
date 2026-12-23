import type { Drawing } from '../drawings/types';
import type { PlacedNode, SceneBus, SceneLink } from '../topology/TopologyScene';

/** What the canvas holds that copy and paste move around. */
export interface CanvasContent {
  nodes: readonly PlacedNode[];
  links: readonly SceneLink[];
  drawings: readonly Drawing[];
}

/** The whole canvas: what copy and paste move, plus the CAN buses, which are not copied. */
export interface CanvasModel extends CanvasContent {
  buses: readonly SceneBus[];
}
