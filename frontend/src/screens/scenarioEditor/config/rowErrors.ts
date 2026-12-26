import type { EntryTableRow } from '../../../components';

/** What a column asks of its cells. */
export interface CellRule {
  key: string;
  /** The message for an empty cell of a row that has others. */
  required?: string;
  /** Whole numbers, from 1 to this one. */
  number?: number;
  /** Several values in a cell, between commas or spaces; one otherwise. */
  list?: boolean;
  /** No two rows have the same value. */
  unique?: boolean;
}

/** Whether nothing is written in a row: such a row is not saved, and no other is left out. */
export function isBlank(row: object): boolean {
  return Object.values(row).every((cell) => String(cell).trim() === '');
}

/** What is wrong with a number typed as text, from 1 to `max`. */
export function numberError(text: string, max: number): string | undefined {
  const t = text.trim();
  const right = /^\d+$/.test(t) && Number(t) >= 1 && Number(t) <= max;
  return right ? undefined : `Enter a whole number from 1 to ${String(max)}.`;
}

/** The wrong cells of a table, by "<table>.<row>.<column>": the one check of every table of the dialog. */
export function rowErrors(
  table: string,
  columns: readonly CellRule[],
  rows: readonly EntryTableRow[],
): Record<string, string> {
  const errors: Record<string, string> = {};
  const cell = (row: EntryTableRow, key: string) => (row[key] ?? '').trim();
  const problem = (c: CellRule, text: string, before: readonly EntryTableRow[]) => {
    if (text === '') return c.required;
    if (c.unique && before.some((r) => cell(r, c.key) === text)) return 'Another row has this value.';
    const max = c.number;
    if (max === undefined) return undefined;
    const parts = c.list ? text.split(/[\s,]+/).filter(Boolean) : [text];
    return parts.map((x) => numberError(x, max)).find(Boolean);
  };
  rows.forEach((row, i) => {
    if (isBlank(row)) return;
    for (const c of columns) {
      const message = problem(c, cell(row, c.key), rows.slice(0, i));
      if (message) errors[`${table}.${String(i)}.${c.key}`] = message;
    }
  });
  return errors;
}
