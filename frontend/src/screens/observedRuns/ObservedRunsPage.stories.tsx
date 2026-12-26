import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { ObservedRunsPage } from './ObservedRunsPage';
import { NO_RUNS, SAMPLE_RUNS, sampleRunCalls } from './sampleRuns';
import type { ObservedRun } from './types';

const meta = {
  title: 'Screens/ObservedRuns/ObservedRunsPage',
  component: ObservedRunsPage,
  parameters: { layout: 'fullscreen' },
  // The page has no calls of its own: every story starts from the stand-in ones.
  args: sampleRunCalls(),
  decorators: [
    (S) => (
      <MemoryRouter initialEntries={['/observed-runs']}>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof ObservedRunsPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** One run recording, the others ended, failed, cut short, unreadable or of a newer format. */
export const Default: Story = {};

/** The first listing has not come back yet. */
export const Loading: Story = { args: { load: () => new Promise<readonly ObservedRun[]>(() => undefined) } };

/** Nothing recorded yet. */
export const Empty: Story = { args: { load: () => Promise.resolve(NO_RUNS) } };

/** The backend does not answer. */
export const BackendUnreachable: Story = {
  args: { load: () => Promise.reject(new Error('The connection to 127.0.0.1:8080 was refused.')) },
};

/** The first listing works and every refresh after it fails: the stale banner. */
export const RefreshFails: Story = {
  args: {
    load: (() => {
      let first = true;
      return () => {
        if (first) {
          first = false;
          return Promise.resolve(SAMPLE_RUNS);
        }
        return Promise.reject(new Error('The connection to 127.0.0.1:8080 was refused.'));
      };
    })(),
  },
};

/** Deletions and downloads fail, to show how each reports it. */
export const ActionsFail: Story = {
  args: {
    deleteRuns: () => Promise.reject(new Error('Run 20261213T101455Z of swat-stage-1 is in progress.')),
    downloadRun: () => Promise.reject(new Error('The stream was reset by the server.')),
  },
};
