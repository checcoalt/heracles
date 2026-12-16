import { useId, type ReactNode } from 'react';
import { AlertIcon } from '../../icons';
import '../Field/Field.css';
import './ChoiceGroup.css';

export interface ChoiceGroupProps {
  legend: string;
  hint?: string | undefined;
  /** Marks every option invalid and says what to fix. */
  error?: string | undefined;
  inline?: boolean;
  /** Options in a grid of equal columns, one column in a narrow container: 2 makes four a 2x2. */
  columns?: 2 | 3;
  children: ReactNode;
}

/** A fieldset for a set of checkboxes or radios: legend, hint or error, then the options. */
export function ChoiceGroup({ legend, hint, error, inline = false, columns, children }: ChoiceGroupProps) {
  const messageId = useId();
  const message = error ?? hint;
  return (
    <fieldset
      className={[
        'hs-choices',
        inline && 'hs-choices--inline',
        columns && `hs-choices--cols-${String(columns)}`,
        error && 'is-invalid',
      ]
        .filter(Boolean)
        .join(' ')}
      aria-describedby={message ? messageId : undefined}
      aria-invalid={error ? true : undefined}
    >
      <legend className="hs-choices__legend">{legend}</legend>
      <div className="hs-choices__list">{children}</div>
      {error ? (
        <p className="hs-field__error" id={messageId}>
          <AlertIcon className="hs-icon" aria-hidden />
          {error}
        </p>
      ) : (
        hint && (
          <p className="hs-field__hint" id={messageId}>
            {hint}
          </p>
        )
      )}
    </fieldset>
  );
}
