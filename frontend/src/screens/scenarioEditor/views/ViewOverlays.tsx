import type { ViewOptions } from '../CanvasBar';
import { HostResources, type HostResourcesProps } from './HostResources';
import { LinkLegend, type LinkLegendProps } from './LinkLegend';
import { Minimap, type MinimapProps } from './Minimap';
import { visibleBox } from '../canvas/viewport';
import { useViewport, type ViewportStore } from '../canvas/viewportStore';
import { inside } from '../drawings/drawGeometry';

/** The minimap's picture, with the view it follows and that view's size in px. */
interface LiveMinimapProps extends Omit<MinimapProps, 'view' | 'onClose'> {
  viewport: ViewportStore;
  viewSize: readonly [number, number];
}

/** The minimap as the view moves, away while everything fits in the view. */
function LiveMinimap({ viewport, viewSize, ...map }: LiveMinimapProps & Pick<MinimapProps, 'onClose'>) {
  const shown = visibleBox(
    useViewport(viewport, (v) => v),
    ...viewSize,
  );
  return inside(map.world, shown) ? null : <Minimap {...map} view={shown} />;
}

export interface ViewOverlaysProps {
  view: ViewOptions;
  onViewChange: (view: ViewOptions) => void;
  /** On a medium editor the cards sit higher, clear of the canvas bar. */
  medium?: boolean;
  sampleHost: HostResourcesProps['sampleHost'];
  minimap?: LiveMinimapProps;
  legend: Omit<LinkLegendProps, 'onClose'>;
}

/**
 * The view overlays the View menu turns on, each in its own corner of the canvas: host resources
 * top right, the minimap bottom right (only when something lies outside the view), the legend
 * bottom left. Closing a card turns its View menu item off.
 */
export function ViewOverlays({
  view,
  onViewChange,
  medium = false,
  sampleHost,
  minimap,
  legend,
}: ViewOverlaysProps) {
  const close = (key: keyof ViewOptions) => () => {
    onViewChange({ ...view, [key]: false });
  };
  return (
    <div className={`sc-views${medium ? ' sc-views--medium' : ''}`}>
      {/* The end side stacks its two cards, so a short canvas never lays one over the other. */}
      <div className="sc-views__end">
        {view.resources && <HostResources sampleHost={sampleHost} onClose={close('resources')} />}
        {view.minimap && minimap && <LiveMinimap {...minimap} onClose={close('minimap')} />}
      </div>
      {view.legend && <LinkLegend {...legend} onClose={close('legend')} />}
    </div>
  );
}

/** The view after `next` on a medium editor: a card turned on closes the others, so one shows at a time. */
export function oneCardAtATime(prev: ViewOptions, next: ViewOptions): ViewOptions {
  const cards = ['resources', 'minimap', 'legend'] as const;
  const opened = cards.find((k) => next[k] && !prev[k]);
  if (!opened) return next;
  return {
    ...next,
    resources: opened === 'resources',
    minimap: opened === 'minimap',
    legend: opened === 'legend',
  };
}
