import type { IconComponent } from '../../../icons';
import { AreaIcon, BoundaryIcon, FlowIcon, ImageIcon, LabelIcon, NoteIcon } from '../../../icons';

/** The six annotation colors; each has a foreground and a tint token in every theme. */
export const ANNOTATION_COLORS = ['neutral', 'blue', 'green', 'amber', 'red', 'violet'] as const;
export type AnnotationColor = (typeof ANNOTATION_COLORS)[number];

/** The drawing tools of the Draw menu, one per drawing kind. */
export type DrawTool = 'area' | 'boundary' | 'flow' | 'note' | 'label' | 'image';

/** A rectangle in canvas px. */
export interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** A side of a node, where a flow attaches at its middle. */
export type Side = 'top' | 'right' | 'bottom' | 'left';

/** A flow end: attached to the middle of a node side, or free on the grid. */
export type FlowEnd = { node: string; side: Side } | { x: number; y: number };

interface DrawingBase {
  id: string;
  color: AnnotationColor;
  /** Locked: it can be selected, but not moved, resized or deleted. */
  locked?: boolean;
}

/** A labeled region behind the nodes: a Purdue level, a DMZ, a site. Areas nest. */
export interface AreaDrawing extends DrawingBase, Box {
  kind: 'area';
  label: string;
  dashed?: boolean;
}

/** A dashed line where trust changes, with its label. */
export interface BoundaryDrawing extends DrawingBase {
  kind: 'boundary';
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  label: string;
}

/** An orthogonal arrow with a label: a traffic flow, an attack path. */
export interface FlowDrawing extends DrawingBase {
  kind: 'flow';
  from: FlowEnd;
  to: FlowEnd;
  label: string;
  dashed?: boolean;
  /** Heads at both ends. */
  both?: boolean;
  /** Where the middle segment runs: an x for a horizontal flow, a y for a vertical one. */
  mid?: number;
}

/** A text card on top of everything. */
export interface NoteDrawing extends DrawingBase, Box {
  kind: 'note';
  text: string;
}

/** A short tag: a subnet, a VLAN, a site; its width follows its text. */
export interface LabelDrawing extends DrawingBase, Box {
  kind: 'label';
  text: string;
  /** A second, quieter line: "VLAN 10". */
  detail?: string;
}

/** A picture from the scenario's src/files: a panel photo, a P&ID. */
export interface ImageDrawing extends DrawingBase, Box {
  kind: 'image';
  /** The file's path in the scenario, shown and used as the default description. */
  path: string;
  alt: string;
}

export type Drawing = AreaDrawing | BoundaryDrawing | FlowDrawing | NoteDrawing | LabelDrawing | ImageDrawing;
export type DrawingKind = Drawing['kind'];

/** A node as the drawings see it: its name and its box. */
export interface NodeBox extends Box {
  name: string;
}

/** Each tool's menu label, single-key shortcut, icon and what it is for. */
export const TOOLS: readonly {
  tool: DrawTool;
  label: string;
  key: string;
  icon: IconComponent;
  hint: string;
}[] = [
  { tool: 'area', label: 'Area', key: 'A', icon: AreaIcon, hint: 'A labeled region behind the nodes.' },
  {
    tool: 'boundary',
    label: 'Boundary',
    key: 'B',
    icon: BoundaryIcon,
    hint: 'A dashed line where trust changes.',
  },
  {
    tool: 'flow',
    label: 'Flow',
    key: 'F',
    icon: FlowIcon,
    hint: 'An arrow with a label, attachable to nodes.',
  },
  { tool: 'note', label: 'Note', key: 'T', icon: NoteIcon, hint: 'A text card on top of everything.' },
  {
    tool: 'label',
    label: 'Label',
    key: 'G',
    icon: LabelIcon,
    hint: 'A short tag: a subnet, a VLAN, a site.',
  },
  { tool: 'image', label: 'Image', key: 'I', icon: ImageIcon, hint: 'A picture from src/files.' },
];

/** The tool whose key this is; Image needs a picture to place. */
export function toolFor(key: string, images: readonly string[] = []): DrawTool | undefined {
  const tool = TOOLS.find((t) => t.key.toLowerCase() === key.toLowerCase())?.tool;
  return tool === 'image' && images.length === 0 ? undefined : tool;
}

/** What a drawing is called in speech: "Area", "Flow". */
export const KIND_LABEL: Record<DrawingKind, string> = {
  area: 'Area',
  boundary: 'Boundary',
  flow: 'Flow',
  note: 'Note',
  label: 'Label',
  image: 'Image',
};

/** What a color is called in speech and in the swatch tooltips. */
export const COLOR_LABEL: Record<AnnotationColor, string> = {
  neutral: 'Neutral',
  blue: 'Blue',
  green: 'Green',
  amber: 'Amber',
  red: 'Red',
  violet: 'Violet',
};
