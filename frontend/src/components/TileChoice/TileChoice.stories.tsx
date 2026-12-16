import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { ThemePreview } from './ThemePreview';
import { TileChoice, type Tile } from './TileChoice';

const THEMES: readonly Tile[] = [
  { value: 'system', label: 'System', preview: <ThemePreview theme="system" /> },
  { value: 'dark', label: 'Dark', preview: <ThemePreview theme="dark" /> },
  { value: 'light', label: 'Light', preview: <ThemePreview theme="light" /> },
  { value: 'high-contrast', label: 'High contrast', preview: <ThemePreview theme="high-contrast" /> },
];

const meta = {
  title: 'Forms/TileChoice',
  component: TileChoice,
  args: { label: 'Theme', tiles: THEMES, value: 'system', onChange: () => undefined },
  argTypes: { tiles: { control: false } },
  render: function Render(args) {
    const [value, setValue] = useState(args.value);
    return <TileChoice {...args} value={value} onChange={setValue} />;
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: 'var(--size-measure)' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof TileChoice>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The theme chooser of Settings: arrows move the choice, the chosen tile has an accent edge and a check. */
export const Themes: Story = {};

export const DarkChosen: Story = { args: { value: 'dark' } };

/** With a hint under the name. */
export const WithHint: Story = {
  args: { hint: 'System follows the light, dark and contrast settings of your operating system.' },
};

/** Name hidden when the surrounding row already shows it. */
export const HiddenLabel: Story = { args: { hideLabel: true } };

/** A narrow container: the tiles wrap two by two, then one per line. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ width: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};

/** Long names and descriptions wrap inside their tile. */
export const LongContent: Story = {
  args: {
    label: 'Default layout of new scenarios',
    value: 'b',
    tiles: [
      {
        value: 'a',
        label: 'Canvas with the inspector docked on the right',
        description: 'Best on wide screens.',
        preview: <ThemePreview theme="dark" />,
      },
      {
        value: 'b',
        label: 'Canvas only',
        description: 'The inspector opens over the canvas when a node is selected, and closes with Escape.',
        preview: <ThemePreview theme="light" />,
      },
    ],
  },
};
