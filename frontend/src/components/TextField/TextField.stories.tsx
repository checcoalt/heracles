import type { Meta, StoryObj } from '@storybook/react';
import { SearchIcon } from '../../icons';
import { TextField } from './TextField';

const meta = {
  title: 'Forms/TextField',
  component: TextField,
  args: { label: 'Scenario name', hint: 'Lowercase letters, digits and hyphens.', mono: true },
  argTypes: { prefix: { control: false } },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '24rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof TextField>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};
export const Hover: Story = { args: { className: 'is-hover' } };
export const Focus: Story = { args: { className: 'is-focus' } };
export const Filled: Story = { args: { defaultValue: 'swat-stage2' } };
export const Optional: Story = {
  args: { label: 'Description', optional: true, mono: false, hint: 'Shown in the scenario list.' },
};
export const Error: Story = {
  args: { defaultValue: 'Swat', error: 'Use lowercase letters, digits and hyphens only.' },
};
export const Unavailable: Story = {
  args: {
    label: 'Image',
    defaultValue: 'openplc:3.1',
    disabledReason: 'Stop the scenario to change the image.',
  },
};
export const ReadOnly: Story = {
  args: { label: 'Node id', defaultValue: 'plc-1', readOnly: true, hint: '' },
};
export const WithUnit: Story = {
  args: { label: 'Poll interval', defaultValue: '250', suffix: 'ms', hint: 'From 10 to 60000 ms.' },
};
export const Search: Story = {
  args: {
    label: 'Search',
    type: 'search',
    mono: false,
    hint: '',
    placeholder: 'Search nodes',
    prefix: <SearchIcon className="hs-icon" aria-hidden />,
  },
};
/** A long error wraps under the field; it never widens it. */
export const LongError: Story = {
  args: {
    defaultValue: 'swat-stage1',
    error:
      'A scenario called swat-stage1 already exists in this workspace. Pick another name, or open the existing one.',
  },
};
/** The toolbar size with the label for screen readers only. */
export const Toolbar: Story = {
  args: {
    size: 'sm',
    hideLabel: true,
    label: 'Search the log',
    placeholder: 'Search the log',
    type: 'search',
  },
};
