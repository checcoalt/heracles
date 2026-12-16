import { useId } from 'react';
import { ChoiceGroup } from '../ChoiceGroup';
import { Radio } from './Radio';

export interface RadioOption {
  value: string;
  label: string;
  description?: string;
  disabledReason?: string;
}

export interface RadioGroupProps {
  legend: string;
  options: readonly RadioOption[];
  value: string;
  onChange: (value: string) => void;
  hint?: string;
  error?: string | undefined;
  /** Options in a row while there is room; they stack in a narrow container. */
  inline?: boolean;
  /** Options in equal columns: 2 makes four a 2x2. */
  columns?: 2 | 3;
}

/** One choice out of 2 to about 5 options, all visible at once. Preselect the safest option. */
export function RadioGroup({
  legend,
  options,
  value,
  onChange,
  hint,
  error,
  inline = false,
  columns,
}: RadioGroupProps) {
  const name = useId();
  return (
    <ChoiceGroup legend={legend} hint={hint} error={error} inline={inline} {...(columns && { columns })}>
      {options.map((o) => (
        <Radio
          key={o.value}
          name={name}
          value={o.value}
          label={o.label}
          checked={value === o.value}
          onChange={() => {
            onChange(o.value);
          }}
          {...(o.description !== undefined && { description: o.description })}
          {...(o.disabledReason !== undefined && { disabledReason: o.disabledReason })}
        />
      ))}
    </ChoiceGroup>
  );
}
