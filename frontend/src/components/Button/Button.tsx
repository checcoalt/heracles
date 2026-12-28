import { useId, type ButtonHTMLAttributes, type MouseEvent } from 'react';
import { InfoIcon, SpinnerIcon, type IconComponent } from '../../icons';
import './Button.css';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger';

/** The props that set a button's look, shared with the link that looks like one. */
export interface ButtonLook {
  /** The visible label, and the accessible name when only the icon shows. */
  label: string;
  variant?: ButtonVariant | undefined;
  size?: 'sm' | 'md' | 'lg' | undefined;
  /** Shows only the icon; the label becomes the accessible name and the tooltip. */
  iconOnly?: boolean | undefined;
  /** In a narrow size container the label hides and the icon stays; needs an icon. */
  collapsible?: boolean | undefined;
  className?: string | undefined;
}

export interface ButtonProps
  extends ButtonLook, Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children' | 'disabled' | 'className'> {
  icon?: IconComponent;
  /** The action is running: a spinner shows and further clicks are ignored. */
  busy?: boolean;
  /**
   * Why the action is not available now. The button stays focusable (aria-disabled), ignores
   * clicks, and the reason shows under it as its description.
   */
  disabledReason?: string | undefined;
  /** The reason on the button's line, before it, for a row of actions. */
  reasonBeside?: boolean;
}

/** The classes and the tooltip of a look. */
export function lookAttributes({
  label,
  variant = 'secondary',
  size = 'md',
  iconOnly = false,
  collapsible = false,
  className,
}: ButtonLook) {
  return {
    className: [
      'hs-btn',
      `hs-btn--${variant}`,
      size !== 'md' && `hs-btn--${size}`,
      iconOnly && 'hs-btn--icon',
      collapsible && 'hs-btn--collapsible',
      className,
    ]
      .filter(Boolean)
      .join(' '),
    // The tooltip names a button whose label is hidden; a reason is visible text, not a tooltip.
    'data-tip': iconOnly || collapsible ? label : undefined,
    'data-tip-when': collapsible && !iconOnly ? 'collapsed' : undefined,
  };
}

/** An action. One primary button per view; destructive actions use the danger variant. */
export function Button({
  label,
  variant,
  size,
  icon: Icon,
  iconOnly,
  collapsible,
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

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    if (unavailable || busy || rest['aria-disabled']) {
      event.preventDefault();
      return;
    }
    onClick?.(event);
  };

  const button = (
    <button
      {...lookAttributes({ label, variant, size, iconOnly, collapsible, className })}
      {...rest}
      {...(unavailable && { 'aria-disabled': true, 'aria-describedby': reasonId })}
      type={type}
      onClick={handleClick}
      aria-busy={busy ? true : undefined}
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
