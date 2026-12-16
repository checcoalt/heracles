import type { Meta, StoryObj } from '@storybook/react';
import { MermaidDiagram } from './MermaidDiagram';

const FLOW = `flowchart LR
  editor[Scenario editor] --> api[API]
  api --> orchestrator[Orchestrator]
  orchestrator --> docker[(Docker)]
  orchestrator --> media{{Media}}
  media --> ethernet[Ethernet]
  media --> wifi[Wi-Fi]
  media --> can[CAN bus]`;

const SEQUENCE = `sequenceDiagram
  participant GUI
  participant API
  participant Session
  GUI->>API: Deploy(scenario)
  API->>Session: Start
  Session-->>API: progress lines
  API-->>GUI: events
  Note over Session: images, networks, nodes, media`;

const meta = {
  title: 'Content/MermaidDiagram',
  component: MermaidDiagram,
  args: { source: FLOW, label: 'From the editor to the media' },
} satisfies Meta<typeof MermaidDiagram>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A flowchart in the theme's colors; the corner button enlarges it. */
export const Flowchart: Story = {};
/** A sequence diagram. */
export const Sequence: Story = { args: { source: SEQUENCE, label: 'A deploy, message by message' } };
/** A wide diagram in a narrow column: it shrinks to fit, and enlarges on demand. */
export const Narrow: Story = {
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};
/** Syntax mermaid cannot read: the reason and the source instead of a drawing. */
export const Invalid: Story = { args: { source: 'flowchart LR\n  a -->', label: 'Broken diagram' } };
