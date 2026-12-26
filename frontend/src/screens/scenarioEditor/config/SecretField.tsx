import { useState } from 'react';
import { Button, Textarea, TextField } from '../../../components';
import { GenerateIcon, LockIcon } from '../../../icons';

export interface SecretFieldProps {
  label: string;
  /** What the controls are called where another field has the same label: "RIP password". */
  name?: string;
  /** The secret the node holds, or "" for none. */
  value: string;
  onChange: (value: string) => void;
  hint?: string;
  /** Makes a new random value in the form the field takes; offers Generate when given. */
  generate?: () => string;
  /** The secret may be left empty: a set one offers Clear. */
  clearable?: boolean;
  /** Several lines, such as a private key in PEM. */
  multiline?: boolean;
  /** What is wrong with the value, once a save was tried. */
  error?: string | undefined;
}

/** An edit under way: the value before it, the text shown, and the value it left in the node. */
interface Edit {
  before: string;
  text: string;
  value: string;
  generated?: boolean;
}

/**
 * A secret that is never shown: "Set" with Replace (and Clear, when it may be empty) when a value exists,
 * a password field otherwise. The value typed goes to the backend; what is stored never comes back.
 */
export function SecretField({
  label,
  name = label,
  value,
  onChange,
  hint,
  generate,
  clearable = false,
  multiline,
  error,
}: SecretFieldProps) {
  const [last, setLast] = useState<Edit>();
  // A value this field did not leave, such as another row's after a removal, is not its edit.
  const edit = last?.value === value ? last : undefined;
  const before = edit?.before ?? value;
  const write = (next: Omit<Edit, 'before'>) => {
    setLast({ before, ...next });
    onChange(next.value);
  };
  const make = generate && (
    <Button
      label="Generate"
      icon={GenerateIcon}
      variant="ghost"
      size="sm"
      aria-label={`Generate ${name}`}
      onClick={() => {
        const v = generate();
        write({ text: v, value: v, generated: true });
      }}
    />
  );
  if (before !== '' && value === '')
    return (
      <div className="sc-cfg-secret">
        <span className="sc-cfg-secret__label">{label}</span>
        <span className="sc-cfg-secret__set">
          Cleared when you save
          <Button
            label="Undo"
            variant="ghost"
            size="sm"
            aria-label={`Undo clearing ${name}`}
            onClick={() => {
              setLast(undefined);
              onChange(before);
            }}
          />
        </span>
      </div>
    );
  if (!edit && value !== '')
    return (
      <div className="sc-cfg-secret">
        <span className="sc-cfg-secret__label">{label}</span>
        <span className="sc-cfg-secret__set">
          <LockIcon className="hs-icon" aria-hidden />
          Set
          <Button
            label="Replace"
            variant="ghost"
            size="sm"
            aria-label={`Replace ${name}`}
            onClick={() => {
              setLast({ before, text: '', value });
            }}
          />
          {clearable && (
            <Button
              label="Clear"
              variant="ghost"
              size="sm"
              aria-label={`Clear ${name}`}
              onClick={() => {
                write({ text: '', value: '' });
              }}
            />
          )}
          {make}
        </span>
        {error && <span className="hs-field__error">{error}</span>}
        {hint && <span className="sc-cfg-hint">{hint}</span>}
      </div>
    );
  const text = {
    label,
    ...(name !== label && { 'aria-label': name }),
    autoComplete: 'new-password',
    value: edit?.text ?? '',
    error,
    optional: clearable && before === '',
  };
  // An emptied field keeps the value there was.
  const type = (v: string) => {
    write({ text: v, value: v || before });
  };
  if (multiline)
    return (
      <Textarea
        {...text}
        mono
        hint={hint ?? 'It is not shown again once saved.'}
        onChange={(e) => {
          type(e.target.value);
        }}
      />
    );
  // A generated value is shown, so it can be copied to whatever must share it, until it is edited.
  const shown = edit?.generated === true;
  const field = (
    <TextField
      {...text}
      type={shown ? 'text' : 'password'}
      mono={shown}
      onChange={(e) => {
        type(e.target.value);
      }}
      hint={
        shown
          ? 'Copy it now: it is not shown again once saved.'
          : (hint ?? 'It is not shown again once saved.')
      }
    />
  );
  if (!make) return field;
  return (
    <div className="sc-cfg-secret-make">
      {field}
      {make}
    </div>
  );
}
