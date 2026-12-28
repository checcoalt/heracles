import { useEffect, useId, useMemo, useRef, type ReactNode } from 'react';
import { LogView, logText, ResizeHandle, usePanelSize } from '../../../components';
import { useLogTextSize } from '../../../hooks/useLogTextSize';
import type { TerminalTab } from '../types';
import { deriveSteps } from './deploySteps';
import { useLogHighlights } from './highlights';
import { componentsOf, filterLines } from './logFilter';
import { findIn, findMatches, searchParts } from './logSearch';
import { LogTools } from './LogTools';
import { StepsColumn } from './StepsColumn';
import type { LogViewState } from './types';
import { useFollow } from './useFollow';

/** The steps column's width in px: names and times fit at the least, the log keeps most at the most. */
const STEPS_DEFAULT = 192;
const STEPS_MIN = 144;
const STEPS_MAX = 360;
/** The parts of a LogView line the search looks in, in the order of `searchParts`. */
const PARTS = '.hs-log__component, .hs-log__message, .hs-log__attr';

interface PanelProps {
  tab: TerminalTab;
  view: LogViewState;
  onView: (patch: Partial<LogViewState>) => void;
  /** The search field's id, for Ctrl+F. */
  searchId: string;
  /** The panel is the one its group shows. */
  visible: boolean;
  /** Saves text under a file name. */
  onSave: (text: string) => void;
  /** A note over the log, such as the node having stopped. */
  note?: ReactNode;
}

/**
 * A build or deploy log: the tool row, the steps column on the Deploy tab, and the records in
 * LogView, filtered, searched and highlighted.
 */
export function StructuredLogPanel({
  tab,
  view,
  onView,
  searchId,
  visible,
  onSave,
  note,
  deployNodes,
}: PanelProps & { deployNodes?: readonly string[] }) {
  // The steps column's width, remembered in this browser; the log takes the rest.
  const [stepsWidth, setStepsWidth] = usePanelSize('editor.steps', STEPS_DEFAULT, STEPS_MIN, STEPS_MAX);
  const stepsId = useId();
  const box = useRef<HTMLDivElement>(null);
  const { level, component, step } = view;
  const shown = useMemo(
    () => filterLines(tab.lines, { level, component, step }),
    [tab.lines, level, component, step],
  );
  const matches = useMemo(
    () => findMatches(shown.lines.map(searchParts), view.query, view.matchCase).length,
    [shown.lines, view.query, view.matchCase],
  );
  const text = useLogTextSize();
  const steps = useMemo(
    () =>
      tab.kind === 'deploy'
        ? deriveSteps(tab.lines, {
            ...(deployNodes ? { nodes: deployNodes } : {}),
            busy: tab.busy === true,
            failed: tab.failed === true,
          })
        : undefined,
    [tab.kind, tab.lines, tab.busy, tab.failed, deployNodes],
  );
  useLogHighlights(box, { ...view, selector: PARTS, version: shown.lines });
  useFollow(box, {
    selector: '[role="log"]',
    follow: view.follow,
    onFollow: (follow) => {
      onView({ follow });
    },
    lines: shown.lines,
    text: text.step,
    visible,
  });
  const filtering = shown.lines.length !== tab.lines.length;

  return (
    <div className="sc-term-panel">
      {note}
      <LogTools
        searchId={searchId}
        view={view}
        onView={onView}
        matches={matches}
        filters={{ components: componentsOf(tab.lines), hidden: shown.hidden }}
        downloadLabel={filtering ? 'Download the shown lines' : 'Download this log'}
        onDownload={() => {
          onSave(logText(shown.lines));
        }}
      />
      <div className="sc-term-panel__body">
        {steps && (
          <>
            <StepsColumn
              id={stepsId}
              width={stepsWidth}
              steps={steps}
              chosen={view.step}
              onChoose={(step) => {
                onView({ step, current: 0 });
              }}
            />
            <ResizeHandle
              label="Resize the deploy steps"
              controls={stepsId}
              axis="x"
              grow={1}
              size={stepsWidth}
              min={STEPS_MIN}
              max={STEPS_MAX}
              initial={STEPS_DEFAULT}
              onChange={setStepsWidth}
            />
          </>
        )}
        <div ref={box} className={view.wrap ? 'sc-term-log' : 'sc-term-log sc-term-log--nowrap'}>
          <LogView label={`${tab.label} log`} lines={shown.lines} live={tab.busy === true} />
        </div>
      </div>
    </div>
  );
}

/** A plain text line with its matches marked; the current one is stronger. */
function MarkedLine({
  text,
  query,
  matchCase,
  current,
}: {
  text: string;
  query: string;
  matchCase: boolean;
  /** The index, within this line, of the current match; -1 when it is elsewhere. */
  current: number;
}) {
  const found = findIn(text, query, matchCase);
  if (found.length === 0) return <>{text}</>;
  const out: ReactNode[] = [];
  let at = 0;
  found.forEach((m, i) => {
    out.push(text.slice(at, m.start));
    out.push(
      <mark
        key={m.start}
        className={i === current ? 'sc-term-mark sc-term-mark--current' : 'sc-term-mark'}
        data-current={i === current ? '' : undefined}
      >
        {text.slice(m.start, m.end)}
      </mark>,
    );
    at = m.end;
  });
  out.push(text.slice(at));
  return <>{out}</>;
}

/** A node's container log: plain text lines with search, Follow, Wrap and Download. */
export function PlainLogPanel({ tab, view, onView, searchId, visible, onSave, note }: PanelProps) {
  const box = useRef<HTMLDivElement>(null);
  const lines = useMemo(() => tab.text ?? [], [tab.text]);
  const perLine = useMemo(
    () => lines.map((l) => findIn(l, view.query, view.matchCase).length),
    [lines, view.query, view.matchCase],
  );
  const total = perLine.reduce((a, b) => a + b, 0);
  const current = Math.min(view.current, Math.max(total - 1, 0));
  const text = useLogTextSize();
  useFollow(box, {
    follow: view.follow,
    onFollow: (follow) => {
      onView({ follow });
    },
    lines,
    text: text.step,
    visible,
  });
  useEffect(() => {
    box.current?.querySelector('[data-current]')?.scrollIntoView({ block: 'nearest' });
  }, [view.query, view.matchCase, current]);

  // Kept between renders: a log has up to 10,000 lines, and the editor renders at every pan step.
  const rows = useMemo(() => {
    const out: ReactNode[] = [];
    let before = 0;
    for (const [i, text] of lines.entries()) {
      // The current match's index within this line, when it is the line that holds it.
      const local = current - before;
      const n = perLine[i] ?? 0;
      before += n;
      out.push(
        <div key={i} className="sc-term-plain__line">
          <MarkedLine
            text={text}
            query={view.query}
            matchCase={view.matchCase}
            current={local >= 0 && local < n ? local : -1}
          />
        </div>,
      );
    }
    return out;
  }, [lines, perLine, current, view.query, view.matchCase]);

  return (
    <div className="sc-term-panel">
      {note}
      <LogTools
        searchId={searchId}
        view={view}
        onView={onView}
        matches={total}
        downloadLabel="Download this log"
        onDownload={() => {
          onSave(lines.join('\n') + (lines.length > 0 ? '\n' : ''));
        }}
      />
      <div
        ref={box}
        style={text.style}
        className={view.wrap ? 'sc-term-plain' : 'sc-term-plain sc-term-plain--nowrap'}
        role="log"
        aria-label={`${tab.label}, ${String(lines.length)} lines`}
        aria-live={tab.stopped ? 'off' : 'polite'}
        tabIndex={0}
      >
        {rows}
      </div>
    </div>
  );
}
