import { composeStory, setProjectAnnotations, type Meta, type StoryObj } from '@storybook/react';
import { render } from '@testing-library/react';
import axe from 'axe-core';
import { describe, expect, it } from 'vitest';
import preview from '../../.storybook/preview';

setProjectAnnotations(preview);

type StoryModule = Record<string, StoryObj> & { default: Meta };
const modules = import.meta.glob<StoryModule>(
  ['../components/**/*.stories.tsx', '../features/**/*.stories.tsx', '../screens/**/*.stories.tsx'],
  { eager: true },
);

// jsdom has no layout or rendered colors: contrast is checked on the tokens instead.
const OPTIONS: axe.RunOptions = {
  runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] },
  rules: { 'color-contrast': { enabled: false } },
};

describe.each(Object.entries(modules))('%s', (_file, module) => {
  const stories = Object.entries(module)
    .filter(([name]) => name !== 'default')
    .map(([name, story]) => [name, composeStory(story, module.default, undefined, name)] as const);

  it.each(stories)(
    '%s has no accessibility violations',
    async (_name, Story) => {
      const { container } = render(<Story />);
      await Story.play?.({ canvasElement: container });
      const { violations } = await axe.run(container, OPTIONS);
      const found = violations.map(
        (v) => `${v.id}: ${v.help} (${v.nodes.map((n) => n.target.join(' ')).join(', ')})`,
      );
      expect(found).toEqual([]);
      // Axe on a large story takes seconds on a busy machine; a timeout would leave it running
      // and fail every later story with "Axe is already running".
    },
    30_000,
  );
});
