import { useEffect, useRef, type InputHTMLAttributes } from 'react';
import './Checkbox.css';

export interface CheckboxProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'disabled'> {
  label: string;
  /** A second line under the label. */
  description?: string;
  /** Some, not all, of the options it stands for are on: shows a dash. */
  indeterminate?: boolean;
  /** Disables the option; the reason shows as its description. */
  disabledReason?: string;
  invalid?: boolean;
}

/** A tick box for an option that can be on or off; several can be on at once. */
export function Checkbox({
  label,
  description,
  indeterminate = false,
  disabledReason,
  invalid = false,
  className,
  ...input
}: CheckboxProps) {
  const ref = useRef<HTMLInputElement>(null);
  // indeterminate exists only as a DOM property, never as an attribute.
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = indeterminate;
  }, [indeterminate]);
  const desc = disabledReason ?? description;
  return (
    <label className={['hs-check', invalid && 'is-invalid', className].filter(Boolean).join(' ')}>
      <input
        {...input}
        ref={ref}
        type="checkbox"
        className="hs-check__input"
        disabled={disabledReason !== undefined}
        aria-invalid={invalid ? true : undefined}
      />
      <span className="hs-check__box" aria-hidden>
        <svg
          className="hs-check__tick"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="3"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d="M20 6 9 17l-5-5" />
        </svg>
        <svg
          className="hs-check__dash"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="3"
          strokeLinecap="round"
        >
          <path d="M6 12h12" />
        </svg>
      </span>
      <span className="hs-check__text">
        <span>{label}</span>
        {desc && <span className="hs-check__desc">{desc}</span>}
      </span>
    </label>
  );
}
