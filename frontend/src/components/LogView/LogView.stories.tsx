import type { Meta, StoryObj } from '@storybook/react';
import { LogView, type LogLine } from './LogView';

const LINES: LogLine[] = [
  {
    time: '14:02:30.112',
    level: 'info',
    component: 'deploy',
    message: 'deploy started',
    attrs: { nodes: '8' },
  },
  {
    time: '14:02:30.418',
    level: 'debug',
    component: 'deployment',
    message: 'pulling image',
    attrs: { image: 'heracles/network:latest' },
  },
  {
    time: '14:02:31.640',
    level: 'warn',
    component: 'deployment',
    message: 'slow start',
    attrs: { node: 'r3', waited: '4s' },
  },
  {
    time: '14:02:32.004',
    level: 'error',
    component: 'deployment',
    message: 'container failed to start',
    attrs: {
      node: 'r2',
      error: 'bind 0.0.0.0:179: address already in use; the host BGP daemon holds the port',
    },
  },
];

const meta = {
  title: 'Data/LogView',
  component: LogView,
  args: { label: 'deploy.log', lines: LINES },
  decorators: [
    (Story) => (
      <div style={{ height: '18rem', display: 'flex', flexDirection: 'column' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof LogView>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Levels: Story = {};

export const Live: Story = { args: { live: true } };

export const Empty: Story = { args: { lines: [] } };
