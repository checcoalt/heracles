import { useState } from 'react';
import { Banner, Button, EmptyState, FilterBar, RelativeTime, Table, type Column } from '../../../components';
import type { LiveSignal } from '../../../api/run';
import { useSampled, type Sample } from '../../../hooks/useSampled';
import { ActivityIcon } from '../../../icons';
import './SignalsPanel.css';

/** A value with six significant digits: enough to follow it, few enough to read. */
function valueText(value: number): string {
  return String(Number(value.toPrecision(6)));
}

const COLUMNS: readonly Column<LiveSignal>[] = [
  {
    id: 'signal',
    header: 'Signal',
    cell: (s) => <span className="sc-signals__id">{s.id}</span>,
    sortValue: (s) => s.id,
  },
  {
    id: 'value',
    header: 'Value',
    cell: (s) =>
      s.writes > 0 ? valueText(s.value) : <span className="sc-signals__none">Never written</span>,
    numeric: true,
  },
  { id: 'writes', header: 'Writes', cell: (s) => s.writes, numeric: true, priority: 'medium' },
  {
    id: 'writer',
    header: 'Written by',
    cell: (s) => s.writer || <span className="sc-signals__none">No node</span>,
    sortValue: (s) => s.writer || undefined,
  },
];

export interface SignalsPanelProps {
  /** Reads every signal of the running scenario, all as they are at one instant. */
  read: Sample<readonly LiveSignal[]>;
  /** The tab is on screen: the signals are read, about once a second, only then. */
  active: boolean;
}

/**
 * The signals of the running scenario: each one's value, how many times it was written and the node
 * that writes it, read again while the tab is on screen, with a search by signal or node.
 */
export function SignalsPanel({ read, active }: SignalsPanelProps) {
  const { value: signals, readAt, state } = useSampled(read, active);
  const [query, setQuery] = useState('');
  const wanted = query.trim().toLowerCase();
  const shown = (signals ?? []).filter((s) => `${s.id} ${s.writer}`.toLowerCase().includes(wanted));

  if (state === 'current' && signals?.length === 0)
    return (
      <div className="sc-term__empty">
        <EmptyState compact icon={ActivityIcon} title="No signal is exchanged between nodes">
          Plants, controllers and PLCs exchange signals on the field bus, by the names in their code.
        </EmptyState>
      </div>
    );
  return (
    <div className="sc-signals">
      {state === 'failed' && (
        <Banner tone="warning" live title="The signals cannot be read.">
          {readAt && (
            <>
              These are the values of <RelativeTime value={readAt} />.
            </>
          )}{' '}
          They are read again every few seconds.
        </Banner>
      )}
      <FilterBar
        label="Filter signals"
        search={query}
        onSearch={setQuery}
        searchLabel="Search signals"
        searchPlaceholder="Signal or node"
        shown={shown.length}
        total={signals?.length ?? 0}
        noun="signal"
      />
      <Table
        caption="Signals"
        columns={COLUMNS}
        rows={shown}
        rowId={(s) => s.id}
        rowName={(s) => s.id}
        defaultSort={{ column: 'signal', direction: 'ascending' }}
        state={state === 'reading' || !signals ? 'loading' : 'ready'}
        empty={
          <EmptyState
            compact
            icon={ActivityIcon}
            title={`No signal matches ${query.trim()}`}
            actions={
              <Button
                label="Clear the search"
                size="sm"
                onClick={() => {
                  setQuery('');
                }}
              />
            }
          />
        }
      />
    </div>
  );
}
