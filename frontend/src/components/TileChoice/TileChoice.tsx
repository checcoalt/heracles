import { useId, type ReactNode } from 'react';
import { CheckIcon } from '../../icons';
import './TileChoice.css';

export interface Tile {
  value: string;
  label: string;
  /** A second line under the label. */
  description?: string;
  /** A small picture of the choice, such as a theme preview; decorative, the label names it. */
  preview: ReactNode;
}

export interface TileChoiceProps {
  /** Names the group. */
  label: string;
  /** Hides the group's name from view when the context shows it already. */
  hideLabel?: boolean;
  tiles: readonly Tile[];
  value: string;
  onChange: (value: string) => void;
  hint?: string;
}

/**
 * One choice of a few, each shown as a tile with a picture and its name: a radio group, so one
 * Tab stop and the arrow keys move the choice.
 */
export function TileChoice({ label, hideLabel = false, tiles, value, onChange, hint }: TileChoiceProps) {
  const name = useId();
  const hintId = useId();
  return (
    <fieldset className="hs-tiles" aria-describedby={hint ? hintId : undefined}>
      <legend className={hideLabel ? 'hs-visually-hidden' : 'hs-tiles__legend'}>{label}</legend>
      <div className="hs-tiles__list">
        {tiles.map((t) => (
          <label key={t.value} className="hs-tile">
            <input
              type="radio"
              className="hs-tile__input"
              name={name}
              value={t.value}
              checked={t.value === value}
              onChange={() => {
                onChange(t.value);
              }}
            />
            <span className="hs-tile__preview" aria-hidden>
              {t.preview}
            </span>
            <span className="hs-tile__text">
              <span className="hs-tile__label">{t.label}</span>
              {t.description && <span className="hs-tile__desc">{t.description}</span>}
            </span>
            <CheckIcon className="hs-icon hs-tile__check" aria-hidden />
          </label>
        ))}
      </div>
      {hint && (
        <p className="hs-tiles__hint" id={hintId}>
          {hint}
        </p>
      )}
    </fieldset>
  );
}
