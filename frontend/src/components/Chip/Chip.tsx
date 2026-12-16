import { useId } from 'react';
import type { IconComponent } from '../../icons';
import { CloseIcon, TickIcon } from '../../icons';
import './Chip.css';

export interface ChipProps {
  label: string;
  /** What the chip is, read before the label: "Contains" gives "Contains: OpenPLC". */
  kind?: string;
  icon?: IconComponent;
  /** Shows a remove button; its accessible name is "Remove" and the chip's text. */
  onRemove?: () => void;
  /**
   * Makes the chip a toggle button (aria-pressed) for one option of a set: a capability, a flag.
   * It is called with the next state.
   */
  onToggle?: (pressed: boolean) => void;
  /** The toggle's state; shown by a tick as well as by color. */
  pressed?: boolean;
  /** What the option does: the tooltip, and the button's description for assistive technology. */
  description?: string;
  /** The label in the code font, for identifiers such as NET_RAW. */
  mono?: boolean;
}

/**
 * A short value shown as a token: an active filter, a chosen option, a tag. With `onToggle` it is
 * a toggle button for one option of a set.
 */
export function Chip({
  label,
  kind,
  icon: Icon,
  onRemove,
  onToggle,
  pressed = false,
  description,
  mono = false,
}: ChipProps) {
  const descId = useId();
  const text = kind ? `${kind}: ${label}` : label;
  const labelSpan = (
    <span className={mono ? 'hs-chip__label hs-chip__label--mono' : 'hs-chip__label'}>
      {kind && <span className="hs-chip__kind">{kind}: </span>}
      {label}
    </span>
  );
  if (onToggle) {
    // The description sits beside the button, so it is not read as part of its name.
    return (
      <>
        <button
          type="button"
          className="hs-chip hs-chip--toggle"
          aria-pressed={pressed}
          aria-describedby={description ? descId : undefined}
          data-tip={description}
          onClick={() => {
            onToggle(!pressed);
          }}
        >
          {pressed ? (
            <TickIcon className="hs-icon" aria-hidden />
          ) : (
            Icon && <Icon className="hs-icon" aria-hidden />
          )}
          {labelSpan}
        </button>
        {description && (
          <span id={descId} className="hs-visually-hidden">
            {description}
          </span>
        )}
      </>
    );
  }
  return (
    <span className={onRemove ? 'hs-chip hs-chip--removable' : 'hs-chip'}>
      {Icon && <Icon className="hs-icon" aria-hidden />}
      {labelSpan}
      {onRemove && (
        <button
          type="button"
          className="hs-chip__remove"
          aria-label={`Remove ${text}`}
          data-tip="Remove"
          onClick={onRemove}
        >
          <CloseIcon className="hs-icon" aria-hidden />
        </button>
      )}
    </span>
  );
}
