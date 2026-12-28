import { useEffect, useId, useState, type KeyboardEvent } from 'react';
import { MinusIcon, PlusIcon } from '../../icons';
import { Button } from '../Button';
import { ControlBox, Field, messageId, useRegisterValidator } from '../Field';
import './NumberField.css';

export interface NumberFieldProps {
  label: string;
  value: number | null;
  /** Called with a valid value, or null when an optional field is emptied. */
  onChange: (value: number | null) => void;
  min: number;
  max: number;
  /** A unit after the value, such as "ms"; also accepted when typed. */
  unit?: string;
  /** The unit in words, for the error example: "milliseconds". */
  unitName?: string;
  optional?: boolean;
  hint?: string;
  /** An error from the form; the field adds its own on leaving it. */
  error?: string | undefined;
  /** Shows minus and plus buttons for the pointer; the arrow keys always step. */
  steppers?: boolean;
  disabledReason?: string;
  /**
   * Fraction digits allowed, typed with a dot: 1 accepts 0.5. Default 0, a whole number. A value with
   * more digits shows rounded, and stays as it is until the text is edited.
   */
  decimals?: number;
  /** What the arrow keys and buttons step by, ten times that with Shift or the Page keys; one unit of the last digit by default. */
  step?: number;
  /**
   * Told the value the text stands for while it is typed, before `onChange` takes it on leaving the
   * field: for a preview of what it selects. Undefined while the text is not valid.
   */
  onTyping?: (value: number | null | undefined) => void;
}

/**
 * Reads what the user typed: spaces, thousands separators and the unit are accepted; with
 * `decimals`, up to that many fraction digits after a dot.
 */
export function parseNumber(text: string, unit?: string, decimals = 0): number | null {
  let t = text.trim();
  if (unit && t.toLowerCase().endsWith(unit.toLowerCase())) t = t.slice(0, -unit.length);
  t = t.replace(/[\s,_]/g, '');
  const pattern =
    decimals > 0
      ? new RegExp(`^-?(\\d+(\\.\\d{0,${String(decimals)}})?|\\.\\d{1,${String(decimals)}})$`)
      : /^-?\d+$/;
  return pattern.test(t) ? Number(t) : null;
}

/** The value as shown: rounded to `decimals`, without trailing zeros. */
export function formatNumber(n: number, decimals = 0): string {
  return decimals > 0 ? String(Number(n.toFixed(decimals))) : String(Math.round(n));
}

/** A whole number with its unit, a range, and keys to step it. */
export function NumberField({
  label,
  value,
  onChange,
  min,
  max,
  unit,
  unitName,
  optional = false,
  hint,
  error,
  steppers = true,
  disabledReason,
  decimals = 0,
  step = 10 ** -decimals,
  onTyping,
}: NumberFieldProps) {
  const show = (n: number) => formatNumber(n, decimals);
  const controlId = useId();
  const [text, setText] = useState(value === null ? '' : show(value));
  const [own, setOwn] = useState<string>();
  const [shown, setShown] = useState(value);
  // A new value from outside replaces the text and its error, as long as it is not the user's own edit.
  if (value !== shown) {
    setShown(value);
    setOwn(undefined);
    setText(value === null ? '' : show(value));
  }
  const err = own ?? error;
  const range = `${String(min)} to ${String(max)}`;
  const kind =
    decimals > 0
      ? `a number with up to ${String(decimals)} decimal${decimals === 1 ? '' : 's'}`
      : 'a whole number';
  const sample =
    decimals > 0
      ? show(Math.min(max, Math.max(min, value ?? min + step * 5)))
      : String(Math.min(max, Math.max(min, value ?? min)));
  const example = `Enter ${kind} from ${range}${unitName ? ` ${unitName}` : ''}, such as ${sample}.`;

  const commit = (next: number) => {
    const v = Number(formatNumber(Math.min(max, Math.max(min, next)), decimals));
    setOwn(undefined);
    setText(show(v));
    setShown(v);
    onChange(v);
  };
  const current = parseNumber(text, unit, decimals) ?? value ?? min;

  const checkText = (
    raw: string,
  ): { valid: true; next: number | null } | { valid: false; message: string } => {
    if (raw.trim() === '') {
      if (optional) return { valid: true, next: null };
      return { valid: false, message: `Enter a value. ${example}` };
    }
    const n = parseNumber(raw, unit, decimals);
    if (n === null) return { valid: false, message: example };
    // Out of range is an error; the value is never changed silently to fit.
    if (n < min || n > max) return { valid: false, message: `${String(n)} is out of range. ${example}` };
    return { valid: true, next: n };
  };

  const typed = checkText(text);
  const typing = typed.valid ? typed.next : undefined;
  useEffect(() => {
    onTyping?.(typing);
  }, [typing, onTyping]);

  const validateNow = (): boolean => {
    if (disabledReason !== undefined) return true;
    const res = checkText(text);
    if (!res.valid) {
      setOwn(res.message);
      return false;
    }
    if (res.next === null) {
      setOwn(undefined);
      setShown(null);
      if (value !== null) onChange(null);
    } else if (value === null || text !== show(value)) {
      commit(res.next);
    } else {
      // Left as it was: the value may have more digits than the text shows.
      setOwn(undefined);
    }
    return true;
  };

  useRegisterValidator(controlId, validateNow);

  const onBlur = () => {
    // A field that never had a value was only passed over: submit checks it.
    if (text !== '' || value !== null || err) validateNow();
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    const big = step * 10;
    const small = e.shiftKey ? big : step;
    const steps: Record<string, number> = { ArrowUp: small, ArrowDown: -small, PageUp: big, PageDown: -big };
    const by = steps[e.key];
    if (by !== undefined) commit(current + by);
    else if (e.key === 'Home') commit(min);
    else if (e.key === 'End') commit(max);
    else return;
    e.preventDefault();
  };

  const stepper = (by: number) => {
    const atLimit = by < 0 ? current <= min : current >= max;
    const name = by < 0 ? 'Decrease' : 'Increase';
    return (
      <Button
        label={`${name} ${label}`}
        icon={by < 0 ? MinusIcon : PlusIcon}
        iconOnly
        variant="ghost"
        size="sm"
        tabIndex={-1}
        aria-disabled={atLimit || disabledReason !== undefined ? true : undefined}
        data-tip={atLimit ? `${String(by < 0 ? min : max)} is the ${by < 0 ? 'minimum' : 'maximum'}` : name}
        onClick={() => {
          commit(current + by);
        }}
      />
    );
  };

  const message = err ?? disabledReason ?? hint;
  const unitId = `${controlId}-unit`;
  const describedBy = [unit ? unitId : undefined, message ? messageId(controlId) : undefined]
    .filter(Boolean)
    .join(' ');
  return (
    <Field controlId={controlId} label={label} optional={optional} hint={disabledReason ?? hint} error={err}>
      <ControlBox className="hs-number" invalid={Boolean(err)} disabled={disabledReason !== undefined}>
        <input
          id={controlId}
          type="text"
          inputMode={decimals > 0 ? 'decimal' : 'numeric'}
          autoComplete="off"
          value={text}
          disabled={disabledReason !== undefined}
          aria-invalid={err ? true : undefined}
          aria-describedby={describedBy || undefined}
          onChange={(e) => {
            setText(e.target.value);
          }}
          onBlur={onBlur}
          onKeyDown={onKey}
        />
        {unit && (
          <>
            <span className="hs-control__affix" aria-hidden>
              {unit}
            </span>
            <span id={unitId} className="hs-visually-hidden">
              {unitName ?? unit}
            </span>
          </>
        )}
        {steppers && (
          <span className="hs-number__steppers">
            {stepper(-step)}
            {stepper(step)}
          </span>
        )}
      </ControlBox>
    </Field>
  );
}
