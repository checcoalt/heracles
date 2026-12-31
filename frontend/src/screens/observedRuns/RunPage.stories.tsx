import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { RunPage } from './RunPage';
import { SAMPLE_RUNS, sampleRunCalls } from './sampleRuns';
import type { ObservedRun } from './types';

/** The sample run of a scenario, by its place among that scenario's runs. */
function sample(scenarioId: string, i = 0): ObservedRun {
  const r = SAMPLE_RUNS.filter((x) => x.scenarioId === scenarioId)[i];
  if (!r) throw new Error('samples changed');
  return r;
}

/** Opens the run page on `run`, at `tab`. */
function at(run: ObservedRun, tab = '') {
  return {
    decorators: [
      (S: () => React.JSX.Element) => (
        <MemoryRouter
          initialEntries={[`/observed-runs/${run.scenarioId}/${run.runId}${tab ? `?tab=${tab}` : ''}`]}
        >
          <Routes>
            <Route path="/observed-runs/:scenario/:run" element={<S />} />
          </Routes>
        </MemoryRouter>
      ),
    ],
  };
}

const meta = {
  title: 'Screens/ObservedRuns/RunPage',
  component: RunPage,
  parameters: { layout: 'fullscreen' },
  // The page has no calls of its own: every story starts from the stand-in ones.
  args: sampleRunCalls(),
} satisfies Meta<typeof RunPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A run with a node exit, a conditioning change, a pause on a full disk and two actors. */
export const Overview: Story = at(sample('swat-stage-1', 2));

/** The same run, its files by kind. */
export const Files: Story = at(sample('swat-stage-1', 2), 'files');

/** What an actor and its models said. */
export const Conversation: Story = at(sample('swat-stage-1', 1), 'conversation');

/** The model calls of its actors: a failover after 529, a timeout, an answer cut short. */
export const ModelCalls: Story = at(sample('swat-stage-1', 1), 'model');

/** Still recording: the run and its files refresh, Delete explains why it cannot run. */
export const Recording: Story = at(sample('swat-stage-1', 0));

/** The backend stopped without closing the run. */
export const CutShort: Story = at(sample('dam-testbed', 1));

/** The deploy failed before the simulation started. */
export const Failed: Story = at(sample('water-tank-lab'));

/** Recorded in a newer format: the page opens on the files. */
export const NewerFormat: Story = at(sample('modbus-basics', 2));

/** Its record cannot be read: the page opens on the files and says why. */
export const Unreadable: Story = at(sample('modbus-basics', 1));

/** The route names a run that is not there. */
export const NotFound: Story = at({ ...sample('dam-testbed'), runId: '20200101T000000Z' });

/** The first read fails: the reason, and Retry. */
export const LoadFails: Story = {
  ...at(sample('swat-stage-1', 2)),
  args: { loadRun: () => Promise.reject(new Error('The scenario folder could not be read.')) },
};
