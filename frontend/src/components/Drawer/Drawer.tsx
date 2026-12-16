import { useId, type ReactNode } from 'react';
import { CloseIcon, type IconComponent } from '../../icons';
import { Button } from '../Button';
import { Dialog, type DialogProps } from '../Dialog';
import '../Dialog/Dialog.css';
import './Drawer.css';

export type DrawerProps = Omit<DialogProps, 'variant' | 'size'>;

/**
 * Details or a short edit of one item, sliding in from the end edge over the page. Opens on its
 * title; Esc, the close button and a click on the page close it, with the same guard as Dialog.
 */
export function Drawer(props: DrawerProps) {
  return <Dialog {...props} variant="drawer" />;
}

export interface PaneProps {
  title: string;
  /** The same icon as the button that opens the pane, before the title. */
  icon?: IconComponent;
  meta?: ReactNode;
  /** Shows a close button. */
  onClose?: () => void;
  footer?: ReactNode;
  /** The page edge it stands against: end (the default) or start, such as a tool library. */
  side?: 'start' | 'end';
  /** narrow fits a list of short names, such as a library; normal fits details and forms. */
  size?: 'normal' | 'narrow';
  children: ReactNode;
}

/** The same content as a Drawer, beside the page instead of over it, for wide windows. */
export function Pane({
  title,
  icon: Icon,
  meta,
  onClose,
  footer,
  side = 'end',
  size = 'normal',
  children,
}: PaneProps) {
  const titleId = useId();
  const classes = ['hs-pane', side === 'start' && 'hs-pane--start', size === 'narrow' && 'hs-pane--narrow']
    .filter(Boolean)
    .join(' ');
  return (
    <aside className={classes} aria-labelledby={titleId}>
      <div className="hs-dialog__header">
        {Icon && <Icon className="hs-icon hs-pane__icon" aria-hidden />}
        <h2 className="hs-dialog__title" id={titleId}>
          {title}
        </h2>
        {onClose && (
          <Button label="Close" variant="ghost" size="sm" iconOnly icon={CloseIcon} onClick={onClose} />
        )}
      </div>
      {meta && <div className="hs-drawer__meta">{meta}</div>}
      <div className="hs-dialog__body">{children}</div>
      {footer && <div className="hs-dialog__footer">{footer}</div>}
    </aside>
  );
}
