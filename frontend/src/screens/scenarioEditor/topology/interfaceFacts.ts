import type { Medium, NodeInterface, NodeSignal, SignalGroup, WifiRole } from './types';

/** How a status word is drawn: neutral, good, in progress or a problem. */
export type FactTone = 'neutral' | 'success' | 'progress' | 'warning';

/** What the hover card shows about one pin. */
export interface PinFacts {
  /** "Ethernet", "Wi-Fi, access point". */
  medium: string;
  status: { word: string; tone: FactTone };
  rows: readonly (readonly [string, string, ('muted' | 'warning')?])[];
  /** What a double click does, or what to do about a problem. */
  foot: string;
}

const MEDIUM: Record<Medium, string> = { ethernet: 'Ethernet', wifi: 'Wi-Fi', can: 'CAN' };
const ROLE: Record<WifiRole, string> = {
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

/** "2 associated: flow-3, cam-1". */
function associated(names: readonly string[]): string {
  return `${String(names.length)} associated${names.length > 0 ? `: ${names.join(', ')}` : ''}`;
}

/**
 * The hover card of an interface: its medium, its state, the fields it sets (and only those), and
 * the live state while deployed. Secrets are never values: only that they are set.
 */
export function interfaceFacts(iface: NodeInterface): PinFacts {
  const rows: [string, string, ('muted' | 'warning')?][] = [];
  const add = (k: string, v: string | undefined, tone?: 'muted' | 'warning') => {
    if (v !== undefined && v !== '') rows.push(tone ? [k, v, tone] : [k, v]);
  };
  const monitor = iface.medium === 'wifi' && iface.role === 'monitor';
  const configure =
    iface.medium === 'can' ? 'Double click: configure the bus' : `Double click: configure ${iface.name}`;
  let foot = configure;

  if (iface.medium === 'can') {
    add('Bus', iface.bus);
    add('Bitrate', iface.bitrate);
    if (iface.members) add('Members', `${String(iface.members.length)}: ${iface.members.join(', ')}`);
  } else if (iface.medium === 'wifi') {
    add('SSID', iface.ssid);
    add('Channel', iface.channel);
    if (iface.role === 'station') add('Access point', iface.linkedTo);
    if (iface.role === 'mesh') add('Peers', iface.linkedTo);
    if (!monitor) add('Address', iface.address);
    add('Security', iface.security);
    add('Bridge', iface.bridge);
    if (monitor) add('Use', 'raw frames for a tool in the node');
  } else {
    if (iface.address) add('Address', iface.address);
    else add('Address', 'No address', 'muted');
    add('Gateway', iface.gateway);
    add(
      'MAC',
      iface.mac ?? (iface.linkedTo ? undefined : 'derived at deploy'),
      iface.mac ? undefined : 'muted',
    );
    add('Linked to', iface.linkedTo);
    add('Conditioning', iface.conditioning);
  }

  const live = iface.live;
  let status: PinFacts['status'];
  if (monitor) {
    status = { word: 'Capture only', tone: 'neutral' };
    foot = `A monitor radio never links. ${configure}`;
  } else if (live) {
    switch (live.state) {
      case 'up':
        status = { word: 'Up', tone: 'success' };
        break;
      case 'starting':
        status = { word: 'Starting', tone: 'progress' };
        break;
      case 'down':
        status = { word: 'Down', tone: 'warning' };
        break;
      case 'not-associated':
        status = { word: 'Not associated', tone: 'warning' };
        foot = 'The access point is not answering. Open its logs.';
        break;
    }
    if (live.stations) add('Stations', associated(live.stations));
    if (live.state === 'not-associated')
      add('Since', live.since ? `${live.since}, retrying` : 'retrying', 'warning');
    else if (live.state === 'starting') add('Traffic', 'Waiting', 'muted');
    else {
      add('Traffic', live.traffic);
      add('Errors', live.errors);
      add('Frames', live.frames);
    }
  } else if (iface.linkedTo || iface.medium === 'can') {
    status = { word: 'Linked', tone: 'neutral' };
  } else {
    status = { word: 'Free', tone: 'neutral' };
    foot = `Drag from it to link. ${configure}`;
  }
  return { medium: mediumLabel(iface), status, rows, foot };
}

/** The hover card of a signal group: the linked signals with their peer and live value. */
export function signalFacts(side: 'Inputs' | 'Outputs', group: SignalGroup, live: boolean): PinFacts {
  const linked = group.signals.filter((s): s is NodeSignal & { peer: string } => s.peer !== undefined);
  const rows: [string, string, ('muted' | 'warning')?][] = linked.map((s) => [
    s.name,
    s.value !== undefined
      ? `${s.value}, ${side === 'Inputs' ? 'from' : 'to'} ${s.peer}`
      : `${side === 'Inputs' ? 'from' : 'to'} ${s.peer}`,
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
