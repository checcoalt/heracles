import type { IconComponent } from '../../../icons';
import type { Node, NodeType } from '../../../api/generated/heracles/v1/topology_pb';
import type { NodeConfig } from '../config/configTypes';

/** The medium an interface carries; its pin and links take the medium's color. */
export type Medium = 'ethernet' | 'wifi' | 'can';

/** What a Wi-Fi radio does; monitor radios capture frames and never link. */
export type WifiRole = 'ap' | 'station' | 'mesh' | 'monitor';

/** The node edge an interface's pin sits on. */
export type Edge = 'top' | 'right' | 'bottom' | 'left';

/** How the node is drawn: the symbol far away, the wide card up close. */
export type NodeZoom = 'symbol' | 'card';

/** An interface a node declares, as the canvas shows it. */
export interface NodeInterface {
  name: string;
  medium: Medium;
  /** Wi-Fi only. */
  role?: WifiRole;
  edge: Edge;
  address?: string;
  mac?: string;
  ssid?: string;
  /** "WPA2 personal"; an authored secret is never shown, only that it is set. */
  security?: string;
  bridge?: string;
  /** CAN: the bus it taps. */
  bus?: string;
  /** Wi-Fi: the channel's frequency, in MHz. */
  frequencyMhz?: number;
  /** Wi-Fi access point: the SSID is not broadcast. */
  hidden?: boolean;
  /** Wi-Fi with WPA2-PSK: protected management frames. */
  pmf?: boolean;
  /** Wi-Fi: the passphrase, never shown. */
  passphrase?: string;
  /** Wi-Fi enterprise access point: the RADIUS shared secret, never shown. */
  radiusSecret?: string;
  /** Wi-Fi: a real host radio instead of a simulated one. */
  hostRadio?: string;
  /** Wi-Fi access point: which stations may join. */
  macFilter?: 'none' | 'allow' | 'deny';
  macList?: readonly string[];
  /** Wi-Fi enterprise modes: the RADIUS server, the EAP method and the station's credentials. */
  enterprise?: {
    radius: string;
    eap: string;
    identity: string;
    password?: string;
    clientCert?: string;
    clientKey?: string;
    caCert?: string;
  };
}

/** One signal of a group, linked to a peer node or not. */
export interface NodeSignal {
  name: string;
  /** The node at the other end, "plant-1"; absent when not linked. */
  peer?: string;
}

/** The inputs or outputs of a node, drawn as one diamond on its side. */
export interface SignalGroup {
  /** Every signal the node declares on this side. */
  total: number;
  /** The linked ones, in declaration order. */
  signals: readonly NodeSignal[];
}

/** A node of the topology, as the canvas draws it. */
export interface TopologyNodeData {
  name: string;
  /** The library type's name: "OpenPLC". */
  type: string;
  category: string;
  icon: IconComponent;
  interfaces: readonly NodeInterface[];
  inputs?: SignalGroup;
  outputs?: SignalGroup;
  /** What the configuration dialog edits. */
  config: NodeConfig;
  /** The library type id ("openplc"); `type` is its display name. */
  typeId?: string;
  /** The node's id on the backend: it stays when the node is renamed. */
  id?: string;
  /**
   * The backend's node this one was read, added or copied from. `config` is read from it, and a
   * save writes `config` onto it, so what the editor does not show is kept.
   */
  wire: Node;
  /** The scenario's descriptor of its type, which gives what `wire` does not configure. */
  descriptor?: NodeType;
}

/** Where a node of a type runs; a bus type places a shared medium (a CAN bus), not a node. */
export type NodeRuntime = 'container' | 'vm' | 'hardware' | 'bus';

/** An interface a new node of a type starts with. */
export interface LibraryInterface {
  name: string;
  medium: Medium;
  /** The radio's role, for Wi-Fi. */
  role?: WifiRole;
  /** The type's radio settings (SSID, channel, security), which a new node starts with. */
  radio?: Partial<NodeInterface>;
}

/** A node type the library offers, built in or from My nodes. */
export interface LibraryType {
  id: string;
  name: string;
  /** The library category; "custom" for My nodes. */
  category: string;
  icon: IconComponent;
  /** What the type is for, in a sentence or two. */
  description?: string;
  /** Shipped with Heracles or made in My nodes; absent reads from the category. */
  origin?: 'builtin' | 'custom';
  runtime?: NodeRuntime;
  /** What the node is made from: its image, its build, or its disk image. */
  source?: { label: 'Image' | 'Build' | 'Disk image'; value: string };
  interfaces?: readonly LibraryInterface[];
  /** The settings a node added from the type starts with. */
  config: NodeConfig;
  /** The backend's type, whose node `config` is read from. */
  descriptor: NodeType;
}

/**
 * What one direction of a wired link does to its frames; an absent field is "none", so an empty
 * object is a clean direction.
 */
export interface Conditioning {
  /** Fixed latency added to every frame. */
  delayMs?: number;
  /** Random variation around the delay; it needs a delay. */
  jitterMs?: number;
  /** Probability, 0 to 100, that a frame is dropped. */
  lossPercent?: number;
  /** Probability, 0 to 100, that a frame has a bit flipped. */
  corruptPercent?: number;
  /** Bandwidth cap; absent is line rate. */
  rateBitsPerSec?: number;
}
