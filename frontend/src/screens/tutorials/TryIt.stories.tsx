import type { Meta, StoryObj } from '@storybook/react';
import { ChapterDiagram } from './ChapterDiagram';
import { SAMPLE_TEMPLATES } from './sampleCatalog';
import { TEST_SVG, TEST_TEMPLATE } from './testData';
import { TryItCard } from './TryItCard';
import { TryItDialog } from './TryItDialog';
import { sampleTutorialCalls } from './sampleContent';

const meta = {
  title: 'Screens/Tutorials/TryIt',
  component: TryItCard,
  args: {
    templateId: 'closing-the-loop',
    loadTemplate: () => Promise.resolve(TEST_TEMPLATE),
    onTry: () => undefined,
  },
  decorators: [
    (S) => (
      <div style={{ maxWidth: '40rem', padding: 'var(--space-4)' }}>
        <S />
      </div>
    ),
  ],
} satisfies Meta<typeof TryItCard>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The card in a chapter: name, description, size, and the core profile is enough. */
export const Card: Story = {};

/** A template that needs more than the core profile. */
export const CardWithRequirements: Story = {
  args: {
    loadTemplate: () =>
      Promise.resolve({ ...TEST_TEMPLATE, requirements: ['wireless', 'can', 'openplc', 'model-proxy'] }),
  },
};

/** The side panel's short form. */
export const CardCompact: Story = { args: { compact: true } };

/** The template is still loading. */
export const CardLoading: Story = { args: { loadTemplate: () => new Promise(() => undefined) } };

/** The template did not load. */
export const CardFailed: Story = {
  args: { loadTemplate: () => Promise.reject(new Error('The template closing-the-loop is missing.')) },
};

/** The dialog: the first copy exists, so the name and id are made free. */
export const Dialog: Story = {
  render: () => (
    <TryItDialog
      open
      template={SAMPLE_TEMPLATES['closing-the-loop'] ?? TEST_TEMPLATE}
      taken={new Set(['closing-the-loop'])}
      create={sampleTutorialCalls().create}
      onClose={() => undefined}
      onCreated={() => undefined}
    />
  ),
};

/** The dialog when the server refuses: a banner says why. Click Create and open to see it. */
export const DialogServerError: Story = {
  render: () => (
    <TryItDialog
      open
      template={TEST_TEMPLATE}
      taken={new Set()}
      create={() =>
        Promise.reject(
          new Error('The scenarios folder is not writable. Check its permissions, then try again.'),
        )
      }
      onClose={() => undefined}
      onCreated={() => undefined}
    />
  ),
};

/** A pre-rendered diagram inlined; its colors follow the theme. */
export const Diagram: Story = {
  render: () => <ChapterDiagram svg={TEST_SVG} alt="Diagram of tank, plc" />,
};

/** A diagram file that is not an SVG shows its text alternative. */
export const DiagramBroken: Story = {
  render: () => <ChapterDiagram svg="not an svg" alt="Diagram of tank, plc" />,
};
