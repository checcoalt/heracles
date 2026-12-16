import type { Problem } from '../types';

/** What a problem's row offers: build the images, or configure its node or bus at a section. */
export type ProblemAction =
  | { kind: 'build'; label: 'Build images' }
  | {
      kind: 'configure';
      label: 'Configure';
      target: 'node' | 'bus';
      name: string;
      section?: string;
      /** The interface card to open, on Interfaces. */
      iface?: string;
    };

/**
 * The one action of a problem's row, read from its target alone, so a new backend rule needs no
 * change here; a problem of the whole scenario has none.
 */
export function problemAction(p: Problem): ProblemAction | undefined {
  switch (p.target.kind) {
    case 'image':
      return { kind: 'build', label: 'Build images' };
    case 'node':
    case 'bus':
      return {
        kind: 'configure',
        label: 'Configure',
        target: p.target.kind,
        name: p.target.name,
        ...(p.section ? { section: p.section } : {}),
        ...(p.iface ? { iface: p.iface } : {}),
      };
    case 'scenario':
      return undefined;
  }
}

/** "1 problem", "4 problems". */
export function problemsWord(n: number): string {
  return `${String(n)} ${n === 1 ? 'problem' : 'problems'}`;
}

const KIND: Record<Problem['target']['kind'], string> = {
  node: 'Node',
  bus: 'Bus',
  image: 'Image',
  scenario: 'Scenario',
};

/** "Node", "Bus", "Image", "Scenario". */
export function targetKindLabel(kind: Problem['target']['kind']): string {
  return KIND[kind];
}

/** "Checked after the last save, 10:42." */
export function checkedNote(at: Date | undefined): string {
  if (!at) return 'Checked after the last save.';
  const hh = String(at.getHours()).padStart(2, '0');
  const mm = String(at.getMinutes()).padStart(2, '0');
  return `Checked after the last save, ${hh}:${mm}.`;
}
