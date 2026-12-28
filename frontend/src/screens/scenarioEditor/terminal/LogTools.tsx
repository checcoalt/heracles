import { count } from '../../../format/plural';
import type { KeyboardEvent } from 'react';
import { Button, Chip, LogTextSize, Select, TextField } from '../../../components';
import {
  ChevronDownIcon,
  ChevronUpIcon,
  DownloadIcon,
  FollowIcon,
  MatchCaseIcon,
  SearchIcon,
  WrapIcon,
} from '../../../icons';
import { LEVEL_OPTIONS, NETWORKS_STEP } from './logFilter';
import { matchLabel, stepMatch } from './logSearch';
import type { LevelFilter, LogViewState } from './types';

export interface LogToolsProps {
  /** The search field's id, so Ctrl+F can focus it. */
  searchId: string;
  view: LogViewState;
  onView: (patch: Partial<LogViewState>) => void;
  /** How many matches the search has in the shown lines. */
  matches: number;
  /** The structured filters; absent for a container log, whose lines are plain text. */
  filters?: {
    components: readonly string[];
    /** Lines the level and component filters hide. */
    hidden: number;
  };
  /** The download label: what it saves. */
  downloadLabel: string;
  onDownload: () => void;
}

/**
 * The row above a log: search with its count and steps, the level and component filters, the
 * chosen deploy step as a chip, then the text's size, Follow, Wrap and Download.
 */
export function LogTools({
  searchId,
  view,
  onView,
  matches,
  filters,
  downloadLabel,
  onDownload,
}: LogToolsProps) {
  const step = (direction: 1 | -1) => {
    onView({ current: stepMatch(view.current, matches, direction) });
  };
  const onSearchKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      step(e.shiftKey ? -1 : 1);
    } else if (e.key === 'Escape' && view.query !== '') {
      // Esc clears the search first; a second Esc reaches the editor.
      e.preventDefault();
      e.stopPropagation();
      onView({ query: '', current: 0 });
    }
  };

  return (
    <div className="sc-term-tools" role="group" aria-label="Log tools">
      {/* Search, its count and its steps */}
      <div className="sc-term-tools__search">
        <TextField
          id={searchId}
          label="Search the log"
          size="sm"
          hideLabel
          type="search"
          placeholder="Search the log"
          prefix={<SearchIcon className="hs-icon" aria-hidden />}
          aria-keyshortcuts="Control+F"
          value={view.query}
          onChange={(e) => {
            onView({ query: e.target.value, current: 0 });
          }}
          onKeyDown={onSearchKey}
        />
        {view.query !== '' && (
          <>
            <span className="sc-term-tools__count" role="status">
              {matchLabel(view.current, matches)}
            </span>
            {matches > 0 && (
              <>
                <Button
                  label="Previous match"
                  icon={ChevronUpIcon}
                  iconOnly
                  variant="ghost"
                  size="sm"
                  aria-keyshortcuts="Shift+Enter"
                  onClick={() => {
                    step(-1);
                  }}
                />
                <Button
                  label="Next match"
                  icon={ChevronDownIcon}
                  iconOnly
                  variant="ghost"
                  size="sm"
                  aria-keyshortcuts="Enter"
                  onClick={() => {
                    step(1);
                  }}
                />
              </>
            )}
          </>
        )}
        <Button
          label="Match case"
          icon={MatchCaseIcon}
          iconOnly
          variant="ghost"
          size="sm"
          aria-pressed={view.matchCase}
          onClick={() => {
            onView({ matchCase: !view.matchCase, current: 0 });
          }}
        />
      </div>

      {/* Level and component filters, structured logs only */}
      {filters && (
        <div className="sc-term-tools__filters">
          <Select
            label="Level"
            size="sm"
            hideLabel
            options={LEVEL_OPTIONS}
            value={view.level}
            onChange={(e) => {
              onView({ level: e.target.value as LevelFilter, current: 0 });
            }}
          />
          <Select
            label="Component"
            size="sm"
            hideLabel
            options={[
              { value: '', label: 'All components' },
              ...filters.components.map((c) => ({ value: c, label: c })),
            ]}
            value={view.component}
            onChange={(e) => {
              onView({ component: e.target.value, current: 0 });
            }}
          />
          {view.step !== '' && (
            <Chip
              kind={view.step === NETWORKS_STEP ? 'Step' : 'Node'}
              label={view.step}
              mono={view.step !== NETWORKS_STEP}
              onRemove={() => {
                onView({ step: '', current: 0 });
              }}
            />
          )}
          {filters.hidden > 0 && (
            <span className="sc-term-tools__hidden">{`${count(filters.hidden, 'line')} hidden`}</span>
          )}
        </div>
      )}

      {/* View and file */}
      <div className="sc-term-tools__end">
        <LogTextSize />
        <Button
          label="Follow"
          icon={FollowIcon}
          variant="ghost"
          size="sm"
          aria-pressed={view.follow}
          onClick={() => {
            onView({ follow: true });
          }}
        />
        <Button
          label="Wrap"
          icon={WrapIcon}
          variant="ghost"
          size="sm"
          aria-pressed={view.wrap}
          onClick={() => {
            onView({ wrap: !view.wrap });
          }}
        />
        <Button
          label={downloadLabel}
          icon={DownloadIcon}
          iconOnly
          variant="ghost"
          size="sm"
          onClick={onDownload}
        />
      </div>
    </div>
  );
}
