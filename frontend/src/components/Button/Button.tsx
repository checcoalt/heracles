import { useId, type ButtonHTMLAttributes, type MouseEvent } from 'react';
import { InfoIcon, SpinnerIcon, type IconComponent } from '../../icons';
import './Button.css';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger';

export interface ButtonProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children' | 'disabled'> {
  /** The visible label, and the accessible name when only the icon shows. */
  label: string;
  variant?: ButtonVariant;
  size?: 'sm' | 'md' | 'lg';
  icon?: IconComponent;
  /** Shows only the icon; the label becomes the accessible name and the tooltip. */
  iconOnly?: boolean;
  /** In a narrow size container the label hides and the icon stays; needs an icon. */
  collapsible?: boolean;
  /** The action is running: a spinner shows and further clicks are ignored. */
  busy?: boolean;
  /**
   * Why the action is not available now. The button stays focusable (aria-disabled), ignores
   * clicks, and the reason shows under it as its description.
   */
  disabledReason?: string;
  /** The reason on the button's line, before it, for a row of actions. */
  reasonBeside?: boolean;
}

/** An action. One primary button per view; destructive actions use the danger variant. */
export function Button({
  label,
  variant = 'secondary',
  size = 'md',
  icon: Icon,
  iconOnly = false,
  collapsible = false,
  busy = false,
  disabledReason,
  reasonBeside = false,
  type = 'button',
  className,
  onClick,
  ...rest
}: ButtonProps) {
  const reasonId = useId();
  const unavailable = disabledReason !== undefined;
  const classes = [
    'hs-btn',
    `hs-btn--${variant}`,
    size !== 'md' && `hs-btn--${size}`,
    iconOnly && 'hs-btn--icon',
    collapsible && 'hs-btn--collapsible',
    className,
  ]
    .filter(Boolean)
    .join(' ');
  // The tooltip names a button whose label is hidden; the reason is visible text, not a tooltip.
  const tip = iconOnly || collapsible ? label : undefined;

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    if (unavailable || busy) {
      event.preventDefault();
      return;
    }
    onClick?.(event);
  };

  const button = (
    <button
      {...rest}
      type={type}
      className={classes}
      onClick={handleClick}
      aria-disabled={unavailable || rest['aria-disabled']}
      aria-busy={busy ? true : undefined}
      aria-describedby={unavailable ? reasonId : undefined}
      data-tip={tip}
      data-tip-when={collapsible && !iconOnly ? 'collapsed' : undefined}
    >
      {busy ? (
        <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
      ) : (
        Icon && <Icon className="hs-icon" aria-hidden />
      )}
      <span className={iconOnly ? 'hs-btn__label hs-visually-hidden' : 'hs-btn__label'}>{label}</span>
    </button>
  );
  if (!unavailable) return button;
  // Outside the button, so the reason describes it without joining its name.
  return (
    <div className={reasonBeside ? 'hs-btn-unavailable hs-btn-unavailable--beside' : 'hs-btn-unavailable'}>
      {button}
      <p className="hs-btn-reason" id={reasonId}>
        <InfoIcon className="hs-icon" aria-hidden />
        {disabledReason}
      </p>
    </div>
  );
}
