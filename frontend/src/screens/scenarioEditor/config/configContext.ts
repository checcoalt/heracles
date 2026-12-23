import type { CanvasModel } from '../canvas/model';
import { roleOf } from '../topology/radio';
import type { ProtocolInfo } from './configTypes';
import type { ConfigContext } from './sectionProps';

/** What the scenario offers a node's configuration: access points, buses, files, resolvers, protocols. */
export function configContext(
  model: CanvasModel,
  files: readonly string[],
  protocols: readonly ProtocolInfo[],
): ConfigContext {
  return {
    aps: model.nodes.flatMap((n) =>
      n.node.interfaces
        .filter((i) => i.medium === 'wifi' && roleOf(i) === 'ap' && i.ssid)
        .map((radio) => ({ node: n.node.name, radio })),
    ),
    buses: model.buses.map((b) => b.name),
    files,
    dnsNodes: model.nodes
      .filter((n) => n.node.config.runner === 'dns' || n.node.type.toLowerCase() === 'dns')
      .map((n) => n.node.name),
    protocols,
  };
}
