import type { Drawing } from './types';

/** A small P&ID sketch, as an image of src/files would come from the backend. */
const PID_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 160"><rect width="240" height="160" fill="#f4f1ea"/><g fill="none" stroke="#2b2b2b" stroke-width="2"><rect x="24" y="40" width="56" height="80" rx="6"/><path d="M80 80 H140"/><circle cx="156" cy="80" r="16"/><path d="M172 80 H216"/><path d="M52 40 V20 H156 V64"/></g><g font-family="monospace" font-size="11" fill="#2b2b2b"><text x="30" y="136">T-101</text><text x="142" y="112">P-101</text><text x="98" y="74">FIT</text></g></svg>`;

/** The images of src/files in the samples, by path, with what they show. */
export const SAMPLE_PICTURES: Readonly<Record<string, string>> = {
  'files/docs/p-and-id.svg': `data:image/svg+xml;utf8,${encodeURIComponent(PID_SVG)}`,
};

/**
 * Drawings over the sample topology (NEAR_NODES, 880 x 620): two Purdue areas, an IT/OT
 * boundary, an attack flow into the switch, a subnet label and a note.
 */
export const SAMPLE_DRAWINGS: readonly Drawing[] = [
  {
    id: 'area-l1',
    kind: 'area',
    color: 'blue',
    label: 'Purdue level 1',
    x: 0,
    y: 220,
    width: 560,
    height: 140,
  },
  {
    id: 'area-wireless',
    kind: 'area',
    color: 'violet',
    label: 'Wireless cell',
    dashed: true,
    x: 560,
    y: 220,
    width: 300,
    height: 380,
  },
  {
    id: 'boundary-itot',
    kind: 'boundary',
    color: 'amber',
    label: 'IT / OT',
    x1: 0,
    y1: 200,
    x2: 540,
    y2: 200,
  },
  {
    id: 'flow-attack',
    kind: 'flow',
    color: 'red',
    label: 'Modbus/TCP writes',
    dashed: true,
    from: { x: 860, y: 60 },
    to: { node: 'sw-1', side: 'right' },
  },
  {
    id: 'label-lan',
    kind: 'label',
    color: 'neutral',
    text: '10.10.0.0/24',
    detail: 'VLAN 10',
    x: 20,
    y: 120,
    width: 120,
    height: 40,
  },
  {
    id: 'note-scan',
    kind: 'note',
    color: 'amber',
    text: 'PLC scan 100 ms. Keep the CAN bitrate at 500 kbit/s.',
    x: 20,
    y: 480,
    width: 240,
    height: 80,
  },
];
