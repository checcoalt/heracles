import {
  CheckIcon,
  FailIcon,
  HelpIcon,
  PauseIcon,
  SpinnerIcon,
  StopIcon,
  WarningIcon,
  type IconComponent,
} from '../../icons';
import './StatusBadge.css';

/** The run states of the backend's sessions, plus degraded and unknown for other uses. */
export type Status =
  'starting' | 'running' | 'degraded' | 'pausing' | 'paused' | 'stopping' | 'stopped' | 'failed' | 'unknown';

const LOOK: Record<Status, { icon: IconComponent; word: string }> = {
  running: { icon: CheckIcon, word: 'Running' },
  degraded: { icon: WarningIcon, word: 'Degraded' },
  failed: { icon: FailIcon, word: 'Failed' },
  starting: { icon: SpinnerIcon, word: 'Starting' },
  pausing: { icon: SpinnerIcon, word: 'Pausing' },
  stopping: { icon: SpinnerIcon, word: 'Stopping' },
  stopped: { icon: StopIcon, word: 'Stopped' },
  paused: { icon: PauseIcon, word: 'Paused' },
  unknown: { icon: HelpIcon, word: 'Unknown' },
};

export interface StatusBadgeProps {
  status: Status;
  /** Without a fill, for card corners and table cells. */
  plain?: boolean;
  /**
   * Inside a narrow slot (a table column, a card corner) only the icon shows; the word stays the
   * accessible name and the tooltip.
   */
  collapsible?: boolean;
}

/** The state of a scenario or a node: always an icon and a word, never color alone. */
export function StatusBadge({ status, plain = false, collapsible = false }: StatusBadgeProps) {
  const { icon: Icon, word } = LOOK[status];
  const badge = (
    <span
      className={`hs-status hs-status--${status}${plain ? ' hs-status--plain' : ''}`}
      data-tip={collapsible ? word : undefined}
      data-tip-when={collapsible ? 'collapsed' : undefined}
    >
      <Icon
        className={['starting', 'pausing', 'stopping'].includes(status) ? 'hs-icon hs-spinner' : 'hs-icon'}
        aria-hidden
      />
      <span className="hs-status__label">{word}</span>
    </span>
  );
  return collapsible ? <div className="hs-status-slot">{badge}</div> : badge;
}
