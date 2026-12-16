import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { IconPicker } from './IconPicker';

/** An IconPicker that keeps its own choice. */
function Live({ initial = 'GlassWater', hint }: { initial?: string; hint?: string }) {
  const [value, setValue] = useState(initial);
  return <IconPicker label="Icon" value={value} onChange={setValue} {...(hint ? { hint } : {})} />;
}

const meta = {
  title: 'Forms/IconPicker',
  component: Live,
} satisfies Meta<typeof Live>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Chosen: Story = {};

/** No icon chosen: the scenario gets the default. */
export const Default: Story = { args: { initial: '' } };

export const WithHint: Story = { args: { hint: 'Shown in the scenario list and the editor tab.' } };

/** A technology logo chosen: logos are filled glyphs from Simple Icons, stored as "si:" and a slug. */
export const Logo: Story = { args: { initial: 'si:docker' } };
