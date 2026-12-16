import { CheckIcon, CircleIcon, FailIcon, SpinnerIcon, StopIcon, type IconComponent } from '../../../icons';
import type { DeployStep, StepState } from './types';

const ICON: Record<StepState, IconComponent> = {
  done: CheckIcon,
  running: SpinnerIcon,
  waiting: CircleIcon,
  failed: FailIcon,
  stopped: StopIcon,
};

/** The state in words: "Starting", "Waiting", "Not started", "Stopped"; the cause when it failed. */
function stateText(step: DeployStep): string {
  switch (step.state) {
    case 'done':
      return 'Done';
    case 'running':
      return step.node ? 'Starting' : 'Creating';
    case 'waiting':
      return step.notStarted ? 'Not started' : 'Waiting';
    case 'failed':
      return step.cause ? `Failed: ${step.cause}` : 'Failed';
    case 'stopped':
      return 'Stopped';
  }
}

export interface StepsColumnProps {
  /** Its width in px, set by its resize handle. */
  width?: number;
  /** The column's id, which the resize handle controls. */
  id?: string;
  steps: readonly DeployStep[];
  /** The chosen step's id, or "" for none. */
  chosen: string;
  onChoose: (id: string) => void;
}

/**
 * The narrow column beside the Deploy log: the networks, then one row per node with its state and
 * time. Choosing a row filters the log to its lines; choosing it again clears the filter.
 */
export function StepsColumn({ steps, chosen, onChoose, width, id }: StepsColumnProps) {
  return (
    <nav
      className="sc-term-steps"
      aria-label="Deploy steps"
      {...(id && { id })}
      {...(width !== undefined && { style: { width: `${String(width)}px` } })}
    >
      <ul className="sc-term-steps__list">
        {steps.map((s) => {
          const Icon = ICON[s.state];
          const text = stateText(s);
          return (
            <li key={s.id}>
              <button
                type="button"
                className={`sc-term-step sc-term-step--${s.state}`}
                aria-pressed={chosen === s.id}
                onClick={() => {
                  onChoose(chosen === s.id ? '' : s.id);
                }}
              >
                <Icon className={s.state === 'running' ? 'hs-icon hs-spinner' : 'hs-icon'} aria-hidden />
                <span className="sc-term-step__name">{s.id}</span>
                {s.took && <span className="sc-term-step__time">{s.took}</span>}
                {/* Done and its time say enough; the other states need their word */}
                {s.state === 'done' ? (
                  <span className="hs-visually-hidden">, done</span>
                ) : (
                  <span className="sc-term-step__state">{text}</span>
                )}
              </button>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}
