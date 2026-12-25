import { count } from '../../../format/plural';
import { useEffect, useRef } from 'react';
import { Banner, Button, EmptyState } from '../../../components';
import { AlertIcon, CheckIcon, DeployIcon, SettingsIcon } from '../../../icons';
import type { Problem, ProblemCheck } from '../types';
import { checkedNote } from './problems';
import './ProblemsPanel.css';

export interface ProblemsPanelProps {
  check: ProblemCheck;
  /** Deploy was refused because of these problems: the list says so and takes focus. */
  deployRefused?: boolean;
  /** A row was chosen: select and center its node or bus. */
  onSelect: (p: Problem) => void;
  /** A row's action: configure the target at the section where the problem is fixed. */
  onConfigure: (p: Problem) => void;
  /** With no problems left: deploy from the panel. */
  onDeploy: () => void;
}

/**
 * The problems that block the deploy, one row each: the problem, which names its target, the
 * remedy and Configure. With none left it says the scenario is ready and offers Deploy.
 */
export function ProblemsPanel({
  check,
  deployRefused = false,
  onSelect,
  onConfigure,
  onDeploy,
}: ProblemsPanelProps) {
  const first = useRef<HTMLLIElement>(null);
  const { problems } = check;
  // A refused deploy moves focus to the first problem.
  useEffect(() => {
    if (deployRefused) first.current?.focus();
  }, [deployRefused]);

  if (problems.length === 0) {
    return (
      <EmptyState
        icon={CheckIcon}
        title="No problems"
        compact
        actions={<Button label="Deploy scenario" variant="primary" icon={DeployIcon} onClick={onDeploy} />}
      >
        The scenario is ready to deploy.
      </EmptyState>
    );
  }
  return (
    <div className="sc-problems">
      {deployRefused && (
        <Banner tone="danger" title="Fix these to deploy.">
          Then press Deploy again.
        </Banner>
      )}
      <p className="sc-problems__note">
        {count(problems.length, 'problem')} {problems.length === 1 ? 'blocks' : 'block'} the deploy.{' '}
        {checkedNote(check.checkedAt)}
      </p>
      <ul className="sc-problems__list">
        {problems.map((p, i) => (
          <li
            key={`${p.code}.${p.target.kind}.${p.target.name}.${String(i)}`}
            ref={i === 0 ? first : undefined}
            tabIndex={-1}
            className="sc-problems__row"
          >
            <AlertIcon className="hs-icon sc-problems__icon" aria-hidden />
            {/* The text selects and centers the target on the canvas */}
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
        ))}
      </ul>
    </div>
  );
}
