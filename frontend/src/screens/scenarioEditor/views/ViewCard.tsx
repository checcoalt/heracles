import { useId, type ReactNode } from 'react';
import { Button } from '../../../components';
import { CloseIcon } from '../../../icons';
import './Views.css';

export interface ViewCardProps {
  title: string;
  /** Where the card sits over the canvas. */
  corner: 'top-end' | 'bottom-end' | 'bottom-start';
  onClose: () => void;
  children: ReactNode;
}

/** The frame of a view overlay: a small card in a canvas corner with its title and a Close button. */
export function ViewCard({ title, corner, onClose, children }: ViewCardProps) {
  const titleId = useId();
  return (
    <section className={`sc-view sc-view--${corner}`} aria-labelledby={titleId}>
      <header className="sc-view__head">
        <h2 className="sc-view__title" id={titleId}>
          {title}
        </h2>
        <Button
          label={`Close ${title.toLowerCase()}`}
          icon={CloseIcon}
          iconOnly
          variant="ghost"
          size="sm"
          onClick={onClose}
        />
      </header>
      {children}
    </section>
  );
}
