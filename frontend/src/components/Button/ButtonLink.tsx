import { Link } from 'react-router-dom';
import type { IconComponent } from '../../icons';
import { lookAttributes, type ButtonLook } from './Button';
import './Button.css';

export interface ButtonLinkProps extends Omit<ButtonLook, 'iconOnly' | 'className'> {
  /** The page of the app it opens, or an https address outside it, which opens in a new tab. */
  to: string;
  icon?: IconComponent;
}

/** A link with the look of a button, for a page that is the way forward: it opens in a new tab like any link. */
export function ButtonLink({ to, icon: Icon, ...look }: ButtonLinkProps) {
  const outside = to.startsWith('https:');
  return (
    <Link {...lookAttributes(look)} to={to} {...(outside && { target: '_blank', rel: 'noopener' })}>
      {Icon && <Icon className="hs-icon" aria-hidden />}
      <span className="hs-btn__label">{look.label}</span>
      {outside && (
        <>
          {' '}
          <span className="hs-visually-hidden">(opens in a new tab)</span>
        </>
      )}
    </Link>
  );
}
