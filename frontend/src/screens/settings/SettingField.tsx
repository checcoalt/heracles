import type { ReactNode } from 'react';
import { Button, Checkbox, EntryList, Select, SettingRow, Tag, TextField } from '../../components';
import { ClockIcon, UndoIcon } from '../../icons';
import { formatBytes } from '../../format/bytes';
import { rowId, useSettings } from './context';
import { sameValue, showValue, waitsForRestart } from './drafts';
import type { ConfigValue, SettingDef } from './types';

/** Tags and the line under the control that every kind of row shares. */
export function useRowState(key: string) {
  const { snapshot, drafts, reset } = useSettings();
  const draft = drafts.has(key);
  const restart = !draft && waitsForRestart(snapshot.saved, snapshot.running, key);
  const tags: ReactNode[] = [];
  if (draft) tags.push(<Tag key="unsaved" label="Unsaved" />);
  if (restart) tags.push(<Tag key="restart" label="After restart" tone="warning" icon={ClockIcon} />);
  const footnote = draft ? (
    <>
      <span>Saved: {showValue(snapshot.saved[key])}</span>
      <Button
        label="Reset to saved"
        variant="ghost"
        size="sm"
        icon={UndoIcon}
        onClick={() => {
          reset([key]);
        }}
      />
    </>
  ) : restart ? (
    <span>Running now: {showValue(snapshot.running[key])}</span>
  ) : undefined;
  return { draft, tags, footnote };
}

/** The control of one setting, by kind; the label is the row's, repeated for screen readers. */
function Control({ def, value }: { def: SettingDef; value: ConfigValue | undefined }) {
  const { set, touch, error } = useSettings();
  const err = error(def.key);
  const text = typeof value === 'string' ? value : '';
  const blur = () => {
    touch(def.key);
  };
  switch (def.kind) {
    case 'switch':
      return (
        <Checkbox
          label={def.label}
          checked={value === 'true'}
          onChange={(e) => {
            set(def.key, String(e.target.checked));
          }}
        />
      );
    case 'select':
      return (
        <Select
          label={def.label}
          value={text}
          error={err}
          options={(def.options ?? []).map((o) => ({ value: o, label: o }))}
          onChange={(e) => {
            set(def.key, e.target.value);
          }}
        />
      );
    case 'list':
      return (
        <EntryList
          label={def.label}
          noun="entry"
          mono
          optional
          values={Array.isArray(value) ? (value as string[]) : []}
          error={err}
          onChange={(v) => {
            set(def.key, v);
          }}
          onBlurEntry={blur}
        />
      );
    default: {
      const bytes = def.kind === 'bytes' && /^\d+$/.test(text) ? formatBytes(Number(text)) : undefined;
      return (
        <TextField
          label={def.label}
          value={text}
          mono
          {...(def.kind === 'number' || def.kind === 'bytes' ? { inputMode: 'numeric' as const } : {})}
          {...(def.kind === 'bytes' ? { suffix: 'bytes' } : {})}
          {...(bytes && bytes !== `${text} B` ? { hint: bytes } : {})}
          error={err}
          onChange={(e) => {
            set(def.key, e.target.value);
          }}
          onBlur={blur}
        />
      );
    }
  }
}

/** One backend setting as a row: words, key, control, tags and the saved or running value. */
export function SettingField({ def }: { def: SettingDef }) {
  const { value, snapshot } = useSettings();
  const { draft, tags, footnote } = useRowState(def.key);
  const v = value(def.key);
  return (
    <div id={rowId(def.key)} className="sc-settings__row">
      <SettingRow
        label={def.label}
        description={def.description}
        settingKey={def.key}
        draft={draft && !sameValue(v, snapshot.saved[def.key])}
        tags={tags.length > 0 ? tags : undefined}
        control={<Control def={def} value={v} />}
        footnote={footnote}
      />
    </div>
  );
}
