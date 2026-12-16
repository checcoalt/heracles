import type { Meta, StoryObj } from '@storybook/react';
import { userEvent, within } from 'storybook/test';
import { CloseIcon, DownloadIcon, DuplicateIcon } from '../../icons';
import { Button } from '../Button';
import { TooltipLayer } from './TooltipLayer';

const meta = {
  title: 'Feedback/Tooltip',
  component: TooltipLayer,
  parameters: {
    docs: {
      description: {
        component:
          'One layer for the whole app. Any element with data-tip gets a tooltip: on hover after a delay, at once on keyboard focus; Esc closes it.',
      },
    },
  },
} satisfies Meta<typeof TooltipLayer>;

export default meta;
type Story = StoryObj<typeof meta>;

const triggers = (
  <div style={{ display: 'flex', gap: 'var(--space-8)', paddingTop: 'var(--space-12)' }}>
    <Button label="Close panel" variant="ghost" iconOnly icon={CloseIcon} />
    <Button label="Export" iconOnly icon={DownloadIcon} />
    <Button label="Duplicate scenario" variant="ghost" iconOnly icon={DuplicateIcon} />
  </div>
);

/** Hover or Tab onto a button. */
export const Triggers: Story = { render: () => triggers };

/** Keyboard focus opens the tooltip at once. */
export const OnFocus: Story = {
  render: () => triggers,
  play: async ({ canvasElement }) => {
    await userEvent.tab();
    within(canvasElement).getAllByRole('button')[0]?.focus();
  },
};
