import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { userEvent, within } from 'storybook/test';
import type { ComboOption } from '../Combobox';
import { MultiCombobox, type MultiComboboxProps } from './MultiCombobox';

const TYPES: ComboOption[] = [
  { id: 'plant', label: 'Plant', group: 'Field' },
  { id: 'openplc', label: 'OpenPLC', group: 'Control' },
  { id: 'rtu', label: 'RTU', group: 'Control' },
  { id: 'scadabr', label: 'ScadaBR', group: 'Services' },
  { id: 'freeradius', label: 'FreeRADIUS', group: 'Services' },
  { id: 'kali', label: 'Kali', group: 'Attack' },
  { id: 'suricata', label: 'Suricata', group: 'Defense' },
];

/** The field with its own state. */
function Live(props: Omit<MultiComboboxProps, 'values' | 'onChange'> & { initial?: string[] }) {
  const [values, setValues] = useState<string[]>(props.initial ?? []);
  return (
    <div style={{ width: '20rem', minHeight: '24rem' }}>
      <MultiCombobox {...props} values={values} onChange={setValues} />
    </div>
  );
}

const meta = {
  title: 'Forms/MultiCombobox',
  component: Live,
  args: {
    label: 'Contains all of',
    options: TYPES,
    noun: 'node type',
    placeholder: 'Any node type',
    hint: 'Scenarios that hold every chosen type.',
  },
} satisfies Meta<typeof Live>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Empty: Story = {};

export const Chosen: Story = { args: { initial: ['openplc', 'freeradius'] } };

/** Typing filters; the chosen options keep their tick and the list stays open. */
export const Filtering: Story = {
  args: { initial: ['openplc'] },
  play: async ({ canvasElement }) => {
    await userEvent.type(within(canvasElement).getByRole('combobox'), 'o');
  },
};

/** Without its own chips, for a FilterBar that shows them. */
export const WithoutChips: Story = { args: { initial: ['kali'], showChosen: false } };
