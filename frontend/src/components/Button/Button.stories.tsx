import type { Meta, StoryObj } from '@storybook/react';
import { DeployIcon, DownloadIcon, PlusIcon, TextSizeIcon, TrashIcon, UploadIcon } from '../../icons';
import { MemoryRouter } from 'react-router-dom';
import { Button } from './Button';
import { ButtonLink } from './ButtonLink';

const meta = {
  title: 'Actions/Button',
  component: Button,
  args: { label: 'Deploy', variant: 'primary' },
  argTypes: { icon: { control: false } },
} satisfies Meta<typeof Button>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Primary: Story = { args: { icon: DeployIcon } };
export const Secondary: Story = { args: { label: 'Import', variant: 'secondary', icon: UploadIcon } };
export const Ghost: Story = { args: { label: 'Cancel', variant: 'ghost' } };
export const Danger: Story = { args: { label: 'Delete scenario', variant: 'danger', icon: TrashIcon } };

/** Every variant in every forced state: enabled, hover, pressed, focus-visible, busy, unavailable. */
export const States: Story = {
  render: () => (
    <div style={{ display: 'grid', gap: 'var(--space-3)' }}>
      {(['primary', 'secondary', 'ghost', 'danger'] as const).map((variant) => (
        <div key={variant} style={{ display: 'flex', flexWrap: 'wrap', gap: 'var(--space-3)' }}>
          <Button label="Enabled" variant={variant} />
          <Button label="Hover" variant={variant} className="is-hover" />
          <Button label="Pressed" variant={variant} className="is-active" />
          <Button label="Focus" variant={variant} className="is-focus" />
          <Button label="Busy" variant={variant} busy />
          <Button label="Unavailable" variant={variant} disabledReason="Stop the scenario first." />
        </div>
      ))}
    </div>
  ),
};

export const Sizes: Story = {
  render: () => (
    <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-3)' }}>
      <Button label="Add node" size="sm" icon={PlusIcon} />
      <Button label="Add node" icon={PlusIcon} />
      <Button label="Add node" size="lg" icon={PlusIcon} />
    </div>
  ),
};

/** The label is the accessible name and the tooltip. */
export const IconOnly: Story = {
  args: { label: 'Export', variant: 'secondary', icon: DownloadIcon, iconOnly: true },
};

/** A spinner replaces the icon; clicks are ignored until the action ends. */
export const Busy: Story = { args: { icon: DeployIcon, busy: true } };

/** Focusable, ignores clicks, and says why under it, as its description. */
export const Unavailable: Story = {
  args: { disabledReason: 'Stop the running scenario before you deploy it again.' },
};

/** A toggle that is on. */
export const Pressed: Story = {
  args: { label: 'Text 200%', variant: 'secondary', size: 'sm', icon: TextSizeIcon, 'aria-pressed': true },
};

/** The same look on a real link to a page of the app. */
export const AsLink: Story = {
  render: () => (
    <MemoryRouter>
      <div style={{ display: 'flex', gap: 'var(--space-3)' }}>
        <ButtonLink label="Open scenarios" to="/scenarios" variant="primary" />
        <ButtonLink label="Go to scenarios" to="/scenarios" />
      </div>
    </MemoryRouter>
  ),
};

/** Long labels wrap; they are never cut. */
export const LongLabel: Story = {
  args: { label: 'Deploy the scenario again with the saved node settings', variant: 'secondary' },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '16rem' }}>
        <Story />
      </div>
    ),
  ],
};
