import { useState, type ReactNode } from 'react';
import { MaximizeIcon } from '../../icons';
import { Dialog } from '../Dialog';
import './Figure.css';

export interface FigureProps {
  /** What the figure shows, in words: the name of the expand button and of the enlarged view. */
  label: string;
  /** A visible caption under the figure. */
  caption?: ReactNode;
  /** The drawing; rendered again, larger, in the enlarged view. */
  children: ReactNode;
  /** Offers the enlarged view; on by default. */
  expandable?: boolean;
}

/**
 * A diagram or picture in reading content: as wide as the column, in a quiet frame. Its Expand
 * button opens the same drawing nearly full window over the page; Esc or Close returns to the text.
 */
export function Figure({ label, caption, children, expandable = true }: FigureProps) {
  const [open, setOpen] = useState(false);
  return (
    <figure className="hs-figure">
      {expandable ? (
        // The drawing stays readable content; the corner button is the control. A click anywhere
        // on the drawing enlarges it too, as a shortcut for the pointer.
        <div
          className="hs-figure__frame hs-figure__frame--button"
          onClick={() => {
            setOpen(true);
          }}
        >
          <span className="hs-figure__drawing">{children}</span>
          <button
            type="button"
            className="hs-figure__expand"
            aria-label={`Expand: ${label}`}
            aria-haspopup="dialog"
            data-tip="Expand"
            onClick={(e) => {
              e.stopPropagation();
              setOpen(true);
            }}
          >
            <MaximizeIcon className="hs-icon" aria-hidden />
          </button>
        </div>
      ) : (
        <div className="hs-figure__frame">
          <span className="hs-figure__drawing">{children}</span>
        </div>
      )}
      {caption && <figcaption className="hs-figure__caption">{caption}</figcaption>}
      {open && (
        <Dialog
          open
          size="full"
          title={label}
          footer={null}
          onClose={() => {
            setOpen(false);
          }}
        >
          <div className="hs-figure__zoom">{children}</div>
        </Dialog>
      )}
    </figure>
  );
}
