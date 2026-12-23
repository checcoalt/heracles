import { useId, useState } from 'react';
import { Chip } from '../Chip';
import type { ComboOption } from '../Combobox';
import { useListbox } from '../Combobox/useListbox';
import { Field, messageId } from '../Field';
import './MultiCombobox.css';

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
  const [text, setText] = useState('');
  const labelOf = (id: string) => options.find((o) => o.id === id)?.label ?? id;
  const nouns = nounPlural ?? `${noun}s`;
  const plural = (n: number) => `${String(n)} ${n === 1 ? noun : nouns}`;

  /** Sets the choices, saying what happened to the option `id`. */
  const change = (id: string, next: string[]) => {
    const what = next.length > values.length ? 'added' : 'removed';
    list.say(`${labelOf(id)} ${what}, ${plural(next.length)} chosen.`);
    onChange(next);
  };
  const remove = (id: string) => {
    change(
      id,
      values.filter((v) => v !== id),
    );
    list.inputRef.current?.focus();
  };

  const list = useListbox({
    label,
    options,
    noun,
    nouns,
    text,
    isSelected: (id) => values.includes(id),
    multiple: true,
    onPick: ({ id }) => {
      if (values.includes(id)) remove(id);
      else {
        // After an addition the search starts over, ready for the next choice.
        setText('');
        change(id, [...values, id]);
      }
    },
    onText: setText,
    onShowAll: () => {
      setText('');
    },
  });

  const chosenId = `${controlId}-chosen`;
  const described = [hint ? messageId(controlId) : '', showChosen && values.length > 0 ? chosenId : '']
    .filter(Boolean)
    .join(' ');

  return (
    <div className="hs-combo hs-multi">
      <Field controlId={controlId} label={label} hint={hint}>
        {list.box({
          id: controlId,
          'aria-describedby': described || undefined,
          placeholder: values.length > 0 ? `${plural(values.length)} chosen` : placeholder,
          onKeyDown: (e) => {
            const last = values.at(-1);
            if (e.key !== 'Backspace' || text !== '' || last === undefined) return;
            e.preventDefault();
            remove(last);
          },
        })}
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
      {list.layer}
    </div>
  );
}
