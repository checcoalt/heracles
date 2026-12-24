import { useId, useRef } from 'react';
import { AlertIcon, CloseIcon, PlusIcon } from '../../icons';
import { Button } from '../Button';
import '../Textarea/Textarea.css';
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
}

/**
 * A list of entries the user adds, edits and removes: ports, paths, variables, command arguments.
 * An entry of several lines, such as a script, is a text area. Each entry shows its own error under
 * it. Add focuses the new entry; Remove moves focus to the next entry, or to Add when none is left.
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
}: EntryListProps) {
  const id = useId();
  const listRef = useRef<HTMLOListElement>(null);
  const addRef = useRef<HTMLDivElement>(null);
  // Focus lands after React has drawn the change.
  const focusEntry = (index: number) => {
    requestAnimationFrame(() => {
      const inputs = listRef.current?.querySelectorAll<HTMLElement>('input, textarea');
      const target = inputs?.[index];
      if (target) target.focus();
      else addRef.current?.querySelector('button')?.focus();
    });
  };
  const set = (index: number, value: string) => {
    onChange(values.map((v, i) => (i === index ? value : v)));
    // Its last line break gone, a text area gives way to a new input.
    if (values[index]?.includes('\n') && !value.includes('\n')) focusEntry(index);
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
  return (
    <fieldset className="hs-entries" aria-describedby={hint ? hintId : undefined}>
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
            // An input would join the lines of a script.
            const multiline = v.includes('\n');
            const Control = multiline ? 'textarea' : 'input';
            return (
              // Entries have no stable id; the index is their identity while the list is edited.
              <li key={i} className="hs-entries__item">
                <div className="hs-entries__row">
                  <div
                    className={[
                      'hs-control',
                      multiline && 'hs-control--multiline',
                      mono && 'hs-control--mono',
                      message && 'is-invalid',
                    ]
                      .filter(Boolean)
                      .join(' ')}
                  >
                    <Control
                      value={v}
                      aria-label={name}
                      placeholder={placeholder}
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
                  <Button
                    label={`Remove ${name}`}
                    icon={CloseIcon}
                    iconOnly
                    variant="ghost"
                    onClick={() => {
                      remove(i);
                    }}
                  />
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
      <div className="hs-entries__add" ref={addRef}>
        <Button label={`Add ${noun}`} icon={PlusIcon} variant="ghost" size="sm" onClick={add} />
      </div>
    </fieldset>
  );
}
