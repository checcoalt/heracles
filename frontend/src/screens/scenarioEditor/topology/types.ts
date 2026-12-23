import type { IconComponent } from '../../../icons';
import type { NodeConfig } from '../config/configTypes';

/** The medium an interface carries; its pin and links take the medium's color. */
export type Medium = 'ethernet' | 'wifi' | 'can';

/** What a Wi-Fi radio does; monitor radios capture frames and never link. */
export type WifiRole = 'ap' | 'station' | 'mesh' | 'monitor';

/** The node edge an interface's pin sits on. */
export type Edge = 'top' | 'right' | 'bottom' | 'left';

/** How the node is drawn: the symbol far away, the wide card up close. */
export type NodeZoom = 'symbol' | 'card';

/** The run state a deployed interface reports. */
export type LinkState = 'up' | 'starting' | 'down' | 'not-associated';

/** What the runtime reports about a deployed interface; every field may still be missing. */
export interface InterfaceLive {
  state: LinkState;
  /** "rx 1.2 Mbit/s, tx 340 kbit/s". */
  traffic?: string;
  /** "0 dropped, 0 corrupted". */
  errors?: string;
  /** CAN: "412 per s". */
  frames?: string;
  /** Wi-Fi stations associated to an access point, by node name. */
  stations?: readonly string[];
  /** Not associated: "42 s". */
  since?: string;
}

/** An interface a node declares, as the canvas shows it. */
export interface NodeInterface {
  name: string;
  medium: Medium;
  /** Wi-Fi only. */
  role?: WifiRole;
  edge: Edge;
  /** The far end of its link, "sw-1 eth1"; absent when the interface is free. */
  linkedTo?: string;
  address?: string;
  gateway?: string;
  mac?: string;
  /** Link conditioning, "delay 20 ms, loss 1 percent". */
  conditioning?: string;
  ssid?: string;
  /** "6, 2437 MHz". */
  channel?: string;
  /** "WPA2 personal"; an authored secret is never shown, only that it is set. */
  security?: string;
  bridge?: string;
  /** CAN: the bus it taps, its bitrate and members. */
  bus?: string;
  bitrate?: string;
  /** Wi-Fi: the frequency in MHz; empty takes the default. */
  frequencyMhz?: number;
  /** Wi-Fi access point: the SSID is not broadcast. */
  hidden?: boolean;
  /** Wi-Fi: protected management frames. */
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
  members?: readonly string[];
  /** Present only while the scenario is deployed. */
  live?: InterfaceLive;
}

/** One signal of a group, linked to a peer node or not. */
export interface NodeSignal {
  name: string;
  /** The node at the other end, "plant-1"; absent when not linked. */
  peer?: string;
  /** The live value while running, already formatted. */
  value?: string;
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
  /** Where the node runs; VM nodes offer snapshots while deployed. */
  runtime?: 'container' | 'vm' | 'hardware';
  name: string;
  /** The library type's name: "OpenPLC". */
  type: string;
  category: string;
  icon: IconComponent;
  interfaces: readonly NodeInterface[];
  inputs?: SignalGroup;
  outputs?: SignalGroup;
  /** An AI actor node; its runs are always recorded. */
  actor?: boolean;
  /** What the configuration dialog edits; absent until the node is configured. */
  config?: NodeConfig;
  /** The library type id ("openplc"); `type` is its display name. */
  typeId?: string;
  /** The node's id on the backend: it stays when the node is renamed. */
  id?: string;
  /**
   * The backend node whose settings this one starts from, by scenario and id: itself, or the node
   * it was copied from. A save keeps what the canvas does not edit through renames and pastes.
   */
  origin?: { scenario: string; id: string };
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
