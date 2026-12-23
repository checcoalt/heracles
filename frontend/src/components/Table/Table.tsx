import { useEffect, useId, useMemo, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import { ArrowDownIcon, ArrowUpIcon, CloseIcon, SortIcon, SpinnerIcon } from '../../icons';
import '../Checkbox/Checkbox.css';
import { Button } from '../Button';
import { Skeleton } from '../EmptyState';
import { Menu, type MenuEntry } from '../Menu';
import './Table.css';
import { useSlow } from '../../hooks/useSlow';

export interface Column<T> {
  id: string;
  header: string;
  cell: (row: T) => ReactNode;
  /** Makes the column sortable. */
  sortValue?: (row: T) => string | number;
  /** Numbers align right, so their digits line up. */
  numeric?: boolean;
  /** In a narrow table low columns leave first (under 40em), then medium (under 28em). */
  priority?: 'high' | 'medium' | 'low';
}

export type SortDirection = 'ascending' | 'descending';

export interface TableProps<T> {
  /** Names the table; shown above it. */
  caption: string;
  columns: readonly Column<T>[];
  rows: readonly T[];
  rowId: (row: T) => string;
  /** The row's name in labels: "Select plc-1", "Actions for plc-1". */
  rowName: (row: T) => string;
  defaultSort?: { column: string; direction: SortDirection };
  /** The count in the bar, such as "12 scenarios"; leave it out when a FilterBar above already counts. */
  countLabel?: ((count: number) => string) | undefined;
  /** The table's own actions, in the bar while nothing is selected. */
  actions?: ReactNode;
  /** Rows can be selected; the bar then shows the count and these actions. */
  bulkActions?: (ids: ReadonlySet<string>) => ReactNode;
  selected?: ReadonlySet<string>;
  onSelectedChange?: (ids: ReadonlySet<string>) => void;
  rowActions?: (row: T) => readonly MenuEntry[];
  /** Work running on a row, such as "Removing": it replaces the row's actions until it ends. */
  rowBusy?: (row: T) => string | undefined;
  /** loading shows placeholder rows only after a second; error shows the error message. */
  state?: 'ready' | 'loading' | 'error';
  /** EmptyState for no rows: first use or no results. */
  empty?: ReactNode;
  /** EmptyState for a failed load, with Retry; its first button takes focus. */
  error?: ReactNode;
}

const SKELETON_ROWS = 4;
/** How many rows a table without selection draws before Show more: a long one is slow to draw. */
const PAGE = 100;

/** Rows of records with sortable columns, selection, row actions and every data state. */
export function Table<T>({
  caption,
  columns,
  rows,
  rowId,
  rowName,
  defaultSort,
  countLabel,
  actions,
  bulkActions,
  selected,
  onSelectedChange,
  rowActions,
  rowBusy,
  state = 'ready',
  empty,
  error,
}: TableProps<T>) {
  const captionId = useId();
  const [sort, setSort] = useState(defaultSort);
  const [limit, setLimit] = useState(PAGE);
  const slow = useSlow(state === 'loading');
  const anchor = useRef<string | null>(null);
  const errorRef = useRef<HTMLTableCellElement>(null);
  const selectable = bulkActions !== undefined && selected !== undefined && onSelectedChange !== undefined;

  const sorted = useMemo(() => {
    const col = columns.find((c) => c.id === sort?.column);
    if (!col?.sortValue || !sort) return rows;
    const key = col.sortValue;
    const dir = sort.direction === 'ascending' ? 1 : -1;
    return [...rows].sort((a, b) => {
      const x = key(a);
      const y = key(b);
      return (
        (typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y))) * dir
      );
    });
  }, [rows, columns, sort]);

  const ids = useMemo(() => sorted.map(rowId), [sorted, rowId]);
  // Rows that left (filtered out, deleted) leave the selection: a bulk action never touches unseen rows.
  useEffect(() => {
    if (!selectable) return;
    const kept = new Set([...selected].filter((id) => ids.includes(id)));
    if (kept.size !== selected.size) onSelectedChange(kept);
  }, [ids, selectable, selected, onSelectedChange]);

  useEffect(() => {
    if (state === 'error') errorRef.current?.querySelector<HTMLElement>('button, [href]')?.focus();
  }, [state]);

  const count = selectable ? selected.size : 0;
  const all = ids.length > 0 && count === ids.length;

  const toggle = (id: string, e: MouseEvent<HTMLInputElement>) => {
    if (!selectable) return;
    const next = new Set(selected);
    const on = !selected.has(id);
    // Shift extends from the last row clicked, in the order shown.
    if (e.shiftKey && anchor.current && ids.includes(anchor.current)) {
      const from = Math.min(ids.indexOf(anchor.current), ids.indexOf(id));
      const to = Math.max(ids.indexOf(anchor.current), ids.indexOf(id));
      for (const rid of ids.slice(from, to + 1)) {
        if (on) next.add(rid);
        else next.delete(rid);
      }
    } else if (on) next.add(id);
    else next.delete(id);
    anchor.current = id;
    onSelectedChange(next);
  };

  const hasActions = rowActions !== undefined || rowBusy !== undefined;
  const span = columns.length + (selectable ? 1 : 0) + (hasActions ? 1 : 0);
  let body: ReactNode;
  if (state === 'error') {
    body = (
      <tr>
        <td colSpan={span} ref={errorRef}>
          {error}
        </td>
      </tr>
    );
  } else if (state === 'loading') {
    body = slow
      ? Array.from({ length: SKELETON_ROWS }, (_, i) => (
          <tr key={i} aria-hidden>
            {Array.from({ length: span }, (__, j) => (
              <td key={j}>
                <Skeleton width={j === 0 ? 0.5 : 0.8} />
              </td>
            ))}
          </tr>
        ))
      : null;
  } else if (sorted.length === 0) {
    body = (
      <tr>
        <td colSpan={span}>{empty}</td>
      </tr>
    );
  } else {
    // Every row that can be selected is drawn, so a bulk action never touches one out of sight.
    const drawn = selectable ? sorted : sorted.slice(0, limit);
    const more = sorted.length - drawn.length;
    const drawnRows = drawn.map((row) => {
      const id = rowId(row);
      const isSel = selectable && selected.has(id);
      const busy = rowBusy?.(row);
      return (
        <tr key={id} aria-selected={selectable ? isSel : undefined} aria-busy={busy ? true : undefined}>
          {selectable && (
            <td className="is-check">
              <CheckCell
                label={`Select ${rowName(row)}`}
                checked={isSel}
                onClick={(e) => {
                  toggle(id, e);
                }}
              />
            </td>
          )}
          {columns.map((c) => (
            <td
              key={c.id}
              className={c.numeric ? 'is-num' : undefined}
              data-priority={c.priority === 'high' ? undefined : c.priority}
            >
              {c.cell(row)}
            </td>
          ))}
          {hasActions && (
            <td className="is-actions">
              {busy ? (
                <span className="hs-table__busy" role="status">
                  <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
                  {busy}
                  <span className="hs-visually-hidden"> {rowName(row)}</span>
                </span>
              ) : (
                rowActions && (
                  <Menu
                    label={`Actions for ${rowName(row)}`}
                    iconOnly
                    variant="ghost"
                    size="sm"
                    entries={rowActions(row)}
                  />
                )
              )}
            </td>
          )}
        </tr>
      );
    });
    body = (
      <>
        {drawnRows}
        {more > 0 && (
          <tr>
            <td colSpan={span}>
              <Button
                label={`Show ${String(Math.min(more, PAGE))} more of ${String(more)}`}
                variant="ghost"
                size="sm"
                onClick={() => {
                  setLimit(limit + PAGE);
                }}
              />
            </td>
          </tr>
        )}
      </>
    );
  }

  return (
    <div className="hs-table-block">
      {count > 0 && bulkActions ? (
        <div className="hs-bulkbar" role="region" aria-label="Selection">
          <span className="hs-bulkbar__count" role="status">
            {count} selected
          </span>
          {bulkActions(selected ?? new Set())}
          <Button
            label="Clear selection"
            icon={CloseIcon}
            variant="ghost"
            size="sm"
            onClick={() => {
              onSelectedChange?.(new Set());
            }}
          />
        </div>
      ) : (
        (countLabel !== undefined || actions !== undefined) && (
          <div className="hs-bulkbar hs-bulkbar--idle">
            {/* While loading or failed the count would be false, so it is left out. */}
            <span className="hs-bulkbar__count">
              {state === 'ready' && countLabel ? countLabel(rows.length) : ''}
            </span>
            {actions}
          </div>
        )
      )}
      <div className="hs-table-wrap" tabIndex={0} role="region" aria-labelledby={captionId}>
        <table className="hs-table" aria-busy={state === 'loading' ? true : undefined}>
          <caption id={captionId}>{caption}</caption>
          <thead>
            <tr>
              {selectable && (
                <th className="is-check" scope="col">
                  <CheckCell
                    label={`Select all ${caption.toLowerCase()}`}
                    checked={all}
                    indeterminate={count > 0 && !all}
                    disabled={state !== 'ready' || ids.length === 0}
                    onClick={() => {
                      onSelectedChange(all ? new Set() : new Set(ids));
                    }}
                  />
                </th>
              )}
              {columns.map((c) => {
                const active = sort?.column === c.id;
                return (
                  <th
                    key={c.id}
                    scope="col"
                    className={c.numeric ? 'is-num' : undefined}
                    data-priority={c.priority === 'high' ? undefined : c.priority}
                    aria-sort={active ? sort.direction : undefined}
                  >
                    {c.sortValue ? (
                      <button
                        type="button"
                        className="hs-sort"
                        onClick={() => {
                          setSort({
                            column: c.id,
                            direction: active && sort.direction === 'ascending' ? 'descending' : 'ascending',
                          });
                        }}
                      >
                        {c.header}
                        {active ? (
                          sort.direction === 'ascending' ? (
                            <ArrowUpIcon className="hs-icon" aria-hidden />
                          ) : (
                            <ArrowDownIcon className="hs-icon" aria-hidden />
                          )
                        ) : (
                          <SortIcon className="hs-icon hs-sort__idle" aria-hidden />
                        )}
                      </button>
                    ) : (
                      c.header
                    )}
                  </th>
                );
              })}
              {hasActions && (
                <th className="is-actions" scope="col">
                  <span className="hs-visually-hidden">Actions</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>{body}</tbody>
        </table>
      </div>
    </div>
  );
}

interface CheckCellProps {
  label: string;
  checked: boolean;
  indeterminate?: boolean;
  disabled?: boolean;
  onClick: (e: MouseEvent<HTMLInputElement>) => void;
}

/** A bare checkbox for a table cell, named for screen readers only. */
function CheckCell({ label, checked, indeterminate = false, disabled = false, onClick }: CheckCellProps) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = indeterminate;
  }, [indeterminate]);
  return (
    <label className="hs-check">
      <input
        ref={ref}
        type="checkbox"
        className="hs-check__input"
        aria-label={label}
        checked={checked}
        disabled={disabled}
        onChange={() => undefined}
        onClick={onClick}
      />
      <span className="hs-check__box" aria-hidden>
        <svg
          className="hs-check__tick"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="3"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d="M20 6 9 17l-5-5" />
        </svg>
        <svg
          className="hs-check__dash"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="3"
          strokeLinecap="round"
        >
          <path d="M6 12h12" />
        </svg>
      </span>
    </label>
  );
}
