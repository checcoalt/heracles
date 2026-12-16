import type { Meta, StoryObj } from '@storybook/react';
import { LogIcon } from '../../icons';
import { Button } from '../Button';
import { Progress, Steps } from './Progress';

const meta = {
  title: 'Feedback/Progress',
  component: Progress,
  args: { label: 'Importing scenario', value: 23 / 36, valueText: '23 of 36 nodes' },
  argTypes: { action: { control: false } },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '28rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Progress>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Determinate: Story = {};
export const Percent: Story = { render: () => <Progress label="Pulling openplc:3.1" value={0.42} /> };
export const Indeterminate: Story = { render: () => <Progress label="Checking the host" /> };
export const Done: Story = { args: { label: 'Image pulled', value: 1, valueText: 'Done', tone: 'success' } };
export const Failed: Story = {
  args: { label: 'Image build', value: 0.41, valueText: 'Stopped at 41%', tone: 'danger' },
};
/** Compact: the value over a short bar, the label for screen readers only, as in a section header. */
export const Compact: Story = {
  args: {
    compact: true,
    label: 'Getting Started progress',
    value: 2 / 6,
    valueText: '2 of 6 done',
    tone: 'success',
  },
  decorators: [
    (S) => (
      <div style={{ width: '10rem' }}>
        <S />
      </div>
    ),
  ],
};
/** Cancel sits in the head, in a reserved place, so nothing moves when it appears. */
export const WithCancel: Story = { args: { action: <Button label="Cancel" variant="ghost" size="sm" /> } };

export const StepList: Story = {
  render: () => (
    <Steps
      label="Deploy dam-testbed"
      steps={[
        { id: 'a', title: 'Check the host', state: 'done', time: '2 s' },
        { id: 'b', title: 'Build 2 images', state: 'done', time: '41 s' },
        {
          id: 'c',
          title: 'Create the networks',
          state: 'current',
          detail: 'control-net, field-net',
          time: '3 s',
        },
        { id: 'd', title: 'Start 36 nodes', state: 'pending' },
      ]}
    />
  ),
};
export const StepFailed: Story = {
  render: () => (
    <Steps
      label="Deploy dam-testbed"
      steps={[
        { id: 'a', title: 'Check the host', state: 'done', time: '2 s' },
        {
          id: 'b',
          title: 'Build 2 images',
          state: 'failed',
          time: '41 s',
          detail: 'plc-3: image openplc:3.2 not found. Build it, then deploy again.',
          actions: <Button label="Show log" size="sm" icon={LogIcon} />,
        },
        { id: 'c', title: 'Create the networks', state: 'skipped' },
      ]}
    />
  ),
};

/** A reader's path through chapters: the current step is a still dot, titles are links. */
export const StepPath: Story = {
  render: () => (
    <Steps
      label="Getting Started"
      variant="path"
      steps={[
        { id: 'a', title: <a href="#tour">A Tour of Heracles</a>, state: 'done', time: '6 min' },
        {
          id: 'b',
          title: <a href="#first-process">Your First Process</a>,
          state: 'current',
          detail: 'A water tank simulated by a plant node, deployed and observed',
          time: '9 min',
          actions: <Button label="Continue this chapter" size="sm" />,
        },
        { id: 'c', title: <a href="#closing-the-loop">Closing the Loop</a>, state: 'pending', time: '8 min' },
      ]}
    />
  ),
};
