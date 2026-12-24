import { useCopied } from '../../hooks/useCopied';
import { CopyIcon, TickIcon } from '../../icons';
import '../Button/Button.css';
import './Identifier.css';

export interface IdentifierProps {
  /** A machine value: a name, an address, an image, a hash. */
  value: string;
  /**
   * For one-line slots only (table cells, cards): keeps the start and the last `keep` characters
   * and fades the middle. Elsewhere the value wraps.
   */
  truncate?: boolean;
  keep?: number;
  /** A copy button; leave it out where the value is read only in passing. */
  copy?: boolean;
}

/** A machine value in the code font, with an optional copy button that always copies it whole. */
export function Identifier({ value, truncate = false, keep = 10, copy = true }: IdentifierProps) {
  const [copied, copyText] = useCopied();

  const cut = truncate && value.length > keep;
  const tip =
    copied === 'yes'
      ? 'Copied'
      : copied === 'failed'
        ? 'Copying is blocked. Select the value and press Ctrl+C.'
        : `Copy ${value}`;
  return (
    <span className={cut ? 'hs-id hs-id--truncate' : 'hs-id'}>
      {cut ? (
        <>
          <span className="hs-visually-hidden">{value}</span>
          <span className="hs-id__value" aria-hidden data-tip={value}>
            <span className="hs-id__start">{value.slice(0, -keep)}</span>
            <span className="hs-id__end">{value.slice(-keep)}</span>
          </span>
        </>
      ) : (
        <span className="hs-id__value">{value}</span>
      )}
      {copy && (
        <button
          type="button"
          className={
            copied === 'yes'
              ? 'hs-btn hs-btn--ghost hs-btn--icon hs-btn--sm hs-id__copy is-copied'
              : 'hs-btn hs-btn--ghost hs-btn--icon hs-btn--sm hs-id__copy'
          }
          aria-label={`Copy ${value}`}
          data-tip={tip}
          onClick={() => {
            copyText(value);
          }}
        >
          {copied === 'yes' ? (
            <TickIcon className="hs-icon" aria-hidden />
          ) : (
            <CopyIcon className="hs-icon" aria-hidden />
          )}
        </button>
      )}
      {copy && (
        <span className="hs-visually-hidden" role="status">
          {copied === 'yes' ? 'Copied' : ''}
        </span>
      )}
    </span>
  );
}
