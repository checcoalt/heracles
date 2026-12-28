import { useId, useState } from 'react';
import { Field, messageId, useRegisterValidator } from '../Field';
import { useListbox, type ComboOption } from './useListbox';

export interface ComboboxProps {
  label: string;
  options: readonly ComboOption[];
  /** The chosen option's id. */
  value: string | null;
  onChange: (id: string | null) => void;
  /** What one option is, for messages: "node". */
  noun: string;
  hint?: string;
  error?: string | undefined;
}

/**
 * A text field that filters a list and takes one of its options, picked or typed whole. Leaving it
 * with any other text says so.
 */
export function Combobox({ label, options, value, onChange, noun, hint, error }: ComboboxProps) {
  const controlId = useId();
  const chosen = options.find((o) => o.id === value);
  const [text, setText] = useState(chosen?.label ?? '');
  const [shownValue, setShownValue] = useState(value);
  const [all, setAll] = useState(false);
  const [own, setOwn] = useState<string>();

  if (value !== shownValue) {
    setShownValue(value);
    setOwn(undefined);
    setText(chosen?.label ?? '');
  }

  const choose = (o: ComboOption) => {
    setText(o.label);
    setShownValue(o.id);
    setOwn(undefined);
    list.say('');
    list.close();
    onChange(o.id);
  };

  const list = useListbox({
    label,
    options,
    noun,
    nouns: `${noun}s`,
    text,
    all,
    isSelected: (id) => id === value,
    onPick: choose,
    onText: (t) => {
      setText(t);
      setAll(false);
    },
    onShowAll: () => {
      setAll(true);
    },
  });

  /** Takes the option the text names, or says why there is none; whether there is one. */
  const validate = (): boolean => {
    const t = text.trim();
    const match = options.find(
      (o) => o.label.toLowerCase() === t.toLowerCase() && o.disabledReason === undefined,
    );
    if (!match) {
      if (t === '' && value !== null) {
        setShownValue(null);
        onChange(null);
      }
      setOwn(t === '' ? `Choose a ${noun}.` : `No ${noun} named "${t}". Choose one from the list.`);
      return false;
    }
    if (match.id !== value) choose(match);
    setOwn(undefined);
    return true;
  };
  useRegisterValidator(controlId, validate);

  const err = own ?? error;
  return (
    <div className="hs-combo">
      <Field controlId={controlId} label={label} hint={hint} error={err}>
        {list.box(
          {
            id: controlId,
            'aria-describedby': (err ?? hint) ? messageId(controlId) : undefined,
            onBlur: () => {
              // A field that never had a value was only passed over: submit checks it.
              if (text !== '' || value !== null || err !== undefined) validate();
            },
          },
          err !== undefined,
        )}
      </Field>
      {list.layer}
    </div>
  );
}
