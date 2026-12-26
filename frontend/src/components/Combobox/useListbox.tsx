import {
  Fragment,
  useCallback,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type InputHTMLAttributes,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import { useAnchoredLayer } from '../../hooks/useAnchoredLayer';
import { ChevronDownIcon, SearchIcon, TickIcon } from '../../icons';
import { ControlBox } from '../Field';
import './Combobox.css';
import { highlight } from './highlight';

export interface ComboOption {
  id: string;
  label: string;
  /** Options with the same group are listed together under its name. */
  group?: string;
  /** Short text at the end of the row: a type, an address. */
  meta?: string;
  /** Listed, but not chosen; the reason is its meta text. */
  disabledReason?: string;
}

interface ListboxOptions {
  /** The field's name, which the list takes too. */
  label: string;
  options: readonly ComboOption[];
  /** What one option is, for messages, and the plural of it. */
  noun: string;
  nouns: string;
  /** The text in the field. */
  text: string;
  /** Lists every option, whatever the text. */
  all?: boolean;
  isSelected: (id: string) => boolean;
  multiple?: boolean;
  /** An option that can be chosen was picked. */
  onPick: (o: ComboOption) => void;
  /** The text changed: typed, or cleared with Esc. */
  onText: (text: string) => void;
  /** The arrow button was pressed. */
  onShowAll: () => void;
}

interface Listbox {
  /** The bordered box of the field, for its class and its input. */
  box: (
    input: Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange'>,
    invalid?: boolean,
  ) => ReactNode;
  /** The list and its spoken status, after the field. */
  layer: ReactNode;
  inputRef: RefObject<HTMLInputElement | null>;
  close: () => void;
  /** Says something to screen readers until the text changes. */
  say: (note: string) => void;
}

/**
 * The list under a text field that filters it as the user types. Down and Up move the active option
 * while focus stays in the field; Enter picks it; Esc closes, a second Esc clears the text, and with
 * neither to do it is left to what is around. The field decides what a pick does.
 */
export function useListbox({
  label,
  options,
  noun,
  nouns,
  text,
  all = false,
  isSelected,
  multiple,
  onPick,
  onText,
  onShowAll,
}: ListboxOptions): Listbox {
  const listId = useId();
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

  // The list is as wide as the field.
  useLayoutEffect(() => {
    if (open && listRef.current && boxRef.current)
      listRef.current.style.width = `${String(boxRef.current.offsetWidth)}px`;
  }, [open]);

  const query = all ? '' : text.trim();
  const shown = options.filter((o) => o.label.toLowerCase().includes(query.toLowerCase()));
  const optionId = (id: string) => `${listId}-${id}`;

  const pick = (o: ComboOption) => {
    if (o.disabledReason === undefined) onPick(o);
    else setNote(`${o.label} cannot be chosen: ${o.disabledReason}.`);
  };

  const move = (by: number) => {
    if (!open) setOpen(true);
    const at = shown.findIndex((o) => o.id === active);
    const next = shown[at < 0 ? (by > 0 ? 0 : shown.length - 1) : (at + by + shown.length) % shown.length];
    if (next) {
      setActive(next.id);
      document.getElementById(optionId(next.id))?.scrollIntoView({ block: 'nearest' });
    }
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') move(1);
    else if (e.key === 'ArrowUp') move(-1);
    else if (e.key === 'Enter' && open && active) {
      const o = shown.find((x) => x.id === active);
      if (o) pick(o);
    } else if (e.key === 'Escape') {
      if (!open && text === '') return;
      // The layer's own Esc would move focus; here focus stays in the field.
      e.stopPropagation();
      if (open) setOpen(false);
      else {
        onText('');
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
      aria-selected={isSelected(o.id)}
      aria-disabled={o.disabledReason !== undefined ? true : undefined}
      onPointerDown={(e) => {
        // Keeps focus in the field, so leaving it does not validate half a choice.
        e.preventDefault();
      }}
      onClick={() => {
        setActive(o.id);
        pick(o);
      }}
    >
      <TickIcon className="hs-icon hs-option__tick" aria-hidden />
      <span className="hs-option__label">{highlight(o.label, query)}</span>
      {(o.disabledReason ?? o.meta) && <span className="hs-option__meta">{o.disabledReason ?? o.meta}</span>}
    </li>
  );

  const groups = [...new Set(shown.map((o) => o.group ?? ''))];
  const choosable = shown.filter((o) => o.disabledReason === undefined).length;
  return {
    inputRef,
    close,
    say: setNote,
    box: (input, invalid = false) => (
      <ControlBox invalid={invalid} ref={boxRef}>
        <span className="hs-control__affix">
          <SearchIcon className="hs-icon" aria-hidden />
        </span>
        <input
          {...input}
          ref={inputRef}
          type="text"
          role="combobox"
          autoComplete="off"
          aria-autocomplete="list"
          aria-expanded={open}
          // The layer always exists; the listbox inside it does only when something matches.
          aria-controls={`${listId}-layer`}
          aria-activedescendant={open && active ? optionId(active) : undefined}
          aria-invalid={invalid ? true : undefined}
          value={text}
          onChange={(e) => {
            onText(e.target.value);
            setOpen(true);
            setActive(undefined);
            setNote('');
          }}
          onKeyDown={(e) => {
            input.onKeyDown?.(e);
            if (!e.defaultPrevented) onKeyDown(e);
          }}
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
            onShowAll();
            setOpen((o) => !o);
            inputRef.current?.focus();
          }}
        >
          <ChevronDownIcon className="hs-icon" aria-hidden />
        </button>
      </ControlBox>
    ),
    layer: (
      <>
        <span className="hs-visually-hidden" role="status">
          {note || (open ? `${String(choosable)} ${choosable === 1 ? 'result' : 'results'}` : '')}
        </span>
        <div ref={listRef} id={`${listId}-layer`} className="hs-listbox" popover="manual">
          {shown.length === 0 ? (
            <p className="hs-listbox__note">
              No {noun} matches &quot;{query}&quot;. Check the name or clear the search.
            </p>
          ) : (
            <ul
              id={listId}
              className="hs-listbox__list"
              role="listbox"
              aria-label={label}
              aria-multiselectable={multiple}
            >
              {groups.map((g) => {
                const rows = shown.filter((o) => (o.group ?? '') === g).map(row);
                return g ? (
                  <li key={g} role="none">
                    <div className="hs-overline hs-listbox__group" id={`${listId}-g-${g}`}>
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
      </>
    ),
  };
}
