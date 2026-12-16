import type { Meta, StoryObj } from '@storybook/react';
import { Figure } from './Figure';

/** A small flow drawing in theme colors, as the chapter diagrams are. */
function Loop() {
  return (
    <svg viewBox="0 0 306 80" aria-hidden>
      <rect x="1" y="16" width="90" height="48" fill="none" stroke="var(--text-secondary)" />
      <text x="46" y="45" textAnchor="middle" fill="var(--text-primary)" fontSize="14">
        tank
      </text>
      <rect x="215" y="16" width="90" height="48" fill="none" stroke="var(--text-secondary)" />
      <text x="260" y="45" textAnchor="middle" fill="var(--text-primary)" fontSize="14">
        plc
      </text>
      <path d="M91 30 L215 30" stroke="var(--text-secondary)" />
      <path d="M215 50 L91 50" stroke="var(--text-secondary)" />
    </svg>
  );
}

const meta = {
  title: 'Content/Figure',
  component: Figure,
  args: { label: 'Diagram of tank, plc', children: <Loop /> },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '44rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Figure>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Column-wide; activating it opens the drawing nearly full window. */
export const Default: Story = {};
export const WithCaption: Story = {
  args: { caption: 'The tank and the PLC exchange two signals in opposite directions.' },
};
/** A drawing too small to gain from enlarging: no expand. */
export const NotExpandable: Story = { args: { expandable: false } };
