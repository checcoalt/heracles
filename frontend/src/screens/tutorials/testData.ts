import { writeStored } from '../../storage/local';
import { PROGRESS_KEY, type ProgressData } from './progress';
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

/** Starts from the progress a reader left, for a test or a story. */
export function keepProgress(progress: ProgressData): void {
  writeStored(PROGRESS_KEY, JSON.stringify(progress));
}

/** Makes the browser refuse its storage, as with cookies blocked; returns what allows it again. */
export function blockStorage(): () => void {
  const own = Object.getOwnPropertyDescriptor(window, 'localStorage');
  Object.defineProperty(window, 'localStorage', {
    configurable: true,
    get: () => {
      throw new DOMException('denied', 'SecurityError');
    },
  });
  return () => {
    if (own) Object.defineProperty(window, 'localStorage', own);
    else Reflect.deleteProperty(window, 'localStorage');
  };
}
