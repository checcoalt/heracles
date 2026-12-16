import type { ReactNode } from 'react';
import { InfoIcon, TipIcon, WarningIcon, AlertIcon, type IconComponent } from '../../icons';
import './Callout.css';

import type { CalloutKind } from './kind';

export type { CalloutKind };

const ICON: Record<CalloutKind, IconComponent> = {
  note: InfoIcon,
  tip: TipIcon,
  warning: WarningIcon,
  danger: AlertIcon,
};
const NAME: Record<CalloutKind, string> = { note: 'Note', tip: 'Tip', warning: 'Warning', danger: 'Danger' };

export interface CalloutProps {
  kind?: CalloutKind;
  /** A short heading; the kind's name ("Note", "Warning") when there is none. */
  title?: string;
  children: ReactNode;
}

/**
 * A boxed aside inside reading content: a note, a tip, a warning or a danger. It is part of the
 * text, not a status of the page: for that, use Banner.
 */
export function Callout({ kind = 'note', title, children }: CalloutProps) {
  const Icon = ICON[kind];
  return (
    <aside className={`hs-callout hs-callout--${kind}`} aria-label={title ?? NAME[kind]}>
      <Icon className="hs-icon" aria-hidden />
      <div className="hs-callout__body">
        <p className="hs-callout__title">{title ?? NAME[kind]}</p>
        {children}
      </div>
    </aside>
  );
}
