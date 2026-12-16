import { useId, type InputHTMLAttributes, type ReactNode } from 'react';
import { Field, messageId } from '../Field';

export interface TextFieldProps extends Omit<
  InputHTMLAttributes<HTMLInputElement>,
  'disabled' | 'prefix' | 'size'
> {
  label: string;
  optional?: boolean;
  hint?: string;
  /** Shown under the field once the user has left it, or after submit; never while typing. */
  error?: string | undefined;
  /** Identifiers, addresses and code use the code font. */
  mono?: boolean;
  /** Content before the value, such as a search icon. */
  prefix?: ReactNode;
  /** A unit after the value, such as "ms". */
  suffix?: string;
  /** sm: the 32 px control of a toolbar or a dense row; md, the default, everywhere else. */
  size?: 'md' | 'sm';
  /** Keeps the label for screen readers only, in a toolbar whose placeholder and value say it. */
  hideLabel?: boolean;
  /** Disables the field; the reason replaces the hint, so the user knows what to do. */
  disabledReason?: string;
}

/** One line of text with its label, hint and error. */
export function TextField({
  label,
  optional = false,
  hint,
  error,
  mono = false,
  prefix,
  suffix,
  disabledReason,
  size = 'md',
  hideLabel = false,
  readOnly,
  id,
  className,
  ...input
}: TextFieldProps) {
  const autoId = useId();
  const controlId = id ?? autoId;
  const message = error ?? disabledReason ?? hint;
  const classes = [
    'hs-control',
    mono && 'hs-control--mono',
    size === 'sm' && 'hs-control--sm',
    error && 'is-invalid',
    disabledReason && 'is-disabled',
    readOnly && 'is-readonly',
    className,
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
        {prefix && <span className="hs-control__affix">{prefix}</span>}
        <input
          {...input}
          id={controlId}
          disabled={disabledReason !== undefined}
          readOnly={readOnly}
          aria-invalid={error ? true : undefined}
          aria-describedby={message ? messageId(controlId) : undefined}
        />
        {suffix && (
          <span className="hs-control__affix" aria-hidden>
            {suffix}
          </span>
        )}
      </div>
    </Field>
  );
}
