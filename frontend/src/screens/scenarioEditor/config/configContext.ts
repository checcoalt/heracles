import type { CanvasModel } from '../canvas/model';
import { roleOf } from '../topology/radio';
import type { ProtocolType } from '../../../api/generated/heracles/v1/management_pb';
import { networkScript } from '../../../api/networkScript';
import type { ConfigContext } from './sectionProps';

/** What the scenario offers a node's configuration: access points, buses, files, resolvers, protocols, scripts. */
export function configContext(
  model: CanvasModel,
  files: readonly string[],
  protocols: readonly ProtocolType[],
): ConfigContext {
  return {
    aps: model.nodes.flatMap((n) =>
      n.node.interfaces
        .filter((i) => i.medium === 'wifi' && roleOf(i) === 'ap' && i.ssid)
        .map((radio) => ({ node: n.node.name, radio })),
    ),
    buses: model.buses.map((b) => ({
      name: b.name,
      members: model.nodes
        .filter((n) => n.node.interfaces.some((i) => i.medium === 'can' && i.bus === b.name))
        .map((n) => n.node.name),
    })),
    files,
    dnsNodes: model.nodes.filter((n) => n.node.wire.runtime === 'dns').map((n) => n.node.name),
    protocols,
    networkScript,
  };
}
