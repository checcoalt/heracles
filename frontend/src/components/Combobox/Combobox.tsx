import {
  Fragment,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
} from 'react';
import { useAnchoredLayer } from '../../hooks/useAnchoredLayer';
import { ChevronDownIcon, SearchIcon, SpinnerIcon, TickIcon } from '../../icons';
import { Field, messageId, useRegisterValidator } from '../Field';
import './Combobox.css';
import { highlight } from './highlight';
import { useSlow } from '../../hooks/useSlow';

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

export interface ComboboxProps {
  label: string;
  options: readonly ComboOption[];
  /** The chosen option's id. */
  value: string | null;
  onChange: (id: string | null) => void;
  /** What one option is, for messages: "node". */
  noun: string;
  optional?: boolean;
  hint?: string;
  error?: string | undefined;
  placeholder?: string;
  /** Remote options are loading; "Searching" shows after a second. */
  loading?: boolean;
  /** Reports whether the currently typed text is invalid so parent forms can prevent stale submits. */
  onInvalidChange?: (invalid: boolean) => void;
}

/**
 * A text field that filters a list as the user types. Down and Up move the active option while
 * focus stays in the field; Enter chooses; Esc closes, a second Esc clears the text.
 */
export function Combobox({
  label,
  options,
  value,
  onChange,
  noun,
  optional = false,
  hint,
  error,
  placeholder,
  loading = false,
  onInvalidChange,
}: ComboboxProps) {
  const controlId = useId();
  const listId = useId();
  const chosen = options.find((o) => o.id === value);
  const [text, setText] = useState(chosen?.label ?? '');
  const [shownValue, setShownValue] = useState(value);
  const [open, setOpen] = useState(false);
  const [all, setAll] = useState(false);
  const [active, setActive] = useState<string>();
  const [own, setOwn] = useState<string>();
  const [note, setNote] = useState('');
  const slow = useSlow(loading);
  const boxRef = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const close = useCallback(() => {
    setOpen(false);
  }, []);
  useAnchoredLayer(open, boxRef, listRef, close);

  if (value !== shownValue) {
    setShownValue(value);
    setText(chosen?.label ?? '');
  }

  // The list is as wide as the field.
  useLayoutEffect(() => {
    if (open && listRef.current && boxRef.current)
      listRef.current.style.width = `${String(boxRef.current.offsetWidth)}px`;
  }, [open]);

  const query = all ? '' : text.trim();
  const shown = options.filter((o) => o.label.toLowerCase().includes(query.toLowerCase()));
  const choosable = shown.filter((o) => o.disabledReason === undefined);
  const optionId = (id: string) => `${listId}-${id}`;

  const choose = (o: ComboOption) => {
    if (o.disabledReason !== undefined) {
      setNote(`${o.label} cannot be chosen: ${o.disabledReason}.`);
      return;
    }
    setText(o.label);
    setShownValue(o.id);
    setOwn(undefined);
    setNote('');
    setOpen(false);
    onChange(o.id);
  };

  const move = (by: number) => {
    if (!open) setOpen(true);
    const list = shown;
    if (list.length === 0) return;
    const at = list.findIndex((o) => o.id === active);
    const next = list[at < 0 ? (by > 0 ? 0 : list.length - 1) : (at + by + list.length) % list.length];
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
      if (o) choose(o);
    } else if (e.key === 'Escape') {
      // The layer's own Esc would move focus; here focus stays in the field.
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

  const checkText = (
    raw: string,
  ): { valid: true; match: ComboOption | null } | { valid: false; message: string } => {
    const t = raw.trim();
    if (t === '') {
      return optional ? { valid: true, match: null } : { valid: false, message: `Choose a ${noun}.` };
    }
    const match = options.find(
      (o) => o.label.toLowerCase() === t.toLowerCase() && o.disabledReason === undefined,
    );
    if (match) return { valid: true, match };
    return { valid: false, message: `No ${noun} named "${t}". Choose one from the list.` };
  };

  const liveInvalid = !checkText(text).valid;
  useEffect(() => {
    onInvalidChange?.(liveInvalid);
  }, [liveInvalid, onInvalidChange]);

  const validateNow = (): boolean => {
    const res = checkText(text);
    if (!res.valid) {
      if (text.trim() === '' && value !== null) onChange(null);
      setOwn(res.message);
      return false;
    }
    if (res.match === null) {
      if (value !== null) onChange(null);
      setOwn(undefined);
    } else {
      if (res.match.id !== value) choose(res.match);
      setOwn(undefined);
    }
    return true;
  };

  useRegisterValidator(controlId, validateNow);

  const onBlur = () => {
    validateNow();
  };

  const row = (o: ComboOption) => (
    <li
      key={o.id}
      id={optionId(o.id)}
      role="option"
      className={o.id === active ? 'hs-option is-active' : 'hs-option'}
      aria-selected={o.id === value}
      aria-disabled={o.disabledReason !== undefined ? true : undefined}
      onPointerDown={(e) => {
        // Keeps focus in the field, so leaving it does not validate half a choice.
        e.preventDefault();
      }}
      onClick={() => {
        choose(o);
      }}
    >
      <TickIcon className="hs-icon hs-option__tick" aria-hidden />
      <span className="hs-option__label">{highlight(o.label, query)}</span>
      {(o.disabledReason ?? o.meta) && <span className="hs-option__meta">{o.disabledReason ?? o.meta}</span>}
    </li>
  );

  const groups = [...new Set(shown.map((o) => o.group ?? ''))];
  const err = own ?? error;
  const message = err ?? hint;
  const classes = ['hs-control', err && 'is-invalid'].filter(Boolean).join(' ');
  const count = loading ? '' : `${String(choosable.length)} ${choosable.length === 1 ? 'result' : 'results'}`;

  return (
    <div className="hs-combo">
      <Field controlId={controlId} label={label} optional={optional} hint={hint} error={err}>
        <div className={classes} ref={boxRef}>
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
            // The layer always exists; the listbox inside it does only when something matches.
            aria-controls={`${listId}-layer`}
            aria-activedescendant={open && active ? optionId(active) : undefined}
            aria-invalid={err ? true : undefined}
            aria-describedby={message ? messageId(controlId) : undefined}
            placeholder={placeholder}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setAll(false);
              setOpen(true);
              setActive(undefined);
              setNote('');
            }}
            onKeyDown={onKey}
            onBlur={onBlur}
          />
          <button
            type="button"
            className="hs-combo__toggle"
            tabIndex={-1}
            aria-label={`Show all ${noun}s`}
            data-tip={`Show all ${noun}s`}
            onPointerDown={(e) => {
              e.preventDefault();
            }}
            onClick={() => {
              setAll(true);
              setOpen((o) => !o);
              inputRef.current?.focus();
            }}
          >
            <ChevronDownIcon className="hs-icon" aria-hidden />
          </button>
        </div>
      </Field>
      <span className="hs-visually-hidden" role="status">
        {open ? note || count : note}
      </span>
      <div ref={listRef} id={`${listId}-layer`} className="hs-listbox" popover="manual">
        {loading ? (
          slow && (
            <p className="hs-listbox__note">
              <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
              Searching
            </p>
          )
        ) : shown.length === 0 ? (
          <p className="hs-listbox__note">
            No {noun} matches &quot;{text.trim()}&quot;. Check the name or clear the search.
          </p>
        ) : (
          <ul id={listId} className="hs-listbox__list" role="listbox" aria-label={label}>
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
