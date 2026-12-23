import { CloseIcon } from '../../icons';
import './Chip.css';

export interface ChipProps {
  label: string;
  /** What the chip is, read before the label: "Contains" gives "Contains: OpenPLC". */
  kind?: string;
  /** Shows a remove button; its accessible name is "Remove" and the chip's text. */
  onRemove?: () => void;
  /** The label in the code font, for identifiers such as NET_RAW. */
  mono?: boolean;
}

/** A short value shown as a token: an active filter, a chosen option, a tag. */
export function Chip({ label, kind, onRemove, mono = false }: ChipProps) {
  const text = kind ? `${kind}: ${label}` : label;
  return (
    <span className={onRemove ? 'hs-chip hs-chip--removable' : 'hs-chip'}>
      <span className={mono ? 'hs-chip__label hs-chip__label--mono' : 'hs-chip__label'}>
        {kind && <span className="hs-chip__kind">{kind}: </span>}
        {label}
      </span>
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
