import type { Node } from '../../../api/generated/heracles/v1/topology_pb';
import type { ProtocolType } from '../../../api/generated/heracles/v1/management_pb';
import type { SceneBus, SceneLink } from '../topology/TopologyScene';
import type { Conditioning } from '../../../api/conditioning';
import type { NodeInterface, TopologyNodeData } from '../topology/types';
import type { NodeConfig, TabId } from './nodeConfig';
import type { DeclaredSignals } from './configTypes';
import type { Resource } from '../../../hooks/useResource';
import type { FileEditorCalls } from '../files/FileEditorLoader';
import type { FilesPanelProps } from '../files/FilesPanel';
import type { UploadCalls } from '../files/useUpload';
import type { FileUser } from '../files/types';

/** The read of what the nodes' code declares, by node id. */
export type SignalsRead = Pick<
  Resource<ReadonlyMap<string, DeclaredSignals>>,
  'status' | 'data' | 'failure' | 'stale' | 'reload'
>;

/** What the open scenario gives the dialog beside its canvas. */
export interface NodeSources {
  /** The calls of the Files panel: a file is written, edited and uploaded from its field with the same ones. */
  fileCalls?: FileEditorCalls & UploadCalls & Pick<FilesPanelProps, 'files' | 'folders' | 'onCreateFile'>;
  signals?: SignalsRead;
}

/** A Wi-Fi network a station can join: an access point in the scenario. */
export interface WifiNetwork {
  node: string;
  radio: NodeInterface;
}

/** What the scenario offers the dialog's choices. */
export interface ConfigContext extends NodeSources {
  aps: readonly WifiNetwork[];
  /** The CAN buses, with their members. */
  buses: readonly Pick<SceneBus, 'name' | 'members'>[];
  /** Files of src/files, for scripts, programs and the files a container gets. */
  files: readonly string[];
  /** What uses each file, by its path. */
  fileUsers: ReadonlyMap<string, readonly FileUser[]>;
  /** Nodes that serve DNS, offered as resolvers. */
  dnsNodes: readonly string[];
  /** The protocol library. */
  protocols: readonly ProtocolType[];
  /** Reads the script a deploy would run on a network node. */
  networkScript: (node: Node) => Promise<string>;
}

/** What every section of the node dialog gets. */
export interface SectionProps {
  node: TopologyNodeData;
  name: string;
  setName: (name: string) => void;
  interfaces: readonly NodeInterface[];
  setInterfaces: (next: readonly NodeInterface[]) => void;
  cfg: NodeConfig;
  /** Changes parts of the draft; a function gets the draft as it is when the change is made. */
  set: (change: Partial<NodeConfig> | ((now: NodeConfig) => Partial<NodeConfig>)) => void;
  errorOf: (key: string) => string | undefined;
  blur: (key: string) => void;
  ctx: ConfigContext;
  openTab: (tab: TabId) => void;
  /** The interface whose card opens first. */
  focusInterface?: string;
  /** The node's links; the interface cards edit the conditioning of the wired ones. */
  links: readonly SceneLink[];
  /** What each linked interface ends on, as `farEnds` reads it from the links and buses. */
  farEnds: ReadonlyMap<string, string>;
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
  /** True while the topology is locked: editing is off, while inspection and navigation stay usable. */
  readOnly?: boolean;
  /** True while the scenario is deployed. */
  deployed?: boolean;
  /** Gives a configured field, by its name on the wire, its type's default back. */
  reset?: (field: string) => void;
  /** Saves the node's type, which the library lacks, to My nodes. */
  onSaveType?: () => void;
}
