import type { ChapterContent, TutorialSectionMeta, TutorialTemplate } from './types';

// Small, fixed data for tests and stories: two sections, a long title, a chapter with a diagram.

export const TEST_SECTIONS: TutorialSectionMeta[] = [
  {
    id: 'basics',
    title: 'Getting Started',
    description: 'One scenario grown chapter by chapter.',
    chapters: [
      {
        slug: 'tour',
        title: 'A Tour of Heracles',
        subtitle: 'Where things are',
        topics: ['Interface'],
        minutes: 6,
      },
      {
        slug: 'first',
        title: 'Your First Process',
        subtitle: 'A water tank',
        topics: ['Plant Node', 'Signals'],
        minutes: 9,
      },
      {
        slug: 'loop',
        title: 'Closing the Loop',
        subtitle: 'A PLC holds the level',
        topics: ['Controller', 'Signals'],
        minutes: 8,
      },
    ],
  },
  {
    id: 'wireless',
    title: 'Wireless Networks',
    description: 'Access points, stations and what a monitor interface sees.',
    chapters: [
      {
        slug: 'wifi',
        title: 'A wireless network with an unusually long chapter title that has to wrap on narrow windows',
        subtitle: 'An access point and two stations',
        topics: ['Wi-Fi'],
        minutes: 12,
      },
    ],
  },
];

export const TEST_TEMPLATE: TutorialTemplate = {
  id: 'loop',
  name: 'Closing the Loop',
  description: 'A PLC holds the tank at a setpoint.',
  icon: 'GlassWater',
  nodes: 2,
  requirements: [],
};

export const TEST_SVG =
  '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 40" width="240"><rect width="120" height="40" style="fill:var(--bg-raised, #1B1B27)"/><text x="10" y="25" style="fill:var(--text-primary, #ECECF4)">tank to plc</text></svg>';

export const TEST_CONTENT: ChapterContent = {
  markdown: [
    '## Goal',
    '',
    'Hold the **tank** at a setpoint.',
    '',
    '## Try it yourself',
    '',
    '```heracles-scenario',
    'template: loop',
    '```',
    '',
    '## Topology',
    '',
    '![Diagram of tank, plc](loop.svg)',
    '',
    '## Steps',
    '',
    '1. Open the scenario.',
    '2. Run `heracles deploy`.',
  ].join('\n'),
  images: { 'loop.svg': TEST_SVG },
};

/** A storage kept in memory. */
export function memoryStorage(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial));
  return {
    getItem: (k: string) => data.get(k) ?? null,
    setItem: (k: string, v: string) => {
      data.set(k, v);
    },
    removeItem: (k: string) => {
      data.delete(k);
    },
    data,
  };
}

/** A storage the browser refuses, as in some private modes. */
export const blockedStorage = {
  getItem: (): string | null => {
    throw new Error('blocked');
  },
  setItem: () => {
    throw new Error('blocked');
  },
  removeItem: () => {
    throw new Error('blocked');
  },
};
