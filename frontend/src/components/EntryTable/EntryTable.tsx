import { useId, useRef } from 'react';
import { AlertIcon, ChevronDownIcon, CloseIcon, PlusIcon } from '../../icons';
import { Button } from '../Button';
import '../Select/Select.css';
import './EntryTable.css';

export interface EntryTableColumn {
  key: string;
  /** The column heading, also the start of each cell's name: "Target". */
  label: string;
  /** Shown in an empty cell: "10.0.1.10". */
  placeholder?: string;
  /** Code font, for addresses, names and ports. */
  mono?: boolean;
  /** A CSS width for the column, such as "40%"; the others share the rest. */
  width?: string;
  /**
   * A closed set of values: the cell is a select. An empty value shows as the first option, which
   * should then say what empty means ("Any").
   */
  options?: readonly { value: string; label: string }[];
  /**
   * The text a backend sends in place of a stored secret: a cell holding it shows as set, never
   * the text itself, and a value typed in replaces it.
   */
  redacted?: string;
}

export type EntryTableRow = Readonly<Record<string, string>>;

export interface EntryTableProps {
  /** The table's name: "DNS records". */
  label: string;
  /** One row in words, for Add and Remove: "record". */
  noun: string;
  columns: readonly EntryTableColumn[];
  rows: readonly EntryTableRow[];
  onChange: (rows: EntryTableRow[]) => void;
  /** Called when a cell loses focus, with its row index and column key: the form checks it then. */
  onBlurCell?: (row: number, key: string) => void;
  /** The format, under the label: "A name, then the address it resolves to". */
  hint?: string;
  optional?: boolean;
  /** Per row, per column key: the message for that cell; undefined where it is fine. */
  errors?: readonly (Readonly<Record<string, string | undefined>> | undefined)[];
  /** A problem of the whole table, such as "Add at least one". */
  error?: string | undefined;
  /** Hides Add and Remove and makes the cells read-only; the reason is said once. */
  readOnlyReason?: string;
}

/**
 * Rows of a few short fields the user adds, edits and removes: DNS records, routes, VLANs,
 * firewall rules. The multi-column sibling of EntryList, with the same behavior and wording:
 * Add focuses the new row's first cell; Remove moves focus to the next row, or to Add.
 */
export function EntryTable({
  label,
  noun,
  columns,
  rows,
  onChange,
  onBlurCell,
  hint,
  optional = false,
  errors = [],
  error,
  readOnlyReason,
}: EntryTableProps) {
  const id = useId();
  const bodyRef = useRef<HTMLTableSectionElement>(null);
  const addRef = useRef<HTMLDivElement>(null);
  const readOnly = readOnlyReason !== undefined;
  // Focus lands after React has drawn the change.
  const focusRow = (index: number) => {
    requestAnimationFrame(() => {
      const target = bodyRef.current?.rows[index]?.querySelector<HTMLElement>('input, select');
      if (target) target.focus();
      else addRef.current?.querySelector('button')?.focus();
    });
  };
  // A new row: empty text, and each select at its first option.
  const empty = (): EntryTableRow =>
    Object.fromEntries(columns.map((c) => [c.key, c.options?.[0]?.value ?? '']));
  const set = (index: number, key: string, value: string) => {
    onChange(rows.map((r, i) => (i === index ? { ...r, [key]: value } : r)));
  };
  const add = () => {
    onChange([...rows, empty()]);
    focusRow(rows.length);
  };
  const remove = (index: number) => {
    onChange(rows.filter((_, i) => i !== index));
    focusRow(index);
  };
  const messages = rows.flatMap((_, i) =>
    columns.flatMap((c) => {
      const m = errors[i]?.[c.key];
      return m ? [{ row: i, key: c.key, text: `Row ${String(i + 1)}, ${c.label}: ${m}` }] : [];
    }),
  );
  const msgId = (row: number, key: string) => `${id}-${String(row)}-${key}-error`;
  const hintId = `${id}-hint`;
  const describedBy = [hint && hintId, readOnly && `${id}-ro`].filter(Boolean).join(' ');
  return (
    <fieldset className="hs-entrytable" aria-describedby={describedBy || undefined}>
      <legend className="hs-field__label">
        {label}
        {optional && <span className="hs-field__optional"> (optional)</span>}
      </legend>
      {rows.length > 0 && (
        <table className="hs-entrytable__table">
          <colgroup>
            {columns.map((c) => (
              <col key={c.key} style={c.width ? { width: c.width } : undefined} />
            ))}
            {!readOnly && <col className="hs-entrytable__actions-col" />}
          </colgroup>
          <thead>
            <tr>
              {columns.map((c) => (
                <th key={c.key} scope="col">
                  {c.label}
                </th>
              ))}
              {!readOnly && (
                <th scope="col">
                  <span className="hs-visually-hidden">Actions</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody ref={bodyRef}>
            {rows.map((r, i) => (
              // Rows have no stable id; the index is their identity while the table is edited.
              <tr key={i}>
                {columns.map((c) => {
                  const message = errors[i]?.[c.key];
                  // A stored secret shows as set; typing replaces it.
                  const masked = c.redacted !== undefined && r[c.key] === c.redacted;
                  return (
                    <td key={c.key}>
                      <div
                        className={[
                          'hs-control',
                          c.options && 'hs-select',
                          c.mono && 'hs-control--mono',
                          message && 'is-invalid',
                          readOnly && 'is-readonly',
                        ]
                          .filter(Boolean)
                          .join(' ')}
                      >
                        {c.options ? (
                          <>
                            <select
                              value={r[c.key] ?? ''}
                              aria-label={`${c.label}, row ${String(i + 1)}`}
                              disabled={readOnly}
                              aria-invalid={message ? true : undefined}
                              aria-describedby={message ? msgId(i, c.key) : undefined}
                              onChange={(e) => {
                                set(i, c.key, e.target.value);
                              }}
                              onBlur={() => onBlurCell?.(i, c.key)}
                            >
                              {/* A value that is not an option, such as one typed before, stays visible. */}
                              {!c.options.some((o) => o.value === (r[c.key] ?? '')) && (
                                <option value={r[c.key] ?? ''}>{r[c.key] ?? ''}</option>
                              )}
                              {c.options.map((o) => (
                                <option key={o.value} value={o.value}>
                                  {o.label}
                                </option>
                              ))}
                            </select>
                            <ChevronDownIcon className="hs-icon hs-select__chevron" aria-hidden />
                          </>
                        ) : (
                          <input
                            {...(masked && { type: 'password' })}
                            value={masked ? '' : (r[c.key] ?? '')}
                            aria-label={`${c.label}, row ${String(i + 1)}`}
                            placeholder={masked ? 'Set, type to replace' : c.placeholder}
                            readOnly={readOnly}
                            spellCheck={false}
                            autoComplete="off"
                            aria-invalid={message ? true : undefined}
                            aria-describedby={message ? msgId(i, c.key) : undefined}
                            onChange={(e) => {
                              set(i, c.key, e.target.value);
                            }}
                            onBlur={() => onBlurCell?.(i, c.key)}
                          />
                        )}
                      </div>
                    </td>
                  );
                })}
                {!readOnly && (
                  <td className="hs-entrytable__actions">
                    <Button
                      label={`Remove ${noun} ${String(i + 1)}`}
                      icon={CloseIcon}
                      iconOnly
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        remove(i);
                      }}
                    />
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {rows.length === 0 && readOnly && <p className="hs-entrytable__none">None</p>}
      {hint && (
        <p className="hs-field__hint" id={hintId}>
          {hint}
        </p>
      )}
      {messages.map((m) => (
        <p key={`${String(m.row)}-${m.key}`} className="hs-field__error" id={msgId(m.row, m.key)}>
          <AlertIcon className="hs-icon" aria-hidden />
          {m.text}
        </p>
      ))}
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
        <div className="hs-entrytable__add" ref={addRef}>
          <Button label={`Add ${noun}`} icon={PlusIcon} variant="ghost" size="sm" onClick={add} />
        </div>
      )}
    </fieldset>
  );
}
