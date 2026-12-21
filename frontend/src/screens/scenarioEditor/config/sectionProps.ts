import type { ProtocolInfo } from './configTypes';
import type { SceneLink } from '../topology/TopologyScene';
import type { Conditioning, NodeInterface, TopologyNodeData } from '../topology/types';
import type { NodeConfig, TabId } from './nodeConfig';

/** A Wi-Fi network a station can join: an access point in the scenario. */
export interface WifiNetwork {
  node: string;
  iface: string;
  ssid: string;
  security: string;
}

/** What the scenario offers the dialog's choices. */
export interface ConfigContext {
  aps: readonly WifiNetwork[];
  buses: readonly string[];
  /** Files of src/files, for scripts, programs and seed files. */
  files: readonly string[];
  /** Nodes that serve DNS, offered as resolvers. */
  dnsNodes: readonly string[];
  /** The protocol library. */
  protocols: readonly ProtocolInfo[];
}

/** What every section of the node dialog gets. */
export interface SectionProps {
  node: TopologyNodeData;
  name: string;
  setName: (name: string) => void;
  interfaces: readonly NodeInterface[];
  setInterfaces: (next: readonly NodeInterface[]) => void;
  cfg: NodeConfig;
  set: (change: Partial<NodeConfig>) => void;
  /** New secret values typed in this draft, by key. */
  secrets: Readonly<Record<string, string>>;
  setSecret: (key: string, value: string | undefined) => void;
  errorOf: (key: string) => string | undefined;
  blur: (key: string) => void;
  ctx: ConfigContext;
  openTab: (tab: TabId) => void;
  /** The interface whose card opens first. */
  focusInterface?: string;
  /** The node's wired links, whose conditioning the interface cards edit. */
  links: readonly SceneLink[];
  /** A link's conditioning as this draft has it. */
  linkDraft: (link: SceneLink) => { aToB: Conditioning; bToA: Conditioning };
  setLinkDraft: (link: SceneLink, aToB: Conditioning, bToA: Conditioning) => void;
  /** A link's field messages, once a save was tried. */
  linkErrors: (
    link: SceneLink,
  ) =>
    | { aToB: Partial<Record<keyof Conditioning, string>>; bToA: Partial<Record<keyof Conditioning, string>> }
    | undefined;
  /** Problems of this node by tab label, from the scenario check. */
  problemsByTab: Readonly<Record<string, number>>;
  /** True while the scenario is deployed: editing is locked, while inspection and navigation stay usable. */
  readOnly?: boolean;
}
