import { useId, useRef } from 'react';
import { AlertIcon, CloseIcon, PlusIcon } from '../../icons';
import { Button } from '../Button';
import './EntryList.css';

export interface EntryListProps {
  /** The list's name: "Published ports". */
  label: string;
  /** One entry in words, for Add and Remove: "port". */
  noun: string;
  values: readonly string[];
  onChange: (values: string[]) => void;
  /** Called when an entry loses focus, with its index: the form checks it then. */
  onBlurEntry?: (index: number) => void;
  /** The format, under the label: "Host port, container port, then tcp or udp". */
  hint?: string;
  /** Shown in an empty entry: "8080:80/tcp". */
  placeholder?: string;
  /** Code font, for ports, paths and commands. */
  mono?: boolean;
  optional?: boolean;
  /** One message per entry; undefined where the entry is fine. */
  errors?: readonly (string | undefined)[];
  /** A problem of the whole list, such as "Add at least one". */
  error?: string | undefined;
  /** Hides Add and Remove and makes the entries read-only; the reason is said once. */
  readOnlyReason?: string;
}

/**
 * A list of one-line entries the user adds, edits and removes: ports, paths, variables, command
 * arguments. Each entry shows its own error under it. Add focuses the new entry; Remove moves
 * focus to the next entry, or to Add when none is left.
 */
export function EntryList({
  label,
  noun,
  values,
  onChange,
  onBlurEntry,
  hint,
  placeholder,
  mono = false,
  optional = false,
  errors = [],
  error,
  readOnlyReason,
}: EntryListProps) {
  const id = useId();
  const listRef = useRef<HTMLOListElement>(null);
  const addRef = useRef<HTMLDivElement>(null);
  const readOnly = readOnlyReason !== undefined;
  // Focus lands after React has drawn the change.
  const focusEntry = (index: number) => {
    requestAnimationFrame(() => {
      const inputs = listRef.current?.querySelectorAll('input');
      const target = inputs?.[index];
      if (target) target.focus();
      else addRef.current?.querySelector('button')?.focus();
    });
  };
  const set = (index: number, value: string) => {
    onChange(values.map((v, i) => (i === index ? value : v)));
  };
  const add = () => {
    onChange([...values, '']);
    focusEntry(values.length);
  };
  const remove = (index: number) => {
    onChange(values.filter((_, i) => i !== index));
    focusEntry(index);
  };
  const hintId = `${id}-hint`;
  const describedBy = [hint && hintId, readOnly && `${id}-ro`].filter(Boolean).join(' ');
  return (
    <fieldset className="hs-entries" aria-describedby={describedBy || undefined}>
      <legend className="hs-field__label">
        {label}
        {optional && <span className="hs-field__optional"> (optional)</span>}
      </legend>
      {values.length > 0 && (
        <ol className="hs-entries__list" ref={listRef}>
          {values.map((v, i) => {
            const message = errors[i];
            const name = `${noun} ${String(i + 1)}`;
            const msgId = `${id}-${String(i)}-error`;
            return (
              // Entries have no stable id; the index is their identity while the list is edited.
              <li key={i} className="hs-entries__item">
                <div className="hs-entries__row">
                  <div
                    className={[
                      'hs-control',
                      mono && 'hs-control--mono',
                      message && 'is-invalid',
                      readOnly && 'is-readonly',
                    ]
                      .filter(Boolean)
                      .join(' ')}
                  >
                    <input
                      value={v}
                      aria-label={name}
                      placeholder={placeholder}
                      readOnly={readOnly}
                      spellCheck={false}
                      autoComplete="off"
                      aria-invalid={message ? true : undefined}
                      aria-describedby={message ? msgId : undefined}
                      onChange={(e) => {
                        set(i, e.target.value);
                      }}
                      onBlur={() => onBlurEntry?.(i)}
                    />
                  </div>
                  {!readOnly && (
                    <Button
                      label={`Remove ${name}`}
                      icon={CloseIcon}
                      iconOnly
                      variant="ghost"
                      onClick={() => {
                        remove(i);
                      }}
                    />
                  )}
                </div>
                {message && (
                  <p className="hs-field__error" id={msgId}>
                    <AlertIcon className="hs-icon" aria-hidden />
                    {message}
                  </p>
                )}
              </li>
            );
          })}
        </ol>
      )}
      {values.length === 0 && readOnly && <p className="hs-entries__none">None</p>}
      {hint && (
        <p className="hs-field__hint" id={hintId}>
          {hint}
        </p>
      )}
      {error && (
        <p className="hs-field__error" role="alert">
          <AlertIcon className="hs-icon" aria-hidden />
          {error}
        </p>
      )}
      {readOnly ? (
        <p className="hs-field__hint" id={`${id}-ro`}>
          {readOnlyReason}
        </p>
      ) : (
        <div className="hs-entries__add" ref={addRef}>
          <Button label={`Add ${noun}`} icon={PlusIcon} variant="ghost" size="sm" onClick={add} />
        </div>
      )}
    </fieldset>
  );
}
