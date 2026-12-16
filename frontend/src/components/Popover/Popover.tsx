import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { useAnchoredLayer } from '../../hooks/useAnchoredLayer';
import { CloseIcon, type IconComponent } from '../../icons';
import { Button, type ButtonVariant } from '../Button';
import '../Menu/Menu.css';
import './Popover.css';

export interface PopoverProps {
  /** The trigger's label; with iconOnly it is the accessible name and tooltip. */
  label: string;
  icon?: IconComponent;
  iconOnly?: boolean;
  variant?: ButtonVariant;
  size?: 'sm' | 'md';
  /** The heading of the popover, and its accessible name. */
  title: string;
  children: ReactNode;
  /** Actions at the bottom, such as Copy or Open settings. */
  footer?: ReactNode;
}

/**
 * Non-modal details next to their trigger: the page stays usable. Opening moves focus to the
 * title; Esc, a click outside, the close button or scrolling the page closes it, and Esc and the
 * close button return focus to the trigger.
 */
export function Popover({
  label,
  icon,
  iconOnly = false,
  variant = 'secondary',
  size = 'md',
  title,
  children,
  footer,
}: PopoverProps) {
  const [open, setOpen] = useState(false);
  const anchorRef = useRef<HTMLSpanElement>(null);
  const layerRef = useRef<HTMLDivElement>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const id = useId();
  const close = useCallback(() => {
    setOpen(false);
  }, []);
  useAnchoredLayer(open, anchorRef, layerRef, close);
  useEffect(() => {
    if (open) titleRef.current?.focus();
  }, [open]);

  return (
    <span className="hs-menu-anchor" ref={anchorRef}>
      <Button
        label={label}
        {...(icon && { icon })}
        iconOnly={iconOnly}
        variant={variant}
        size={size}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => {
          setOpen((v) => !v);
        }}
      />
      <div
        ref={layerRef}
        id={id}
        className="hs-popover"
        role="dialog"
        aria-labelledby={`${id}-title`}
        popover="manual"
      >
        <div className="hs-popover__header">
          <h3 className="hs-popover__title" id={`${id}-title`} ref={titleRef} tabIndex={-1}>
            {title}
          </h3>
          <Button
            label="Close"
            variant="ghost"
            size="sm"
            iconOnly
            icon={CloseIcon}
            onClick={() => {
              close();
              anchorRef.current?.querySelector('button')?.focus();
            }}
          />
        </div>
        <div className="hs-popover__body">{children}</div>
        {footer && <div className="hs-popover__footer">{footer}</div>}
      </div>
    </span>
  );
}

export interface FactsProps {
  /** Label and value pairs; values are nodes, so identifiers can use the code font. */
  rows: readonly (readonly [string, ReactNode])[];
}

/** Label and value rows, inside a popover or a panel. */
export function Facts({ rows }: FactsProps) {
  return (
    <dl className="hs-facts">
      {rows.map(([k, v]) => (
        <div key={k} className="hs-facts__row">
          <dt>{k}</dt>
          <dd>{v}</dd>
        </div>
      ))}
    </dl>
  );
}
