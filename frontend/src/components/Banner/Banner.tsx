import type { ReactNode } from 'react';
import { AlertIcon, CheckIcon, CloseIcon, InfoIcon, WarningIcon, type IconComponent } from '../../icons';
import { Button } from '../Button';
import './Banner.css';

export type BannerTone = 'info' | 'success' | 'warning' | 'danger';

const ICON: Record<BannerTone, IconComponent> = {
  info: InfoIcon,
  success: CheckIcon,
  warning: WarningIcon,
  danger: AlertIcon,
};

export interface BannerProps {
  tone?: BannerTone;
  title: string;
  /** What it means and what to do. */
  children?: ReactNode;
  /** Buttons, such as Retry. */
  actions?: ReactNode;
  /**
   * Lets the user close it. Only for info and success: a warning or an error stays until its
   * cause is fixed.
   */
  onDismiss?: () => void;
  /** It appeared after the page loaded, so screen readers announce it (alert for warnings and errors). */
  live?: boolean;
}

/** A persistent message about a page or a region, at its top, in the flow. */
export function Banner({ tone = 'info', title, children, actions, onDismiss, live = false }: BannerProps) {
  const Icon = ICON[tone];
  const urgent = tone === 'warning' || tone === 'danger';
  const role = live ? (urgent ? 'alert' : 'status') : undefined;
  const dismissible = onDismiss && !urgent;
  return (
    <div className={tone === 'info' ? 'hs-banner' : `hs-banner hs-banner--${tone}`} role={role}>
      <Icon className="hs-icon" aria-hidden />
      <div className="hs-banner__content">
        <div className="hs-banner__text">
          <span className="hs-banner__title">{title}</span>
          {children && (
            <>
              {' '}
              {typeof children === 'string' ? (
                <span className="hs-banner__detail">{children}</span>
              ) : (
                children
              )}
            </>
          )}
        </div>
        {actions && <div className="hs-banner__actions">{actions}</div>}
      </div>
      {dismissible ? (
        <Button
          className="hs-banner__close"
          label="Dismiss"
          variant="ghost"
          size="sm"
          iconOnly
          icon={CloseIcon}
          onClick={onDismiss}
        />
      ) : (
        <span />
      )}
    </div>
  );
}
