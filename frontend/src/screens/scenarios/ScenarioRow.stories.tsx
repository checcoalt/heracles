import type { Meta, StoryObj } from '@storybook/react';
import { List } from '../../components';
import { ScenarioRow } from './ScenarioRow';
import { SAMPLE_SCENARIOS } from '../../features/scenarios/sampleScenarios';
import type { ScenarioActions } from '../../features/scenarios/types';

const noop = () => undefined;
const ACTIONS: ScenarioActions = {
  onOpen: noop,
  onDeploy: noop,
  onStop: noop,
  onResume: noop,
  onCancel: noop,
  onShowLog: noop,
  onEdit: noop,
  onDuplicate: noop,
  onExport: noop,
  onDelete: noop,
};

/** The sample scenarios as rows, in a box of the given width. */
function Rows({ width }: { width?: string }) {
  return (
    <div style={{ width: width ?? '100%' }}>
      <List label="Scenarios">
        {SAMPLE_SCENARIOS.map((s) => (
          <ScenarioRow key={s.id} scenario={s} {...ACTIONS} />
        ))}
      </List>
    </div>
  );
}

const meta = {
  title: 'Screens/Scenarios/ScenarioRow',
  component: Rows,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Rows>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Every phase: starting with its step, running, paused, stopped, failed with the reason, paused. */
export const EveryPhase: Story = {};

/** Under 60em the time leaves. */
export const Medium: Story = { args: { width: '52rem' } };

/** Under 46em the category mix turns into counts under the title. */
export const Narrow: Story = { args: { width: '40rem' } };

/** Under 30em only title, status and the menu stay; the menu holds the run action. */
export const Compact: Story = { args: { width: '24rem' } };
