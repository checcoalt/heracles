import { useId, type SelectHTMLAttributes } from 'react';
import { ChevronDownIcon } from '../../icons';
import { Field, messageId } from '../Field';
import './Select.css';

export interface SelectOption {
  value: string;
  label: string;
}

export interface SelectProps extends Omit<SelectHTMLAttributes<HTMLSelectElement>, 'disabled' | 'size'> {
  label: string;
  options: readonly SelectOption[];
  optional?: boolean;
  hint?: string;
  error?: string | undefined;
  mono?: boolean;
  /** sm: the 32 px control of a toolbar or a dense row; md, the default, everywhere else. */
  size?: 'md' | 'sm';
  /** Keeps the label for screen readers only, in a toolbar whose placeholder and value say it. */
  hideLabel?: boolean;
  /** Disables the select; the reason replaces the hint. */
  disabledReason?: string;
}

/** A native select in the field box: 4 to about 15 options, chosen from a list. */
export function Select({
  label,
  options,
  optional = false,
  hint,
  error,
  mono = false,
  disabledReason,
  size = 'md',
  hideLabel = false,
  id,
  ...select
}: SelectProps) {
  const autoId = useId();
  const controlId = id ?? autoId;
  const message = error ?? disabledReason ?? hint;
  const classes = [
    'hs-control',
    'hs-select',
    mono && 'hs-control--mono',
    size === 'sm' && 'hs-control--sm',
    error && 'is-invalid',
    disabledReason && 'is-disabled',
  ]
    .filter(Boolean)
    .join(' ');
  return (
    <Field
      controlId={controlId}
      label={label}
      optional={optional}
      hint={disabledReason ?? hint}
      error={error}
      hideLabel={hideLabel}
    >
      <div className={classes}>
        <select
          {...select}
          id={controlId}
          disabled={disabledReason !== undefined}
          aria-invalid={error ? true : undefined}
          aria-describedby={message ? messageId(controlId) : undefined}
        >
          {options.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
        <ChevronDownIcon className="hs-icon hs-select__chevron" aria-hidden />
      </div>
    </Field>
  );
}
