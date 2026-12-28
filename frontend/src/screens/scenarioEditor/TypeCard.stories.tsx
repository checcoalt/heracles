import type { Meta, StoryObj } from '@storybook/react';
import { useRef } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { Pane, colorCategory } from '../../components';
import { SAMPLE_LIBRARY, SAMPLE_USAGE } from './sampleEditor';
import { TypeCard } from './TypeCard';
import type { LibraryType } from './types';
import './ScenarioEditor.css';

interface StageProps {
  typeId: string;
  locked?: string;
}

/** The sample type of that id. */
function sample(id: string): LibraryType {
  const t = SAMPLE_LIBRARY.find((x) => x.id === id);
  if (!t) throw new Error(`no sample type ${id}`);
  return t;
}

/** One library row in a narrow pane, with its card open beside it. */
function Stage({ typeId, locked }: StageProps) {
  const row = useRef<HTMLButtonElement>(null);
  const type = sample(typeId);
  return (
    <div style={{ display: 'flex', height: '34rem' }}>
      <Pane title="Node library" side="start" size="narrow">
        <button
          ref={row}
          type="button"
          className="hs-item sc-ed-type"
          aria-expanded
          aria-controls="type-card"
        >
          <span className={`sc-ed-type__tile sc-ed-type__tile--${colorCategory(type.category)}`}>
            <type.icon className="hs-icon" aria-hidden />
          </span>
          {type.name}
        </button>
      </Pane>
      <TypeCard
        id="type-card"
        type={type}
        usage={SAMPLE_USAGE[type.id] ?? []}
        locked={locked}
        anchor={row}
        onClose={() => undefined}
        onAdd={() => undefined}
      />
    </div>
  );
}

const meta = {
  title: 'Screens/Scenario editor/TypeCard',
  component: Stage,
  parameters: { layout: 'fullscreen' },
  decorators: [
    (Story) => (
      <MemoryRouter>
        <Story />
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof Stage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A built-in container type, already used twice in the scenario. */
export const OpenPLC: Story = { args: { typeId: 'openplc' } };

/** A type with a Wi-Fi radio and its role, not on the canvas yet, made from a build. */
export const AccessPointUnused: Story = { args: { typeId: 'access-point' } };

/** A virtual machine and its disk image. */
export const VirtualMachine: Story = { args: { typeId: 'eng-ws' } };

/** A My nodes type without a description, while the scenario is deployed: the reason, no button. */
export const MyNodesDeployed: Story = {
  args: { typeId: 'caldera', locked: 'Stop the scenario to change the topology.' },
};
