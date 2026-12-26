import { Button, Facts, FieldGroup, NumberField } from '../../../components';
import { CopyIcon } from '../../../icons';
import type { SceneLink } from '../topology/TopologyScene';
import type { Conditioning } from '../../../api/conditioning';

/** Why the scenario's values are locked while it is deployed. */
const LOCKED =
  "The scenario's own values: stop it to change them. The dialog of a running link changes those in force.";

/** The value with `key` set, or without it when emptied. */
function withField(c: Conditioning, key: keyof Conditioning, v: number | null): Conditioning {
  const rest = Object.fromEntries(Object.entries(c).filter(([k]) => k !== key));
  return v === null ? rest : { ...rest, [key]: v };
}

/** The two ends of a wired link and its medium. */
export function LinkFacts({ link }: { link: SceneLink }) {
  return (
    <Facts
      rows={[
        ['A', <span className="sc-cfg-mono">{`${link.a.node} ${link.a.iface}`}</span>],
        ['B', <span className="sc-cfg-mono">{`${link.b.node} ${link.b.iface}`}</span>],
        ['Medium', 'Ethernet'],
      ]}
    />
  );
}

/** A value of the scenario beside the field that holds the one in force: "Scenario: 20 ms". */
function scenarioHint(value: number | undefined, unit: string, none = 'none'): string {
  return `Scenario: ${value ? `${String(value)} ${unit}` : none}`;
}

interface DirectionProps {
  title: string;
  value: Conditioning;
  /** The scenario's values, shown under those in force; absent when `value` is the scenario's. */
  scenario?: Conditioning | undefined;
  onChange: (next: Conditioning) => void;
  errors: Partial<Record<keyof Conditioning, string>>;
  locked: boolean;
}

/** One direction's five fields; empty is clean. */
function Direction({ title, value, scenario, onChange, errors, locked }: DirectionProps) {
  const set = (key: keyof Conditioning) => (v: number | null) => {
    onChange(withField(value, key, v));
  };
  const lock = locked ? { disabledReason: LOCKED } : {};
  return (
    <fieldset className="sc-cfg-dir">
      <legend className="sc-cfg-dir__title">{title}</legend>
      <NumberField
        label="Delay"
        unit="ms"
        unitName="milliseconds"
        decimals={3}
        step={1}
        min={0}
        max={60000}
        optional
        value={value.delayMs ?? null}
        onChange={set('delayMs')}
        {...(scenario && { hint: scenarioHint(scenario.delayMs, 'ms') })}
        {...lock}
      />
      <NumberField
        label="Jitter"
        unit="ms"
        unitName="milliseconds"
        decimals={3}
        step={1}
        min={0}
        max={60000}
        optional
        value={value.jitterMs ?? null}
        onChange={set('jitterMs')}
        error={errors.jitterMs}
        {...(scenario && { hint: scenarioHint(scenario.jitterMs, 'ms') })}
        {...lock}
      />
      <NumberField
        label="Loss"
        unit="%"
        unitName="percent"
        min={0}
        decimals={4}
        step={0.1}
        max={100}
        optional
        value={value.lossPercent ?? null}
        onChange={set('lossPercent')}
        {...(scenario && { hint: scenarioHint(scenario.lossPercent, '%') })}
        {...lock}
      />
      <NumberField
        label="Corruption"
        unit="%"
        unitName="percent"
        min={0}
        decimals={4}
        step={0.1}
        max={100}
        optional
        value={value.corruptPercent ?? null}
        onChange={set('corruptPercent')}
        {...(scenario && { hint: scenarioHint(scenario.corruptPercent, '%') })}
        {...lock}
      />
      <NumberField
        label="Rate"
        unit="kbit/s"
        unitName="kilobits per second"
        min={1}
        max={10000000}
        optional
        hint={
          scenario
            ? scenarioHint((scenario.rateBitsPerSec ?? 0) / 1000, 'kbit/s', 'line rate')
            : 'Empty is line rate.'
        }
        value={value.rateBitsPerSec === undefined ? null : value.rateBitsPerSec / 1000}
        onChange={(v) => {
          onChange(withField(value, 'rateBitsPerSec', v === null ? null : v * 1000));
        }}
        {...lock}
      />
    </fieldset>
  );
}

export interface LinkFieldsProps {
  link: SceneLink;
  aToB: Conditioning;
  bToA: Conditioning;
  onChange: (aToB: Conditioning, bToA: Conditioning) => void;
  /** The fields hold the values in force on a running link: the scenario's, which `link` has, show under them. */
  live?: boolean;
  /** Per direction, the message of each field; shown after a save was tried. */
  errors?: {
    aToB: Partial<Record<keyof Conditioning, string>>;
    bToA: Partial<Record<keyof Conditioning, string>>;
  };
  /** The scenario's values while it is deployed: read only, with the reason. */
  readOnly?: boolean;
}

/**
 * What each direction of a wired link does to its frames, side by side, with a way to copy one
 * direction into the other. The link dialogs and the interface card of the node dialog use it.
 */
export function LinkFields({
  link,
  aToB,
  bToA,
  onChange,
  live = false,
  errors,
  readOnly = false,
}: LinkFieldsProps) {
  const forward = `${link.a.node} to ${link.b.node}`;
  const backward = `${link.b.node} to ${link.a.node}`;
  return (
    <>
      <FieldGroup columns={2}>
        <Direction
          title={forward}
          value={aToB}
          scenario={live ? (link.aToB ?? {}) : undefined}
          onChange={(next) => {
            onChange(next, bToA);
          }}
          errors={errors?.aToB ?? {}}
          locked={readOnly}
        />
        <Direction
          title={backward}
          value={bToA}
          scenario={live ? (link.bToA ?? {}) : undefined}
          onChange={(next) => {
            onChange(aToB, next);
          }}
          errors={errors?.bToA ?? {}}
          locked={readOnly}
        />
      </FieldGroup>
      {!readOnly && (
        <Button
          label={`Copy ${forward} into the other direction`}
          icon={CopyIcon}
          variant="ghost"
          size="sm"
          onClick={() => {
            onChange(aToB, aToB);
          }}
        />
      )}
    </>
  );
}
