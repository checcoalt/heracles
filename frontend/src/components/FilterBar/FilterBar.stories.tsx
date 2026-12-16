import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { Select } from '../Select';
import { FilterBar, type FilterBarProps } from './FilterBar';

const STATES = [
  { value: '', label: 'Any state' },
  { value: 'running', label: 'Running' },
  { value: 'stopped', label: 'Stopped' },
  { value: 'failed', label: 'Failed' },
];
const SORTS = [
  { value: 'updated', label: 'Recently updated' },
  { value: 'name', label: 'Name' },
];

/** A FilterBar with a state filter and a sort, owning its state. */
function Live({ initialSearch = '', initialState = '' }: { initialSearch?: string; initialState?: string }) {
  const [search, setSearch] = useState(initialSearch);
  const [state, setState] = useState(initialState);
  const [sort, setSort] = useState('updated');
  const active: FilterBarProps['active'] = state
    ? [
        {
          id: 'state',
          kind: 'State',
          label: STATES.find((s) => s.value === state)?.label ?? state,
          onRemove: () => {
            setState('');
          },
        },
      ]
    : [];
  const narrowed = search !== '' || state !== '';
  return (
    <FilterBar
      label="Filter scenarios"
      search={search}
      onSearch={setSearch}
      searchLabel="Search"
      searchPlaceholder="Name, id or description"
      filters={
        <Select
          label="State"
          options={STATES}
          value={state}
          onChange={(e) => {
            setState(e.target.value);
          }}
        />
      }
      sort={
        <Select
          label="Sort by"
          options={SORTS}
          value={sort}
          onChange={(e) => {
            setSort(e.target.value);
          }}
        />
      }
      active={active}
      onClearAll={() => {
        setSearch('');
        setState('');
      }}
      shown={narrowed ? 3 : 47}
      total={47}
      noun="scenario"
    />
  );
}

const meta = {
  title: 'Forms/FilterBar',
  component: Live,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Live>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Unfiltered: Story = {};

/** A filter in effect shows as a chip; the count says how many of the total match. */
export const Filtered: Story = { args: { initialSearch: 'swat', initialState: 'running' } };

/** In a narrow box the controls stack. */
export const Narrow: Story = {
  decorators: [
    (S) => (
      <div style={{ width: '22rem' }}>
        <S />
      </div>
    ),
  ],
};
