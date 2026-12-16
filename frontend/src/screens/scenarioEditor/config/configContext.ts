import type { CanvasModel } from '../canvas/model';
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
        .filter((i) => i.medium === 'wifi' && (i.role ?? 'ap') === 'ap' && i.ssid)
        .map((i) => ({
          node: n.node.name,
          iface: i.name,
          ssid: i.ssid ?? '',
          security: i.security ?? 'open',
        })),
    ),
    buses: model.buses.map((b) => b.name),
    files,
    dnsNodes: model.nodes
      .filter((n) => n.node.config?.runner === 'dns' || n.node.type.toLowerCase() === 'dns')
      .map((n) => n.node.name),
    protocols,
  };
}
