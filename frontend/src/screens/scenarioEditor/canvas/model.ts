import type { SceneBus } from '../topology/TopologyScene';
import type { CanvasContent } from './clipboard';

/** The whole canvas: what copy and paste move, plus the CAN buses, which are not copied. */
export interface CanvasModel extends CanvasContent {
  buses: readonly SceneBus[];
}
