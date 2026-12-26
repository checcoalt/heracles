import { useEffect, useRef, type RefObject } from 'react';
import { Banner, Button, EmptyState } from '../../../components';
import { AlertIcon, CheckIcon, DeployIcon, SettingsIcon, WarningIcon } from '../../../icons';
import type { Problem, ProblemCheck } from '../types';
import { bySeverity, checkedNote, errorsNote, warningsNote } from './problems';
import './ProblemsPanel.css';

export interface ProblemsPanelProps {
  check: ProblemCheck;
  /** Deploy was refused because of these problems: the list says so and takes focus. */
  deployRefused?: boolean;
  /** A row was chosen: select and center its node or bus. */
  onSelect: (p: Problem) => void;
  /** A row's action: configure the target at the section where the problem is fixed. */
  onConfigure: (p: Problem) => void;
  /** With no problem that blocks it: deploy from the panel. */
  onDeploy: () => void;
}

/**
 * The problems of the scenario, one row each: the problem, which names its target, the remedy and
 * Configure. Those that block the deploy come first, the warnings under their own line. With none
 * that blocks it says the scenario is ready and offers Deploy.
 */
export function ProblemsPanel({
  check,
  deployRefused = false,
  onSelect,
  onConfigure,
  onDeploy,
}: ProblemsPanelProps) {
  const first = useRef<HTMLUListElement>(null);
  const { errors, warnings } = bySeverity(check.problems);
  // A refused deploy moves focus to the first problem.
  useEffect(() => {
    if (deployRefused) first.current?.querySelector('li')?.focus();
  }, [deployRefused]);

  const list = (label: string, problems: readonly Problem[], ref?: RefObject<HTMLUListElement | null>) => (
    <ul className="sc-problems__list" aria-label={label} ref={ref}>
      {problems.map((p, i) => (
        <ProblemRow
          key={`${p.code}.${p.target.kind}.${p.target.name}.${String(i)}`}
          problem={p}
          onSelect={onSelect}
          onConfigure={onConfigure}
        />
      ))}
    </ul>
  );
  return (
    <div className="sc-problems">
      {errors.length === 0 ? (
        <EmptyState
          icon={CheckIcon}
          title="No problems"
          compact
          actions={<Button label="Deploy scenario" variant="primary" icon={DeployIcon} onClick={onDeploy} />}
        >
          The scenario is ready to deploy.
        </EmptyState>
      ) : (
        <>
          {deployRefused && (
            <Banner tone="danger" title="Fix these to deploy.">
              Then press Deploy again.
            </Banner>
          )}
          <p className="sc-problems__note">
            {errorsNote(errors.length)}. {checkedNote(check.checkedAt)}
          </p>
          {list('Problems', errors, first)}
        </>
      )}
      {warnings.length > 0 && (
        <>
          <p className="sc-problems__note">{warningsNote(warnings.length)}.</p>
          {list('Warnings', warnings)}
        </>
      )}
    </div>
  );
}

/** One problem: its text selects and centers the target on the canvas, Configure opens where it is fixed. */
function ProblemRow({
  problem: p,
  onSelect,
  onConfigure,
}: { problem: Problem } & Pick<ProblemsPanelProps, 'onSelect' | 'onConfigure'>) {
  const Icon = p.severity === 'warning' ? WarningIcon : AlertIcon;
  return (
    <li tabIndex={-1} className="sc-problems__row">
      <Icon className={`hs-icon sc-problems__icon sc-problems__icon--${p.severity}`} aria-hidden />
      <button
        type="button"
        className="sc-problems__body"
        onClick={() => {
          onSelect(p);
        }}
      >
        <span className="sc-problems__msg">{p.problem}</span>
        <span className="sc-problems__fix">{p.remedy}</span>
      </button>
      <Button
        label="Configure"
        icon={SettingsIcon}
        size="sm"
        className="sc-problems__action"
        aria-label={`Configure ${p.target.name}`}
        onClick={() => {
          onConfigure(p);
        }}
      />
    </li>
  );
}
