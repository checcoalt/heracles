import type { Meta, StoryObj } from '@storybook/react';
import { LINKS, NEAR_BUSES, NEAR_NODES } from '../topology/sampleTopology';
import { AnnotatedScene } from './AnnotatedScene';
import { SAMPLE_DRAWINGS, SAMPLE_IMAGES } from './sampleDrawings';
import type { Drawing } from './types';

const meta = {
  title: 'Screens/Scenario editor/Drawings/AnnotatedScene',
  component: AnnotatedScene,
  args: {
    label: 'Topology of swat-s1',
    zoom: 'card',
    width: 880,
    height: 620,
    nodes: NEAR_NODES.map((n) => ({ ...n, selected: false })),
    links: LINKS,
    buses: NEAR_BUSES,
    defaultDrawings: SAMPLE_DRAWINGS,
    images: SAMPLE_IMAGES,
  },
  parameters: { layout: 'padded' },
} satisfies Meta<typeof AnnotatedScene>;

export default meta;
type Story = StoryObj<typeof meta>;

/**
 * Areas and a boundary under the links, a dashed attack flow over them, a label and a note on
 * top. Drag an area by its label or edge: it carries the nodes inside it (Alt moves it alone).
 */
export const Overview: Story = {};

/** A selected area: eight handles, and the floating bar with color, edge, Fit to nodes, Lock, More and Delete. */
export const SelectedArea: Story = { args: { defaultSelected: 'area-l1' } };

/** A selected flow: its two ends and the middle handle that reroutes it, and the arrow-head choice. */
export const SelectedFlow: Story = { args: { defaultSelected: 'flow-attack' } };

/** A locked note: it selects, but has no handles, and the bar says why Delete is gone. */
export const Locked: Story = {
  args: {
    defaultSelected: 'note-scan',
    defaultDrawings: SAMPLE_DRAWINGS.map((d): Drawing => (d.id === 'note-scan' ? { ...d, locked: true } : d)),
  },
};

/** The Area tool is on: the hint says how to draw; drag, click, or press Enter for the default size. */
export const DrawingAnArea: Story = { args: { defaultTool: 'area' } };

/** The Flow tool: ends dropped on a node attach to the middle of its nearest side. */
export const DrawingAFlow: Story = { args: { defaultTool: 'flow' } };

/** Every kind once, in each of the six colors, with an image from src/files. */
export const EveryKind: Story = {
  args: {
    width: 880,
    height: 420,
    nodes: [],
    links: [],
    buses: [],
    defaultDrawings: [
      { id: 'a', kind: 'area', color: 'blue', label: 'DMZ', x: 20, y: 20, width: 260, height: 160 },
      {
        id: 'b',
        kind: 'boundary',
        color: 'amber',
        label: 'Trust boundary',
        x1: 300,
        y1: 60,
        x2: 560,
        y2: 60,
      },
      {
        id: 'f',
        kind: 'flow',
        color: 'red',
        label: 'Exfiltration',
        from: { x: 300, y: 140 },
        to: { x: 560, y: 180 },
      },
      {
        id: 'f2',
        kind: 'flow',
        color: 'green',
        label: 'Historian sync',
        both: true,
        from: { x: 300, y: 240 },
        to: { x: 560, y: 240 },
      },
      {
        id: 'n',
        kind: 'note',
        color: 'violet',
        text: 'Mirror port on sw-1 feeds the IDS.',
        x: 20,
        y: 220,
        width: 260,
        height: 80,
      },
      {
        id: 'l',
        kind: 'label',
        color: 'neutral',
        text: '192.168.1.0/24',
        detail: 'Corporate',
        x: 20,
        y: 320,
        width: 140,
        height: 40,
      },
      {
        id: 'i',
        kind: 'image',
        color: 'neutral',
        path: 'docs/p-and-id.svg',
        src: SAMPLE_IMAGES[0]?.src ?? '',
        alt: 'docs/p-and-id.svg',
        x: 600,
        y: 20,
        width: 240,
        height: 160,
      },
    ],
  },
};
