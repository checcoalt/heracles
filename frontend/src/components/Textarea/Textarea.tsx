import { useId, useLayoutEffect, useRef, type KeyboardEvent, type TextareaHTMLAttributes } from 'react';
import { Field, messageId } from '../Field';
import './Textarea.css';

export interface TextareaProps extends Omit<
  TextareaHTMLAttributes<HTMLTextAreaElement>,
  'disabled' | 'maxLength'
> {
  label: string;
  value: string;
  optional?: boolean;
  hint?: string;
  /** Shown once the user has left the field, or after submit; it clears as soon as the text is valid. */
  error?: string | undefined;
  /** Code, configs and logs use the code font. */
  mono?: boolean;
  /** A soft limit: the count turns red past it, typing is never blocked and pasted text never cut. */
  limit?: number;
  disabledReason?: string;
}

const NEAR = 20;
const fieldSizing =
  typeof CSS !== 'undefined' && typeof CSS.supports === 'function' && CSS.supports('field-sizing', 'content');

/** Multi-line text that grows with its content up to 12 lines, then scrolls. Ctrl+Enter submits. */
export function Textarea({
  label,
  value,
  optional = false,
  hint,
  error,
  mono = false,
  limit,
  disabledReason,
  readOnly,
  id,
  onKeyDown,
  ...rest
}: TextareaProps) {
  const autoId = useId();
  const controlId = id ?? autoId;
  const ref = useRef<HTMLTextAreaElement>(null);
  const message = error ?? disabledReason ?? hint;

  // Browsers without field-sizing grow the box by script; the CSS max-height still caps it.
  useLayoutEffect(() => {
    const el = ref.current;
    if (fieldSizing || !el) return;
    el.style.height = 'auto';
    el.style.height = `${String(el.scrollHeight)}px`;
  }, [value]);

  const left = limit === undefined ? undefined : limit - value.length;
  // Announced only near the limit and past it, never on every key.
  const announce =
    left === undefined || left > NEAR
      ? ''
      : left < 0
        ? `${String(-left)} characters over the limit`
        : `${String(left)} characters left`;

  const classes = [
    'hs-control',
    'hs-control--multiline',
    mono && 'hs-control--mono',
    (error ?? (left !== undefined && left < 0)) && 'is-invalid',
    disabledReason && 'is-disabled',
    readOnly && 'is-readonly',
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <Field
      controlId={controlId}
      label={label}
      optional={optional}
      hint={disabledReason ?? hint}
      error={error}
      aside={
        limit !== undefined && (
          <span className={left !== undefined && left < 0 ? 'hs-field__count is-over' : 'hs-field__count'}>
            <span aria-hidden>
              {value.length} / {limit}
            </span>
            <span className="hs-visually-hidden" role="status">
              {announce}
            </span>
          </span>
        )
      }
    >
      <div className={classes}>
        <textarea
          {...rest}
          ref={ref}
          id={controlId}
          value={value}
          disabled={disabledReason !== undefined}
          readOnly={readOnly}
          aria-invalid={error ? true : undefined}
          aria-describedby={message ? messageId(controlId) : undefined}
          onKeyDown={(e: KeyboardEvent<HTMLTextAreaElement>) => {
            if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
              e.preventDefault();
              e.currentTarget.form?.requestSubmit();
            }
            onKeyDown?.(e);
          }}
        />
      </div>
    </Field>
  );
}
