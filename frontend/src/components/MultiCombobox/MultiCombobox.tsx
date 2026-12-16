import { Fragment, useCallback, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react';
import { useAnchoredLayer } from '../../hooks/useAnchoredLayer';
import { Chip } from '../Chip';
import type { ComboOption } from '../Combobox';
import { Field, messageId } from '../Field';
import { ChevronDownIcon, SearchIcon, TickIcon } from '../../icons';
import '../Combobox/Combobox.css';
import './MultiCombobox.css';
import { highlight } from '../Combobox/highlight';

export interface MultiComboboxProps {
  label: string;
  options: readonly ComboOption[];
  /** The chosen options' ids, in the order they were chosen. */
  values: readonly string[];
  onChange: (ids: string[]) => void;
  /** What one option is, for messages: "node type". */
  noun: string;
  /** The plural, when adding "s" is wrong: "capabilities". */
  nounPlural?: string;
  hint?: string;
  placeholder?: string;
  /** Lists the choices as chips under the field; off when a FilterBar shows them instead. */
  showChosen?: boolean;
}

/**
 * A text field that filters a list and keeps several choices. Down and Up move the active option;
 * Enter adds or removes it and the list stays open; Backspace in the empty field removes the last
 * choice; Esc closes, a second Esc clears the text. The choices show as removable chips under it.
 */
export function MultiCombobox({
  label,
  options,
  values,
  onChange,
  noun,
  nounPlural,
  hint,
  placeholder,
  showChosen = true,
}: MultiComboboxProps) {
  const controlId = useId();
  const listId = useId();
  const [text, setText] = useState('');
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState<string>();
  const [note, setNote] = useState('');
  const boxRef = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const close = useCallback(() => {
    setOpen(false);
  }, []);
  useAnchoredLayer(open, boxRef, listRef, close);

  useLayoutEffect(() => {
    if (open && listRef.current && boxRef.current)
      listRef.current.style.width = `${String(boxRef.current.offsetWidth)}px`;
  }, [open]);

  const query = text.trim();
  const shown = options.filter((o) => o.label.toLowerCase().includes(query.toLowerCase()));
  const optionId = (id: string) => `${listId}-${id}`;
  const labelOf = (id: string) => options.find((o) => o.id === id)?.label ?? id;
  const nouns = nounPlural ?? `${noun}s`;
  const plural = (n: number) => `${String(n)} ${n === 1 ? noun : nouns}`;

  const toggle = (o: ComboOption) => {
    if (o.disabledReason !== undefined) {
      setNote(`${o.label} cannot be chosen: ${o.disabledReason}.`);
      return;
    }
    const on = values.includes(o.id);
    const next = on ? values.filter((v) => v !== o.id) : [...values, o.id];
    setNote(`${o.label} ${on ? 'removed' : 'added'}, ${plural(next.length)} chosen.`);
    // After an addition the search starts over, ready for the next choice.
    if (!on) setText('');
    onChange(next);
  };

  const remove = (id: string) => {
    const next = values.filter((v) => v !== id);
    setNote(`${labelOf(id)} removed, ${plural(next.length)} chosen.`);
    onChange(next);
    inputRef.current?.focus();
  };

  const move = (by: number) => {
    if (!open) setOpen(true);
    if (shown.length === 0) return;
    const at = shown.findIndex((o) => o.id === active);
    const next = shown[at < 0 ? (by > 0 ? 0 : shown.length - 1) : (at + by + shown.length) % shown.length];
    if (next) {
      setActive(next.id);
      document.getElementById(optionId(next.id))?.scrollIntoView({ block: 'nearest' });
    }
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') move(1);
    else if (e.key === 'ArrowUp') move(-1);
    else if (e.key === 'Enter' && open && active) {
      const o = shown.find((x) => x.id === active);
      if (o) toggle(o);
    } else if (e.key === 'Backspace' && text === '' && values.length > 0) {
      const last = values.at(-1);
      if (last !== undefined) remove(last);
    } else if (e.key === 'Escape') {
      e.stopPropagation();
      if (open) setOpen(false);
      else {
        setText('');
        setActive(undefined);
      }
    } else if (e.key === 'Tab') {
      setOpen(false);
      return;
    } else return;
    e.preventDefault();
  };

  const row = (o: ComboOption) => (
    <li
      key={o.id}
      id={optionId(o.id)}
      role="option"
      className={o.id === active ? 'hs-option is-active' : 'hs-option'}
      aria-selected={values.includes(o.id)}
      aria-disabled={o.disabledReason !== undefined ? true : undefined}
      onPointerDown={(e) => {
        e.preventDefault();
      }}
      onClick={() => {
        setActive(o.id);
        toggle(o);
      }}
    >
      <TickIcon className="hs-icon hs-option__tick" aria-hidden />
      <span className="hs-option__label">{highlight(o.label, query)}</span>
      {(o.disabledReason ?? o.meta) && <span className="hs-option__meta">{o.disabledReason ?? o.meta}</span>}
    </li>
  );

  const groups = [...new Set(shown.map((o) => o.group ?? ''))];
  const count = `${String(shown.length)} ${shown.length === 1 ? 'result' : 'results'}`;
  const chosenId = `${controlId}-chosen`;
  const described = [hint ? messageId(controlId) : '', showChosen && values.length > 0 ? chosenId : '']
    .filter(Boolean)
    .join(' ');

  return (
    <div className="hs-combo hs-multi">
      <Field controlId={controlId} label={label} hint={hint}>
        <div className="hs-control" ref={boxRef}>
          <span className="hs-control__affix">
            <SearchIcon className="hs-icon" aria-hidden />
          </span>
          <input
            ref={inputRef}
            id={controlId}
            type="text"
            role="combobox"
            autoComplete="off"
            aria-autocomplete="list"
            aria-expanded={open}
            aria-controls={`${listId}-layer`}
            aria-activedescendant={open && active ? optionId(active) : undefined}
            aria-describedby={described || undefined}
            placeholder={values.length > 0 ? `${plural(values.length)} chosen` : placeholder}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setOpen(true);
              setActive(undefined);
              setNote('');
            }}
            onKeyDown={onKey}
          />
          <button
            type="button"
            className="hs-combo__toggle"
            tabIndex={-1}
            aria-label={`Show all ${nouns}`}
            data-tip={`Show all ${nouns}`}
            onPointerDown={(e) => {
              e.preventDefault();
            }}
            onClick={() => {
              setText('');
              setOpen((o) => !o);
              inputRef.current?.focus();
            }}
          >
            <ChevronDownIcon className="hs-icon" aria-hidden />
          </button>
        </div>
      </Field>
      {showChosen && values.length > 0 && (
        <ul className="hs-multi__chosen" id={chosenId} aria-label={`Chosen ${nouns}`}>
          {values.map((id) => (
            <li key={id}>
              <Chip
                label={labelOf(id)}
                onRemove={() => {
                  remove(id);
                }}
              />
            </li>
          ))}
        </ul>
      )}
      <span className="hs-visually-hidden" role="status">
        {note || (open ? count : '')}
      </span>
      <div ref={listRef} id={`${listId}-layer`} className="hs-listbox" popover="manual">
        {shown.length === 0 ? (
          <p className="hs-listbox__note">
            No {noun} matches &quot;{query}&quot;. Check the name or clear the search.
          </p>
        ) : (
          <ul id={listId} className="hs-listbox__list" role="listbox" aria-label={label} aria-multiselectable>
            {groups.map((g) => {
              const rows = shown.filter((o) => (o.group ?? '') === g).map(row);
              return g ? (
                <li key={g} role="none">
                  <div className="hs-listbox__group" id={`${listId}-g-${g}`}>
                    {g}
                  </div>
                  <ul className="hs-listbox__list" role="group" aria-labelledby={`${listId}-g-${g}`}>
                    {rows}
                  </ul>
                </li>
              ) : (
                <Fragment key="">{rows}</Fragment>
              );
            })}
          </ul>
        )}
      </div>
    </div>
  );
}
