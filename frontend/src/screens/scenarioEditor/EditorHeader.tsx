import { Link } from 'react-router-dom';
import { Button, Menu, StatusBadge, Switch, Tag, type MenuEntry } from '../../components';
import {
  AlertIcon,
  BuildIcon,
  CheckIcon,
  CircleIcon,
  DeployIcon,
  LockIcon,
  LogIcon,
  NextIcon,
  OfflineIcon,
  PauseIcon,
  PlayIcon,
  RepositoryIcon,
  SpinnerIcon,
  StopIcon,
} from '../../icons';
import { isDeployed } from './editorRun';
import { clock } from './dialogs/canvasCounts';
import { problemsWord } from './problems/problems';
import type { EditorActions, ProblemCheck, RunState, SaveState, WidthClass } from './types';

export interface EditorHeaderProps {
  name: string;
  id: string;
  save: SaveState;
  /** The checked-out branch and its uncommitted changes; absent when the scenario has no repository. */
  branch?: { name: string; changes: number };
  run: RunState;
  /** The backend answers; without it Build and Deploy leave the header (the editor's Banner says why). */
  online: boolean;
  widthClass: WidthClass;
  actions: EditorActions;
  /** The More menu's entries, built by the editor. */
  more: readonly MenuEntry[];
  onOpenVersionControl: () => void;
  onOpenLog: () => void;
  /** The last check of the scenario; the count opens the Problems panel. */
  problems?: ProblemCheck;
  onOpenProblems?: () => void;
  /** Runs the check again after it could not run. */
  onRetryCheck?: () => void;
  /** A canvas recording in progress: its time and Stop. */
  capture?: { seconds: number; onStop: () => void };
}

const SAVE = {
  saved: { icon: CheckIcon, word: 'Saved', tone: '' },
  saving: { icon: SpinnerIcon, word: 'Saving', tone: '' },
  unsaved: { icon: AlertIcon, word: 'Not saved', tone: ' sc-ed-header__save--warning' },
} as const;

/** "2 changes", "1 change", "No changes". */
function changes(n: number): string {
  if (n === 0) return 'No changes';
  return `${String(n)} ${n === 1 ? 'change' : 'changes'}`;
}

/**
 * The editor's header: where the scenario sits, whether it is saved, its branch, its run phase and
 * the actions of that phase. One primary action at most: Deploy, Resume or Deploy again.
 */
export function EditorHeader({
  name,
  id,
  save,
  branch,
  run,
  online,
  widthClass,
  actions,
  more,
  onOpenVersionControl,
  onOpenLog,
  problems,
  onOpenProblems,
  onRetryCheck,
  capture,
}: EditorHeaderProps) {
  const count = problems?.problems.length ?? 0;
  const { phase } = run;
  const compact = widthClass === 'compact';
  // Medium and compact move the secondary actions into More; compact also shows icons alone.
  const medium = widthClass === 'medium' || compact;
  const wide = widthClass === 'large';
  const saved = SAVE[save];
  const SaveIcon = saved.icon;
  return (
    <header className="sc-ed-header">
      {/* Where the scenario sits; the name is the page heading */}
      <nav className="sc-ed-header__where" aria-label="Breadcrumb">
        {!medium && (
          <>
            <Link to="/scenarios" className="sc-ed-header__up">
              Scenarios
            </Link>
            <NextIcon className="hs-icon sc-ed-header__sep" aria-hidden />
          </>
        )}
        <h1 className="sc-ed-header__name">{name}</h1>
        {wide && <code className="sc-ed-header__id">{id}</code>}
      </nav>

      {/* Save state: the word stays on wide editors, the icon and its tooltip elsewhere */}
      <span
        className={`sc-ed-header__save${saved.tone}`}
        role="status"
        tabIndex={wide ? undefined : 0}
        data-tip={wide ? undefined : saved.word}
        aria-label={wide ? undefined : saved.word}
      >
        <SaveIcon className={save === 'saving' ? 'hs-icon hs-spinner' : 'hs-icon'} aria-hidden />
        {wide && saved.word}
      </span>

      {/* Problems that block the deploy: nothing when clean; the count opens the list */}
      {problems?.status === 'error' ? (
        <span className="sc-ed-header__check sc-ed-header__check--error" role="status">
          <OfflineIcon className="hs-icon" aria-hidden />
          Could not check problems
          {onRetryCheck && <Button label="Retry" variant="ghost" size="sm" onClick={onRetryCheck} />}
        </span>
      ) : (
        count > 0 && (
          <Button
            label={problemsWord(count)}
            variant="ghost"
            size="sm"
            icon={problems?.status === 'checking' ? SpinnerIcon : AlertIcon}
            className="sc-ed-header__problems"
            aria-label={`${problemsWord(count)} block the deploy${problems?.status === 'checking' ? ', checking again' : ''}, show them`}
            onClick={onOpenProblems}
          />
        )
      )}

      {/* A canvas recording: the time and Stop; Esc does not stop it */}
      {capture && (
        <span className="sc-ed-header__capture" role="status">
          <CircleIcon className="hs-icon" aria-hidden />
          Recording canvas {clock(capture.seconds)}
          <Button label="Stop" icon={StopIcon} size="sm" onClick={capture.onStop} />
        </span>
      )}

      {/* The branch opens Version control */}
      {branch && (
        <Button
          label={wide ? `${branch.name}, ${changes(branch.changes)}` : branch.name}
          variant="ghost"
          size="sm"
          icon={RepositoryIcon}
          iconOnly={compact}
          className="sc-ed-header__branch"
          aria-label={`Version control: branch ${branch.name}, ${changes(branch.changes)}`}
          onClick={onOpenVersionControl}
        />
      )}

      <span className="sc-ed-header__spacer" />

      {/* Phase; below large, a stopped scenario says so through its Deploy button */}
      {!(!wide && phase === 'stopped') && <StatusBadge status={phase} />}
      {phase === 'starting' && run.progress && (
        <span className="sc-ed-header__progress">
          {run.progress.done} of {run.progress.total} nodes
        </span>
      )}
      {isDeployed(phase) && run.record && (
        <span className="sc-ed-header__recording" role="status">
          <CircleIcon className="hs-icon" aria-hidden />
          Recording
        </span>
      )}

      {/* Actions of the phase */}
      {phase === 'stopped' && (
        <>
          {run.actorNode === undefined ? (
            <span className="sc-ed-header__record">
              <Switch
                key={String(run.record)}
                label={medium ? 'Record' : 'Record run'}
                defaultChecked={run.record}
                onToggle={actions.onRecordChange}
              />
            </span>
          ) : (
            <span
              className="sc-ed-header__tip"
              tabIndex={0}
              data-tip={`${run.actorNode} is an actor node: its model calls are written into every run`}
            >
              <Tag label="Always recorded" icon={LockIcon} tone="muted" />
              <span className="hs-visually-hidden">
                , because {run.actorNode} is an actor node and its model calls are written into every run
              </span>
            </span>
          )}
          {online && !medium && (
            <Button
              label="Build images"
              icon={BuildIcon}
              iconOnly={!wide}
              size="sm"
              onClick={actions.onBuild}
            />
          )}
          {online && (
            <Button
              label={medium ? 'Deploy' : 'Deploy scenario'}
              variant="primary"
              size="sm"
              icon={DeployIcon}
              onClick={actions.onDeploy}
            />
          )}
        </>
      )}
      {phase === 'starting' && <Button label="Cancel deploy" size="sm" onClick={actions.onCancelDeploy} />}
      {(phase === 'running' || phase === 'paused') && (
        <>
          {phase === 'running' ? (
            <Button label="Pause" icon={PauseIcon} size="sm" iconOnly={compact} onClick={actions.onPause} />
          ) : (
            <Button
              label="Resume"
              variant="primary"
              icon={PlayIcon}
              size="sm"
              iconOnly={compact}
              onClick={actions.onResume}
            />
          )}
          <Button
            label="Stop scenario"
            icon={StopIcon}
            size="sm"
            iconOnly={compact}
            onClick={actions.onStop}
          />
        </>
      )}
      {phase === 'pausing' && (
        <Button label="Stop scenario" icon={StopIcon} size="sm" iconOnly={compact} onClick={actions.onStop} />
      )}
      {phase === 'failed' && (
        <>
          <Button label="Show log" icon={LogIcon} size="sm" iconOnly={compact} onClick={onOpenLog} />
          <Button
            label="Deploy again"
            variant="primary"
            size="sm"
            icon={DeployIcon}
            onClick={actions.onDeploy}
          />
        </>
      )}

      <Menu label="More actions" iconOnly variant="ghost" size="sm" entries={more} />
    </header>
  );
}
