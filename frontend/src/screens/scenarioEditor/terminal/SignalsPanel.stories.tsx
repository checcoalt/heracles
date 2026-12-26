import type { Meta, StoryObj } from '@storybook/react';
import { SAMPLE_SIGNALS } from '../sampleRun';
import { SignalsPanel } from './SignalsPanel';
import './TerminalDock.css';

const meta = {
  title: 'Screens/Scenario editor/Signals panel',
  component: SignalsPanel,
  args: { active: true, read: () => Promise.resolve(SAMPLE_SIGNALS) },
  decorators: [
    (Story) => (
      <section className="sc-term sc-term--open" aria-label="Terminal">
        <div className="sc-term-group__panel">
          <Story />
        </div>
      </section>
    ),
  ],
} satisfies Meta<typeof SignalsPanel>;
export default meta;
type Story = StoryObj<typeof meta>;

/** Values of a small plant: two signals were never written, one has no writer. */
export const Values: Story = {};

/** The values change at each read, about once a second. */
export const Running: Story = {
  args: {
    read: () =>
      Promise.resolve(
        SAMPLE_SIGNALS.map((s) =>
          s.writes > 0
            ? { ...s, value: Math.sin(Date.now() / 5000), writes: Math.floor(Date.now() / 100) }
            : s,
        ),
      ),
  },
};

/** The sample once, then failures. */
function readOnce() {
  let reads = 0;
  return () =>
    reads++ === 0 ? Promise.resolve(SAMPLE_SIGNALS) : Promise.reject(new Error('The backend is away.'));
}

/** The backend went away: the last values stay, with since when. */
export const Stale: Story = { args: { read: readOnce() } };

/** A scenario without a process, or whose nodes exchange no signal. */
export const NoSignals: Story = { args: { read: () => Promise.resolve([]) } };

/** Before the first answer. */
export const Loading: Story = { args: { read: () => new Promise(() => undefined) } };
