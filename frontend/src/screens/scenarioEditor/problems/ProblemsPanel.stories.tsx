import type { Meta, StoryObj } from '@storybook/react';
import { ProblemsPanel } from './ProblemsPanel';
import { SAMPLE_CHECK, SAMPLE_WARNING } from './sampleProblems';

const meta = {
  title: 'Screens/Scenario editor/Problems panel',
  component: ProblemsPanel,
  args: {
    check: SAMPLE_CHECK,
    onSelect: () => undefined,
    onConfigure: () => undefined,
    onDeploy: () => undefined,
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '28rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof ProblemsPanel>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Four problems, each with its remedy and Configure. */
export const Problems: Story = {};

/** Deploy was pressed with problems: the banner says so and focus is on the first row. */
export const DeployRefused: Story = { args: { deployRefused: true } };

/** A warning after the problems that block the deploy. */
export const WithWarning: Story = {
  args: { check: { ...SAMPLE_CHECK, problems: [...SAMPLE_CHECK.problems, SAMPLE_WARNING] } },
};

/** Warnings only: the scenario is ready, and Deploy is offered. */
export const WarningsOnly: Story = { args: { check: { ...SAMPLE_CHECK, problems: [SAMPLE_WARNING] } } };

/** The last problem fixed: the scenario is ready. */
export const Clean: Story = { args: { check: { status: 'done', problems: [] } } };
