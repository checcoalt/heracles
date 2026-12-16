import type { Meta, StoryObj } from '@storybook/react';
import { CheckIcon, CircleIcon, FailIcon, NetworkIcon, PlayIcon, WarningIcon } from '../../icons';
import { Timeline, type TimelineEvent } from './Timeline';

const RUN: readonly TimelineEvent[] = [
  {
    id: 'open',
    time: '10:14:55',
    dateTime: '2026-12-13T10:14:55Z',
    title: 'Run opened',
    detail: 'Deploy of tree a90d5f4',
    icon: CircleIcon,
  },
  {
    id: 'start',
    time: '10:15:31',
    dateTime: '2026-12-13T10:15:31Z',
    title: 'Simulation start',
    detail: 'Every simulated node took its first step',
    icon: PlayIcon,
    tone: 'accent',
  },
  {
    id: 'cond',
    time: '10:40:12',
    dateTime: '2026-12-13T10:40:12Z',
    title: 'Link conditioning changed',
    detail: 'plc1:eth0 outbound delay 50 ms, loss 2 percent; inbound clean',
    icon: NetworkIcon,
  },
  {
    id: 'exit',
    time: '12:58:03',
    dateTime: '2026-12-13T12:58:03Z',
    title: 'Node exit',
    detail: 'attacker stopped on its own, exit code 1',
    icon: WarningIcon,
    tone: 'warning',
  },
  {
    id: 'close',
    time: '13:54:57',
    dateTime: '2026-12-13T13:54:57Z',
    title: 'Run closed',
    detail: 'Scenario destroyed',
    icon: CheckIcon,
  },
];

const meta = {
  title: 'Data/Timeline',
  component: Timeline,
  args: { label: 'Run timeline', events: RUN },
} satisfies Meta<typeof Timeline>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

/** A failure is danger; the title still says what happened. */
export const WithFailure: Story = {
  args: {
    events: [
      ...RUN.slice(0, 2),
      {
        id: 'fail',
        time: '10:16:02',
        dateTime: '2026-12-13T10:16:02Z',
        title: 'Deploy failed',
        detail: 'plc2 did not become ready in 60 s',
        icon: FailIcon,
        tone: 'danger',
      },
    ],
  },
};

/** An event still going on has no moment: its time is a word. */
export const Ongoing: Story = {
  args: {
    events: [
      ...RUN.slice(0, 2),
      {
        id: 'now',
        time: 'now',
        title: 'Recording',
        detail: '2.1 GiB so far',
        icon: CircleIcon,
        tone: 'success',
      },
    ],
  },
};

/** Long detail wraps under its title. */
export const LongContent: Story = {
  args: {
    events: [
      {
        id: 'long',
        time: '10:40:12',
        title: 'Link conditioning changed on a link with a very long name',
        detail:
          'historian-primary-uplink:enp0s31f6 outbound delay 250 ms, jitter 40 ms, loss 12 percent, duplicate 1 percent, corrupt 0.5 percent; inbound rate 10 Mbit/s',
        icon: NetworkIcon,
      },
    ],
  },
};

/** In a narrow container the time moves above the title. */
export const Narrow: Story = {
  render: (args) => (
    <div style={{ width: '18rem' }}>
      <Timeline {...args} />
    </div>
  ),
};

export const Empty: Story = { args: { events: [] } };
