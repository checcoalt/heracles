import { count } from '../../../format/plural';
import { useEffect, useRef } from 'react';
import { Banner, Button, EmptyState } from '../../../components';
import { AlertIcon, BuildIcon, CheckIcon, DeployIcon, SettingsIcon } from '../../../icons';
import type { Problem, ProblemCheck } from '../types';
import { checkedNote, problemAction, type ProblemAction } from './problems';
import './ProblemsPanel.css';

export interface ProblemsPanelProps {
  check: ProblemCheck;
  /** Deploy was refused because of these problems: the list says so and takes focus. */
  deployRefused?: boolean;
  /** A row was chosen: select and center its node or bus. */
  onSelect: (p: Problem) => void;
  /** A row's action: build the images, or configure the target at its section. */
  onAction: (action: ProblemAction) => void;
  /** With no problems left: deploy from the panel. */
  onDeploy: () => void;
}

/**
 * The problems that block the deploy, one row each: the problem, which names its target, the
 * remedy and one action. With none left it says the scenario is ready and offers Deploy.
 */
export function ProblemsPanel({
  check,
  deployRefused = false,
  onSelect,
  onAction,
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
        {problems.map((p, i) => {
          const action = problemAction(p);
          const text = (
            <>
              <span className="sc-problems__msg">{p.problem}</span>
              <span className="sc-problems__fix">{p.remedy}</span>
            </>
          );
          return (
            <li
              key={`${p.code}.${p.target.kind}.${p.target.name}.${String(i)}`}
              ref={i === 0 ? first : undefined}
              tabIndex={-1}
              className="sc-problems__row"
            >
              <AlertIcon className="hs-icon sc-problems__icon" aria-hidden />
              {/* A target on the canvas: the text selects and centers it */}
              {action?.kind === 'configure' ? (
                <button
                  type="button"
                  className="sc-problems__body"
                  onClick={() => {
                    onSelect(p);
                  }}
                >
                  {text}
                </button>
              ) : (
                <div className="sc-problems__body">{text}</div>
              )}
              {action && (
                <Button
                  label={action.label}
                  icon={action.kind === 'build' ? BuildIcon : SettingsIcon}
                  size="sm"
                  className="sc-problems__action"
                  aria-label={action.kind === 'build' ? 'Build images' : `Configure ${action.name}`}
                  onClick={() => {
                    onAction(action);
                  }}
                />
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
