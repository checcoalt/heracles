import { Link } from 'react-router-dom';
import type { ButtonVariant } from './Button';
import './Button.css';

export interface ButtonLinkProps {
  label: string;
  /** The page of the app it opens. */
  to: string;
  variant?: ButtonVariant;
}

/** A link with the look of a button, for a page that is the way forward: it opens in a new tab like any link. */
export function ButtonLink({ label, to, variant = 'secondary' }: ButtonLinkProps) {
  return (
    <Link className={`hs-btn hs-btn--${variant}`} to={to}>
      {label}
    </Link>
  );
}
