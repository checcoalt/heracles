import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { sampleScenarioCalls } from '../../features/scenarios/sampleScenarios';
import type { ScenarioSummary } from '../../features/scenarios/types';
import { ScenariosPage } from './ScenariosPage';

const meta = {
  title: 'Screens/Scenarios/ScenariosPage',
  component: ScenariosPage,
  parameters: { layout: 'fullscreen' },
  // The page has no data of its own: every story starts from the sample list.
  args: sampleScenarioCalls(),
  decorators: [
    (S) => (
      <MemoryRouter initialEntries={['/scenarios']}>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof ScenariosPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The sample scenarios, one per phase and a long name. */
export const Default: Story = {};

/** First use: what a scenario is and how to make one. */
export const NoScenarios: Story = { args: { load: () => Promise.resolve([]) } };

/** The first read has not answered yet. */
export const Loading: Story = {
  args: { load: () => new Promise<readonly ScenarioSummary[]>(() => undefined) },
};

/** The first read failed: the reason and Retry. */
export const LoadFailed: Story = {
  args: { load: () => Promise.reject(new Error('The Heracles backend is not reachable.')) },
};
