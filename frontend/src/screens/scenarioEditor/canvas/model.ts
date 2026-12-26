import type { Drawing } from '../drawings/types';
import type { PlacedNode, SceneBus, SceneLink } from '../topology/TopologyScene';

/** The whole canvas. */
export interface CanvasModel {
  nodes: readonly PlacedNode[];
  links: readonly SceneLink[];
  buses: readonly SceneBus[];
  drawings: readonly Drawing[];
}
