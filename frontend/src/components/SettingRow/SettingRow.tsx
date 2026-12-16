import type { ReactNode } from 'react';
import { Identifier } from '../Identifier';
import './SettingRow.css';

export interface SettingRowProps {
  /** The setting in words; the control repeats it as its own label for screen readers. */
  label: string;
  /** What it does and when to change it. */
  description?: string | undefined;
  /** The setting's key in its file, such as deployment.stop_timeout, shown copyable. */
  settingKey?: string | undefined;
  /** Short properties after the key: Unsaved, After restart, This browser (Tag elements). */
  tags?: ReactNode;
  /** One form control (TextField, Select, Switch, ...); its visible label is hidden here. */
  control: ReactNode;
  /** Under the control: "Saved: 5s" and Reset, or "Running now: 120s". */
  footnote?: ReactNode;
  /** The value differs from the saved one: the row gets an accent edge. */
  draft?: boolean;
  /** Puts the control under the words, full width: for a wide control such as a TileChoice. */
  stacked?: boolean;
}

/** One setting: its words and key on the left, its control on the right; stacked when narrow. */
export function SettingRow({
  label,
  description,
  settingKey,
  tags,
  control,
  footnote,
  draft = false,
  stacked = false,
}: SettingRowProps) {
  const cls = ['hs-setting', stacked && 'hs-setting--stacked', draft && 'is-draft'].filter(Boolean).join(' ');
  return (
    <div className={cls}>
      <div className="hs-setting__grid">
        <div className="hs-setting__text">
          <span className="hs-setting__label">{label}</span>
          {description && <p className="hs-setting__desc">{description}</p>}
          {(settingKey ?? tags) && (
            <div className="hs-setting__meta">
              {settingKey && <Identifier value={settingKey} copy />}
              {tags}
            </div>
          )}
        </div>
        <div className="hs-setting__control">
          {control}
          {footnote && <div className="hs-setting__footnote">{footnote}</div>}
        </div>
      </div>
    </div>
  );
}
