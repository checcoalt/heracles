import { useId, useState } from 'react';
import { AlertIcon, SpinnerIcon } from '../../icons';
import '../Checkbox/Checkbox.css';
import '../Field/Field.css';
import './Switch.css';

export interface SwitchProps {
  label: string;
  description?: string;
  /** The state when the switch appears; after that the switch owns it. */
  defaultChecked: boolean;
  /**
   * Applies the change at once. While its promise runs the switch shows a spinner and ignores
   * clicks; if it rejects, the switch goes back and shows the error's message.
   */
  onToggle: (next: boolean) => Promise<void> | void;
  /** Disables the switch; the reason shows as its description. */
  disabledReason?: string;
}

/** An on/off setting that applies immediately, with no Save. Inside a form, use a Checkbox. */
export function Switch({ label, description, defaultChecked, onToggle, disabledReason }: SwitchProps) {
  const [on, setOn] = useState(defaultChecked);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const errorId = useId();

  const toggle = async (next: boolean) => {
    if (busy) return;
    setOn(next);
    setError(undefined);
    setBusy(true);
    try {
      await onToggle(next);
    } catch (e) {
      setOn(!next);
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const desc = disabledReason ?? description;
  return (
    <div className="hs-switch-field">
      <label className="hs-switch" aria-busy={busy ? true : undefined}>
        <span className="hs-check__text">
          <span>{label}</span>
          {desc && <span className="hs-check__desc">{desc}</span>}
        </span>
        <input
          type="checkbox"
          role="switch"
          className="hs-switch__input"
          checked={on}
          disabled={disabledReason !== undefined}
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
