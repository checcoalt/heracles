import type { ViewOptions } from '../CanvasBar';
import { HostResources, type HostResourcesProps } from './HostResources';
import { LinkLegend, type LinkLegendProps } from './LinkLegend';
import { Minimap, fitsInView, type MinimapProps } from './Minimap';

export interface ViewOverlaysProps {
  view: ViewOptions;
  onViewChange: (view: ViewOptions) => void;
  /** On a medium editor the cards sit higher, clear of the canvas bar. */
  medium?: boolean;
  resources?: Omit<HostResourcesProps, 'onClose'>;
  minimap?: Omit<MinimapProps, 'onClose'>;
  legend?: Omit<LinkLegendProps, 'onClose'>;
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
  resources,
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
        {view.resources && <HostResources {...resources} onClose={close('resources')} />}
        {view.minimap && minimap && !fitsInView(minimap.world, minimap.view) && (
          <Minimap {...minimap} onClose={close('minimap')} />
        )}
      </div>
      {view.legend && (
        <LinkLegend
          media={legend?.media ?? []}
          signals={legend?.signals ?? false}
          onClose={close('legend')}
        />
      )}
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
