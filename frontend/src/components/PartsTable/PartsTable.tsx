import { useState } from 'react';
import { EntryTable, type EntryTableProps, type EntryTableRow } from '../EntryTable';

export interface PartsTableProps extends Omit<
  EntryTableProps,
  'rows' | 'onChange' | 'errors' | 'onBlurCell'
> {
  /** The stored entries, one string each: "8080:80/tcp". */
  values: readonly string[];
  /** Called with the entries joined back into strings. */
  onChange: (values: string[]) => void;
  /** An entry's columns: "8080:80/tcp" gives host, container and protocol. */
  split: (entry: string) => EntryTableRow;
  /** The entry of a row; an empty row should give an empty string. */
  join: (row: EntryTableRow) => string;
  /** One message per entry, from the form's checks; undefined where the entry is fine. */
  errors?: readonly (string | undefined)[];
  /** The column an entry's message is shown on; the first column by default. */
  errorColumn?: (message: string) => string;
  /** Called when a cell of an entry loses focus, with the entry's index. */
  onBlurEntry?: (index: number) => void;
}

/**
 * A list of strings edited as table rows: each entry is split into columns on read and joined
 * on write, so the stored strings and their checks stay as they are. The rows keep what the
 * user typed: re-splitting the joined strings on every key would move a half-typed part into
 * another column ("r" is not a mode yet). They follow `values` again only when those change from
 * elsewhere, such as Discard or a reload.
 */
export function PartsTable({
  values,
  onChange,
  split,
  join,
  errors = [],
  errorColumn,
  onBlurEntry,
  columns,
  ...table
}: PartsTableProps) {
  const [typed, setTyped] = useState<readonly EntryTableRow[]>(() => values.map(split));
  const same = typed.length === values.length && typed.every((r, i) => join(r) === values[i]);
  const rows = same ? typed : values.map(split);
  const first = columns[0]?.key ?? '';
  return (
    <EntryTable
      {...table}
      columns={columns}
      rows={rows}
      errors={values.map((_, i) => {
        const message = errors[i];
        return message ? { [errorColumn ? errorColumn(message) : first]: message } : undefined;
      })}
      onChange={(next) => {
        setTyped(next);
        onChange(next.map(join));
      }}
      {...(onBlurEntry && {
        onBlurCell: (row: number) => {
          onBlurEntry(row);
        },
      })}
    />
  );
}
