import { errorMessage } from '../../format/errorMessage';
import { useId, useState } from 'react';
import { AlertIcon, SpinnerIcon } from '../../icons';
import '../Checkbox/Checkbox.css';
import '../Field/Field.css';
import './Switch.css';

export interface SwitchProps {
  label: string;
  description?: string;
  /** The state, which the page owns: `onToggle` asks it to change. */
  checked: boolean;
  /**
   * Applies the change at once. While its promise runs the switch shows a spinner and ignores
   * clicks; if it rejects, the switch goes back and shows the error's message.
   */
  onToggle: (next: boolean) => Promise<void> | void;
}

/** An on/off setting that applies immediately, with no Save. Inside a form, use a Checkbox. */
export function Switch({ label, description, checked, onToggle }: SwitchProps) {
  // What a running change asks for, shown until it settles.
  const [asked, setAsked] = useState<boolean>();
  const busy = asked !== undefined;
  const [error, setError] = useState<string>();
  const errorId = useId();

  const toggle = async (next: boolean) => {
    if (busy) return;
    setError(undefined);
    setAsked(next);
    try {
      await onToggle(next);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setAsked(undefined);
    }
  };

  return (
    <div className="hs-switch-field">
      <label className="hs-switch" aria-busy={busy ? true : undefined}>
        <span className="hs-check__text">
          <span>{label}</span>
          {description && <span className="hs-check__desc">{description}</span>}
        </span>
        <input
          type="checkbox"
          role="switch"
          className="hs-switch__input"
          checked={asked ?? checked}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? errorId : undefined}
          onChange={(e) => {
            void toggle(e.target.checked);
          }}
        />
        <span className="hs-switch__track" aria-hidden>
          <span className="hs-switch__thumb">
            <svg
              className="hs-switch__tick"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="3"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M20 6 9 17l-5-5" />
            </svg>
            <SpinnerIcon className="hs-spinner" />
          </span>
        </span>
      </label>
      {error && (
        <p className="hs-field__error" id={errorId} role="alert">
          <AlertIcon className="hs-icon" aria-hidden />
          {error}
        </p>
      )}
    </div>
  );
}
