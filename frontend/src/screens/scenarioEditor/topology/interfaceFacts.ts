import type { Medium, NodeInterface, NodeSignal, SignalGroup, WifiRole } from './types';

/** How a status word is drawn: neutral or good. */
export type FactTone = 'neutral' | 'success';

/** What the hover card shows about one pin. */
export interface PinFacts {
  /** "Ethernet", "Wi-Fi, access point". */
  medium: string;
  status: { word: string; tone: FactTone };
  rows: readonly (readonly [string, string, 'muted'?])[];
  /** What a double click does, or what to do about a problem. */
  foot: string;
}

export const MEDIUM: Record<Medium, string> = { ethernet: 'Ethernet', wifi: 'Wi-Fi', can: 'CAN' };
export const ROLE: Record<WifiRole, string> = {
  ap: 'access point',
  station: 'station',
  mesh: 'mesh',
  monitor: 'monitor',
};

/** "Ethernet", "Wi-Fi, station". */
export function mediumLabel(iface: Pick<NodeInterface, 'medium' | 'role'>): string {
  const base = MEDIUM[iface.medium];
  return iface.medium === 'wifi' && iface.role ? `${base}, ${ROLE[iface.role]}` : base;
}

/**
 * The hover card of an interface, linked to the far end `linkedTo` or free: its medium, whether it is
 * linked, and the fields it sets (and only those). Secrets are never values: only that they are set.
 */
export function interfaceFacts(iface: NodeInterface, linkedTo?: string): PinFacts {
  const rows: [string, string, 'muted'?][] = [];
  const add = (k: string, v: string | undefined, tone?: 'muted') => {
    if (v !== undefined && v !== '') rows.push(tone ? [k, v, tone] : [k, v]);
  };
  const monitor = iface.medium === 'wifi' && iface.role === 'monitor';
  const configure =
    iface.medium === 'can' ? 'Double click: configure the bus' : `Double click: configure ${iface.name}`;
  let foot = configure;

  if (iface.medium === 'can') {
    add('Bus', iface.bus);
  } else if (iface.medium === 'wifi') {
    add('SSID', iface.ssid);
    if (iface.role === 'station') add('Access point', linkedTo);
    if (iface.role === 'mesh') add('Peers', linkedTo);
    if (!monitor) add('Address', iface.address);
    add('Security', iface.security);
    add('Bridge', iface.bridge);
    if (monitor) add('Use', 'raw frames for a tool in the node');
  } else {
    if (iface.address) add('Address', iface.address);
    else add('Address', 'No address', 'muted');
    add('MAC', iface.mac ?? (linkedTo ? undefined : 'derived at deploy'), iface.mac ? undefined : 'muted');
    add('Linked to', linkedTo);
  }

  let status: PinFacts['status'];
  if (monitor) {
    status = { word: 'Capture only', tone: 'neutral' };
    foot = `A monitor radio never links. ${configure}`;
  } else if (linkedTo || iface.medium === 'can') {
    status = { word: 'Linked', tone: 'neutral' };
  } else {
    status = { word: 'Free', tone: 'neutral' };
    foot = `Drag from it to link. ${configure}`;
  }
  return { medium: mediumLabel(iface), status, rows, foot };
}

/** The hover card of a signal group: the linked signals with their peer. */
export function signalFacts(side: 'Inputs' | 'Outputs', group: SignalGroup, live: boolean): PinFacts {
  const linked = group.signals.filter((s): s is NodeSignal & { peer: string } => s.peer !== undefined);
  const rows: [string, string, 'muted'?][] = linked.map((s) => [
    s.name,
    `${side === 'Inputs' ? 'from' : 'to'} ${s.peer}`,
  ]);
  const rest = group.total - linked.length;
  if (rest > 0) rows.push(['Not linked', `${String(rest)} more`, 'muted']);
  return {
    medium: `${String(group.total)} signals, ${String(linked.length)} linked`,
    status: live
      ? { word: 'Live', tone: 'success' }
      : { word: linked.length > 0 ? 'Linked' : 'Free', tone: 'neutral' },
    rows,
    foot: 'Hover to fan out. Double click: configure the signals',
  };
}
