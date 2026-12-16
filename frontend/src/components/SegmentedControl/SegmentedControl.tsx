import { useId } from 'react';
import type { IconComponent } from '../../icons';
import './SegmentedControl.css';

export interface Segment {
  value: string;
  label: string;
  icon?: IconComponent;
  disabled?: boolean;
}

export interface SegmentedControlProps {
  /** Names the group; hidden from view when the context names it already. */
  label: string;
  hideLabel?: boolean;
  segments: readonly Segment[];
  value: string;
  /** Applies at once: a segmented control never waits for Save. */
  onChange: (value: string) => void;
  /** Why the disabled segments are unavailable, shown under the control. */
  hint?: string;
}

/**
 * Two to five exclusive options side by side, built on radios: one Tab stop, the arrows move the
 * choice. With icons, a narrow container keeps only the icons and the words move into the tooltip.
 */
export function SegmentedControl({
  label,
  hideLabel = false,
  segments,
  value,
  onChange,
  hint,
}: SegmentedControlProps) {
  const name = useId();
  const icons = segments.every((s) => s.icon);
  return (
    <fieldset
      className={icons ? 'hs-segmented hs-segmented--icons' : 'hs-segmented'}
      aria-describedby={hint ? `${name}-hint` : undefined}
    >
      <legend className={hideLabel ? 'hs-visually-hidden' : 'hs-field__label'}>{label}</legend>
      <div className="hs-segmented__track">
        {segments.map((s) => {
          const Icon = s.icon;
          return (
            <label key={s.value} className="hs-segment">
              <input
                type="radio"
                name={name}
                value={s.value}
                checked={s.value === value}
                disabled={s.disabled}
                onChange={() => {
                  onChange(s.value);
                }}
              />
              <span
                className="hs-segment__face"
                data-tip={Icon ? s.label : undefined}
                data-tip-when={Icon ? 'collapsed' : undefined}
              >
                {Icon && <Icon className="hs-icon" aria-hidden />}
                <span className="hs-segment__label">{s.label}</span>
              </span>
            </label>
          );
        })}
      </div>
      {hint && (
        <p className="hs-field__hint" id={`${name}-hint`}>
          {hint}
        </p>
      )}
    </fieldset>
  );
}
