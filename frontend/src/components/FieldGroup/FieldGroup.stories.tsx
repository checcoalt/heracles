import type { Meta, StoryObj } from '@storybook/react';
import { SearchIcon } from '../../icons';
import { Button } from '../Button';
import { Checkbox } from '../Checkbox';
import { NumberField } from '../NumberField';
import { Select } from '../Select';
import { TextField } from '../TextField';
import { FieldGroup } from './FieldGroup';

const meta = {
  title: 'Forms/FieldGroup',
  component: FieldGroup,
  args: { children: null },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '44rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof FieldGroup>;

export default meta;
type Story = StoryObj<typeof meta>;

/** One field per row: the default for a panel wide enough to list them. */
export const Stacked: Story = {
  render: () => (
    <FieldGroup>
      <TextField label="CPU cores" optional placeholder="No limit" hint="A share of the host, such as 0.5." />
      <NumberField
        label="Memory"
        optional
        unit="MiB"
        hint="Empty for no limit."
        value={null}
        onChange={() => undefined}
        min={0}
        max={1048576}
      />
      <TextField label="Pinned cores" optional mono placeholder="0,2-3" hint="Host cores it may run on." />
    </FieldGroup>
  ),
};

/** Two short fields read together, side by side; they stack under 28rem. */
export const TwoColumns: Story = {
  render: () => (
    <FieldGroup columns={2}>
      <TextField label="User" optional mono placeholder="The image's user" hint="A name or uid:gid." />
      <NumberField
        label="Process limit"
        optional
        hint="0 or empty applies the safe default."
        value={null}
        onChange={() => undefined}
        min={0}
        max={65535}
      />
    </FieldGroup>
  ),
};

/** Four filters in a row; two per row under 52rem, one under 28rem. */
export const FourColumns: Story = {
  render: () => (
    <FieldGroup columns={4}>
      <Select
        label="Older than"
        options={[{ value: '30', label: '30 days' }]}
        value="30"
        onChange={() => undefined}
      />
      <NumberField label="Amount" value={30} onChange={() => undefined} min={1} max={9999} />
      <Select label="Unit" options={[{ value: 'd', label: 'Days' }]} value="d" onChange={() => undefined} />
      <Select
        label="Scenarios"
        options={[{ value: 'all', label: 'All' }]}
        value="all"
        onChange={() => undefined}
      />
    </FieldGroup>
  ),
};

/** Fields that answer one question: a fieldset with a small title. */
export const WithLegend: Story = {
  render: () => (
    <FieldGroup legend="Protocols">
      <Checkbox label="OSPF" />
      <Checkbox label="BGP" />
    </FieldGroup>
  ),
};

/** An action level with the inputs, such as looking up what the fields point at. */
export const WithAction: Story = {
  render: () => (
    <FieldGroup columns={2} action={<Button label="Find scenarios" icon={SearchIcon} iconOnly />}>
      <TextField label="Repository path" mono placeholder="/home/you/labs" />
      <TextField label="Branch" mono placeholder="main" />
    </FieldGroup>
  ),
};

/** A narrow container: the two columns stack. */
export const Narrow: Story = {
  ...TwoColumns,
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '20rem' }}>
        <Story />
      </div>
    ),
  ],
};
