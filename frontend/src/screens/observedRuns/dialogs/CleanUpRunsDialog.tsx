import { useState } from 'react';
import {
  Banner,
  Button,
  Dialog,
  FieldGroup,
  FormValidationScope,
  NumberField,
  Select,
  focusFirstError,
  useFormValidator,
  type SelectOption,
} from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { ageCutoff, counted, olderThan, totalBytes, type AgeUnit } from '../runs';
import type { ObservedRun, ScenarioRef } from '../types';
import { RunList } from './DeleteRunsDialog';
import { errorMessage } from '../../../format/errorMessage';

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
  const [amountInvalid, setAmountInvalid] = useState(false);
  const [unit, setUnit] = useState<AgeUnit>('hours');
  const [scenario, setScenario] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [at] = useState(() => now ?? new Date());
  const validator = useFormValidator();

  const custom = age === CUSTOM;
  const invalidAmount = custom && amountInvalid;
  const cutoff = custom
    ? amount === null || amountInvalid
      ? null
      : ageCutoff(amount, unit, at)
    : ageCutoff(Number(age), 'days', at);
  const going = cutoff ? olderThan(runs, cutoff, scenario) : [];
  const withRuns = scenarios.filter((s) => runs.some((r) => r.scenarioId === s.id));
  const scenarioOptions: SelectOption[] = [
    { value: '', label: 'All scenarios' },
    ...withRuns.map((s) => ({ value: s.id, label: s.name })),
  ];

  const confirm = async () => {
    if (!validator.validate()) {
      focusFirstError();
      return;
    }
    setBusy(true);
    setError('');
    try {
      await onConfirm(going);
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Clean up runs"
      busy={busy}
      busyNote="Deleting the runs."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
          <Button
            label={going.length > 0 ? `Delete ${counted(going.length, 'run')}` : 'Delete runs'}
            variant="danger"
            busy={busy}
            {...(invalidAmount
              ? { disabledReason: 'Fix the age amount first.' }
              : going.length === 0
                ? { disabledReason: 'No run matches: choose an earlier age or another scenario.' }
                : {})}
            onClick={() => {
              void confirm();
            }}
          />
        </>
      )}
    >
      {error && (
        <Banner tone="danger" live title="Nothing was deleted.">
          {error}
        </Banner>
      )}
      <p className="sc-runs-text">Delete the runs you no longer need. Their recorded files go with them.</p>
      <FormValidationScope validator={validator}>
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
                onInvalidChange={setAmountInvalid}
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
      </FormValidationScope>
      <section className="sc-runs-preview" aria-live="polite" aria-label="What goes">
        {going.length > 0 ? (
          <>
            <p className="sc-runs-text sc-runs-strong">
              {`${counted(going.length, 'run')} ${going.length === 1 ? 'goes' : 'go'}, ${formatBytes(totalBytes(going))} freed`}
            </p>
            <RunList runs={going} nameOf={nameOf} />
          </>
        ) : (
          <p className="sc-runs-text">No run started before then.</p>
        )}
      </section>
      <p className="sc-runs-text sc-runs-sub">
        A run that is still recording is never deleted. This cannot be undone.
      </p>
    </Dialog>
  );
}
