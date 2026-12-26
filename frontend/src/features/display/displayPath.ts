/** The route of a vm's display page. */
export const DISPLAY_ROUTE = '/scenarios/:id/nodes/:node/display';

/** The address of `node`'s display page, which opens in its own browser tab. */
export function displayPath(scenario: string, node: string): string {
  return `/scenarios/${encodeURIComponent(scenario)}/nodes/${encodeURIComponent(node)}/display`;
}
