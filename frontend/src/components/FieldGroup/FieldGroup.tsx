import type { ReactNode } from 'react';
import './FieldGroup.css';

export interface FieldGroupProps {
  /** The fields, in reading order. */
  children: ReactNode;
  /**
   * Fields per row while the container has room; 1 lists them one per row. Narrow containers
   * stack them: 2 and 3 under 28rem, 4 drops to 2 under 52rem and to 1 under 28rem.
   */
  columns?: 1 | 2 | 3 | 4;
  /** A title for fields that answer one question together; the group becomes a fieldset. */
  legend?: ReactNode;
  /** A control that acts on the fields, such as a search button, level with their inputs. */
  action?: ReactNode;
}

/**
 * The one way to lay out form fields: one per row, or a few side by side that stack when the
 * container is narrow. Spacing comes from here, so every form keeps the same rhythm.
 */
export function FieldGroup({ children, columns = 1, legend, action }: FieldGroupProps) {
  const grid = (
    <div className={`hs-fieldgroup__grid hs-fieldgroup__grid--${String(columns)}`}>{children}</div>
  );
  const body = action ? (
    <div className="hs-fieldgroup__with-action">
      {grid}
      <div className="hs-fieldgroup__action">{action}</div>
    </div>
  ) : (
    grid
  );
  return legend ? (
    <fieldset className="hs-fieldgroup hs-fieldgroup--set">
      <legend className="hs-overline hs-fieldgroup__legend">{legend}</legend>
      {body}
    </fieldset>
  ) : (
    <div className="hs-fieldgroup">{body}</div>
  );
}
