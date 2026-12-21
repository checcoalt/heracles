import { useState } from 'react';
import { Button, TextField } from '../../../components';
import { GenerateIcon, LockIcon } from '../../../icons';

export interface SecretFieldProps {
  label: string;
  /** A value is set on this host; it is never read back. */
  isSet: boolean;
  /** A new value typed, undefined to keep what is set, or "" to clear it. */
  value: string | undefined;
  onChange: (value: string | undefined) => void;
  hint?: string;
  /** Makes a new random value in the form the field takes; offers Generate when given. */
  generate?: () => string;
  /** The secret may be left empty: a set one offers Clear. */
  clearable?: boolean;
}

/**
 * A write-only secret: "Set" with Replace (and Clear, when it may be empty) when a value exists,
 * a password field otherwise. The value typed goes to the backend; what is stored never comes back.
 */
export function SecretField({ label, isSet, value, onChange, hint, generate, clearable }: SecretFieldProps) {
  const [replacing, setReplacing] = useState(false);
  // A generated value is shown, so it can be copied to whatever must share it, until it is edited.
  const [generated, setGenerated] = useState<string>();
  const make = generate && (
    <Button
      label="Generate"
      icon={GenerateIcon}
      variant="ghost"
      size="sm"
      aria-label={`Generate ${label}`}
      onClick={() => {
        const v = generate();
        setGenerated(v);
        setReplacing(true);
        onChange(v);
      }}
    />
  );
  const shown = generated !== undefined && value === generated;
  if (isSet && value === '')
    return (
      <div className="sc-cfg-secret">
        <span className="sc-cfg-secret__label">{label}</span>
        <span className="sc-cfg-secret__set">
          Cleared when you save
          <Button
            label="Undo"
            variant="ghost"
            size="sm"
            aria-label={`Undo clearing ${label}`}
            onClick={() => {
              onChange(undefined);
            }}
          />
        </span>
      </div>
    );
  if (isSet && !replacing && value === undefined)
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
            aria-label={`Replace ${label}`}
            onClick={() => {
              setReplacing(true);
            }}
          />
          {clearable && (
            <Button
              label="Clear"
              variant="ghost"
              size="sm"
              aria-label={`Clear ${label}`}
              onClick={() => {
                onChange('');
              }}
            />
          )}
          {make}
        </span>
        {hint && <span className="sc-cfg-hint">{hint}</span>}
      </div>
    );
  const field = (
    <TextField
      label={label}
      type={shown ? 'text' : 'password'}
      mono={shown}
      autoComplete="new-password"
      value={value ?? ''}
      onChange={(e) => {
        onChange(e.target.value === '' ? undefined : e.target.value);
      }}
      hint={
        shown
          ? 'Copy it now: it is not shown again once saved.'
          : (hint ?? 'Write-only: it is never shown again.')
      }
      optional={!isSet}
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
