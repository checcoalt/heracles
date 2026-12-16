import type { InputHTMLAttributes } from 'react';
import '../Checkbox/Checkbox.css';

export interface RadioProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'disabled'> {
  label: string;
  description?: string;
  /** Disables the option; the reason shows as its description. */
  disabledReason?: string;
}

/**
 * One choice of a set where exactly one is on. Radios that share a name are one Tab stop; the
 * arrow keys move the choice. Group them with RadioGroup.
 */
export function Radio({ label, description, disabledReason, className, ...input }: RadioProps) {
  const desc = disabledReason ?? description;
  return (
    <label className={['hs-check', 'hs-check--radio', className].filter(Boolean).join(' ')}>
      <input {...input} type="radio" className="hs-check__input" disabled={disabledReason !== undefined} />
      <span className="hs-check__box" aria-hidden>
        <span className="hs-check__dot" />
      </span>
      <span className="hs-check__text">
        <span>{label}</span>
        {desc && <span className="hs-check__desc">{desc}</span>}
      </span>
    </label>
  );
}
