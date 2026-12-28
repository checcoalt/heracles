import { useId, useRef } from 'react';
import { ChevronDownIcon, CloseIcon, PlusIcon } from '../../icons';
import { Button } from '../Button';
import { ControlBox, FieldError } from '../Field';
import '../Select/Select.css';
import '../Textarea/Textarea.css';
import './EntryTable.css';

export interface EntryTableColumn {
  key: string;
  /** The column heading, also the start of each cell's name: "Target". */
  label: string;
  /** Shown in an empty cell: "10.0.1.10"; a function gives that of each row. */
  placeholder?: string | ((row: EntryTableRow) => string);
  /** Code font, for addresses, names and ports. */
  mono?: boolean;
  /** A value may have several lines: the cell grows with them, and Enter adds one. */
  lines?: boolean;
  /** A CSS width for the column, such as "40%"; the others share the rest. */
  width?: string;
  /**
   * A closed set of values: the cell is a select. An empty value shows as the first option, which
   * should then say what empty means ("Any"). A function gives the set of each row, or none for a
   * cell that is typed.
   */
  options?: EntryTableOptions | ((row: EntryTableRow) => EntryTableOptions | undefined);
  /** The other cells of `row` that `value`, just entered in this column, sets: those that depend on it. */
  sets?: (value: string, row: EntryTableRow) => EntryTableRow;
}

type EntryTableOptions = readonly { value: string; label: string }[];

export type EntryTableRow = Readonly<Record<string, string>>;

/** The least a column can take and still be read; a table that has not that much room scrolls sideways. */
const COLUMN_REM = 6.5;

/** The choices of a column's cell in `row`, undefined for a typed cell. */
function optionsOf(column: EntryTableColumn, row: EntryTableRow): EntryTableOptions | undefined {
  return typeof column.options === 'function' ? column.options(row) : column.options;
}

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
  /** The format, under the rows: "A name, then the address it resolves to"; a line break starts another line. */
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
      const target = bodyRef.current?.rows[index]?.querySelector<HTMLElement>('input, textarea, select');
      if (target) target.focus();
      else addRef.current?.querySelector('button')?.focus();
    });
  };
  // A new row: empty text, and each select at its first option.
  const empty = (): EntryTableRow =>
    Object.fromEntries(columns.map((c) => [c.key, optionsOf(c, {})?.[0]?.value ?? '']));
  const set = (index: number, key: string, value: string) => {
    const sets = columns.find((c) => c.key === key)?.sets;
    onChange(rows.map((r, i) => (i === index ? { ...r, ...sets?.(value, r), [key]: value } : r)));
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
        <div className="hs-entrytable__scroll" tabIndex={0} role="group" aria-label={label}>
          <table
            className="hs-entrytable__table"
            style={{ minWidth: `${String(columns.length * COLUMN_REM)}rem` }}
          >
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
                    const options = optionsOf(c, r);
                    // An input would join the lines of its value.
                    const Text = c.lines ? 'textarea' : 'input';
                    return (
                      <td key={c.key}>
                        <ControlBox
                          className={options && 'hs-select'}
                          multiline={c.lines ?? false}
                          mono={c.mono}
                          invalid={Boolean(message)}
                          readOnly={readOnly}
                        >
                          {options ? (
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
                                {!options.some((o) => o.value === (r[c.key] ?? '')) && (
                                  <option value={r[c.key] ?? ''}>{r[c.key] ?? ''}</option>
                                )}
                                {options.map((o) => (
                                  <option key={o.value} value={o.value}>
                                    {o.label}
                                  </option>
                                ))}
                              </select>
                              <ChevronDownIcon className="hs-icon hs-select__chevron" aria-hidden />
                            </>
                          ) : (
                            <Text
                              {...(c.lines && { rows: Math.min(12, (r[c.key] ?? '').split('\n').length) })}
                              value={r[c.key] ?? ''}
                              aria-label={`${c.label}, row ${String(i + 1)}`}
                              placeholder={
                                typeof c.placeholder === 'function' ? c.placeholder(r) : c.placeholder
                              }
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
                        </ControlBox>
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
        </div>
      )}
      {rows.length === 0 && readOnly && <p className="hs-entrytable__none">None</p>}
      {hint && (
        <p className="hs-field__hint" id={hintId}>
          {hint}
        </p>
      )}
      {messages.map((m) => (
        <FieldError key={`${String(m.row)}-${m.key}`} id={msgId(m.row, m.key)}>
          {m.text}
        </FieldError>
      ))}
      {error && <FieldError live>{error}</FieldError>}
      {readOnly ? (
        <p className="hs-field__hint" id={`${id}-ro`}>
          {readOnlyReason}
        </p>
      ) : (
        <div className="hs-entrytable__add" ref={addRef} data-invalid={error ? true : undefined}>
          <Button label={`Add ${noun}`} icon={PlusIcon} variant="ghost" size="sm" onClick={add} />
        </div>
      )}
    </fieldset>
  );
}
