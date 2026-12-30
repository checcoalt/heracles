import { count } from '../../../format/plural';
import { useState } from 'react';
import { Banner, Dialog, FieldGroup, NumberField, Select, type SelectOption } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { ageCutoff, olderThan, totalBytes, type AgeUnit } from '../runs';
import type { ObservedRun, ScenarioRef } from '../types';
import { RunList } from './DeleteRunsDialog';
import { useSubmit } from '../../../hooks/useSubmit';

const CUSTOM = 'custom';

const AGES: readonly SelectOption[] = [
  { value: '1', label: '1 day' },
  { value: '7', label: '7 days' },
  { value: '30', label: '30 days' },
  { value: CUSTOM, label: 'Another age' },
];

const UNITS: readonly SelectOption[] = [
  { value: 'hours', label: 'Hours' },
  { value: 'days', label: 'Days' },
  { value: 'weeks', label: 'Weeks' },
];

export interface CleanUpRunsDialogProps {
  open: boolean;
  onClose: () => void;
  runs: readonly ObservedRun[];
  scenarios: readonly ScenarioRef[];
  nameOf: (scenarioId: string) => string;
  /** Deletes exactly the runs previewed; a rejection keeps the dialog open with the reason. */
  onConfirm: (runs: readonly ObservedRun[]) => Promise<void>;
  /** The moment ages are measured from; now by default. */
  now?: Date;
}

/**
 * Delete the runs older than an age, in every scenario or in one. The preview lists what goes and
 * the space freed, and the deletion sends exactly those runs, so it matches what was shown. A run
 * still recording is never part of it.
 */
export function CleanUpRunsDialog({
  open,
  onClose,
  runs,
  scenarios,
  nameOf,
  onConfirm,
  now,
}: CleanUpRunsDialogProps) {
  const [age, setAge] = useState('7');
  const [amount, setAmount] = useState<number | null>(12);
  // What the amount's text stands for while it is typed: the preview and the deletion follow it.
  const [typed, setTyped] = useState<number | null>();
  const [unit, setUnit] = useState<AgeUnit>('hours');
  const [scenario, setScenario] = useState('');
  const { busy, failure: error, run } = useSubmit();
  const [at] = useState(() => now ?? new Date());

  const custom = age === CUSTOM;
  const cutoff = !custom ? ageCutoff(Number(age), 'days', at) : typed ? ageCutoff(typed, unit, at) : null;
  const going = cutoff ? olderThan(runs, cutoff, scenario) : [];
  const withRuns = scenarios.filter((s) => runs.some((r) => r.scenarioId === s.id));
  const scenarioOptions: SelectOption[] = [
    { value: '', label: 'All scenarios' },
    ...withRuns.map((s) => ({ value: s.id, label: s.name })),
  ];

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Clean up runs"
      busy={busy}
      busyNote="Deleting the runs."
      action={{
        label: going.length > 0 ? `Delete ${count(going.length, 'run')}` : 'Delete runs',
        danger: true,
        disabledReason: !cutoff
          ? 'Fix the age amount first.'
          : going.length === 0
            ? 'No run matches: choose an earlier age or another scenario.'
            : undefined,
        onClick: () => {
          void run(() => onConfirm(going));
        },
      }}
    >
      {error && (
        <Banner tone="danger" live title="The deletion did not finish.">
          {error}
        </Banner>
      )}
      <p className="sc-runs-text">Delete the runs you no longer need. Their recorded files go with them.</p>
      <FieldGroup columns={custom ? 4 : 2}>
        <Select
          label="Older than"
          options={AGES}
          value={age}
          onChange={(e) => {
            setAge(e.target.value);
          }}
        />
        {custom && (
          <>
            <NumberField
              label="Amount"
              value={amount}
              onChange={setAmount}
              onTyping={setTyped}
              min={1}
              max={9999}
            />
            <Select
              label="Unit"
              options={UNITS}
              value={unit}
              onChange={(e) => {
                setUnit(e.target.value as AgeUnit);
              }}
            />
          </>
        )}
        <Select
          label="Scenarios"
          options={scenarioOptions}
          value={scenario}
          onChange={(e) => {
            setScenario(e.target.value);
          }}
        />
      </FieldGroup>
      <section className="sc-runs-preview" aria-live="polite" aria-label="What goes">
        {going.length > 0 ? (
          <>
            <p className="sc-runs-text sc-runs-strong">
              {`${count(going.length, 'run')} ${going.length === 1 ? 'goes' : 'go'}, ${formatBytes(totalBytes(going))} freed`}
            </p>
            <RunList runs={going} nameOf={nameOf} />
          </>
        ) : (
          <p className="sc-runs-text">
            {cutoff ? 'No run started before then.' : 'Enter an age to see what goes.'}
          </p>
        )}
      </section>
      <p className="sc-runs-text sc-runs-sub">
        A run that is still recording is never deleted. This cannot be undone.
      </p>
    </Dialog>
  );
}
