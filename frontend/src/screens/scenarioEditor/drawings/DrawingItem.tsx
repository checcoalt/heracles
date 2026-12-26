import {
  useEffect,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type PointerEvent,
} from 'react';
import { LockIcon } from '../../../icons';
import { roundedPath } from '../topology/geometry';
import { boxAround, flowRoute, midpointAlong, type Point } from './drawGeometry';
import { COLOR_LABEL, KIND_LABEL, type Drawing, type NodeBox } from './types';
import { px } from '../px';

/** Room around a line's points, so its hit area and label fit inside the wrapper. */
const PAD = 24;

/** The part of a drawing a pointer went down on: its body, or an area's label or edge. */
export type DrawingPart = 'body' | 'label' | 'edge';

export interface DrawingItemProps {
  drawing: Drawing;
  /** An image's picture, as a URL; absent until it is read. */
  picture?: string | undefined;
  nodes: readonly NodeBox[];
  selected: boolean;
  editing: boolean;
  onPointerDown: (e: PointerEvent<HTMLElement>, part: DrawingPart) => void;
  onKeyDown: (e: KeyboardEvent<HTMLDivElement>) => void;
  /** Focus selects: a keyboard user reaches a drawing and its bar together. */
  onFocus: () => void;
  onEdit: () => void;
  onEditDone: (text: string | undefined) => void;
  /** Whether Tab stops on the drawing; a stop when absent. */
  tabStop?: boolean;
}

/** The text a drawing shows and edits: a label, or a note's body. */
export function textOf(d: Drawing): string | undefined {
  switch (d.kind) {
    case 'note':
      return d.text;
    case 'label':
      return d.detail ? `${d.text}\n${d.detail}` : d.text;
    case 'image':
      return undefined;
    default:
      return d.label;
  }
}

/** What a drawing is called by a screen reader: "Area Purdue level 1, blue, locked". */
export function drawingName(d: Drawing): string {
  // Everything the drawing shows is in its name, in the order shown, so a spoken command can use
  // the words on screen: a label's second line too, and every line of a note.
  const shown = d.kind === 'label' && d.detail ? `${d.text} ${d.detail}` : (textOf(d) ?? '');
  const text = d.kind === 'image' ? d.alt : shown.replace(/\s+/g, ' ').trim();
  const parts = [`${KIND_LABEL[d.kind]}${text ? ` ${text}` : ''}`, COLOR_LABEL[d.color].toLowerCase()];
  if (d.locked) parts.push('locked');
  return parts.join(', ');
}

/** An arrowhead at `tip`, pointing away from `from`. */
function head(tip: Point, from: Point): string {
  const dx = Math.sign(tip[0] - from[0]);
  const dy = Math.sign(tip[1] - from[1]);
  const [x, y] = tip;
  // A 10 px long, 10 px wide head along the last run, which is always axis-aligned.
  if (dx !== 0)
    return `${String(x)},${String(y)} ${String(x - dx * 10)},${String(y - 5)} ${String(x - dx * 10)},${String(y + 5)}`;
  return `${String(x)},${String(y)} ${String(x - 5)},${String(y - dy * 10)} ${String(x + 5)},${String(y - dy * 10)}`;
}

/** The point a run ends on, pulled back from a tip so the stroke stops under its head. */
function shorten(tip: Point, from: Point, by: number): Point {
  return [tip[0] - Math.sign(tip[0] - from[0]) * by, tip[1] - Math.sign(tip[1] - from[1]) * by];
}

/** The in-place text field: one line for labels of areas, boundaries and flows; a box for notes and labels. */
function InlineText({
  value,
  multiline,
  label,
  onDone,
}: {
  value: string;
  multiline: boolean;
  label: string;
  onDone: (text: string | undefined) => void;
}) {
  const [text, setText] = useState(value);
  const ref = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
  const done = useRef(false);
  useEffect(() => {
    ref.current?.focus();
    ref.current?.select();
  }, []);
  const finish = (t: string | undefined) => {
    if (done.current) return;
    done.current = true;
    onDone(t);
  };
  const onKey = (e: KeyboardEvent<HTMLElement>) => {
    e.stopPropagation();
    if (e.key === 'Escape') {
      e.preventDefault();
      finish(undefined);
    } else if (e.key === 'Enter' && (!multiline || e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      finish(text);
    }
  };
  const common = {
    ref,
    className: 'sc-draw-edit',
    value: text,
    'aria-label': label,
    onChange: (e: { target: { value: string } }) => {
      setText(e.target.value);
    },
    onKeyDown: onKey,
    onBlur: () => {
      finish(text);
    },
    onPointerDown: (e: PointerEvent) => {
      e.stopPropagation();
    },
  };
  return multiline ? <textarea {...common} rows={3} /> : <input {...common} type="text" />;
}

/**
 * One drawing on the canvas: an area, a boundary, a flow, a note, a label or an image, in its
 * annotation color. It is a focusable button for keyboard users; areas take the pointer only on
 * their label and edge, so a drag inside an area pans or selects instead.
 */
export function DrawingItem({
  drawing: d,
  picture,
  nodes,
  selected,
  editing,
  onPointerDown,
  onKeyDown,
  onFocus,
  onEdit,
  onEditDone,
  tabStop = true,
}: DrawingItemProps) {
  const color = {
    '--sc-draw-fg': `var(--annotation-${d.color}-fg)`,
    '--sc-draw-tint': `var(--annotation-${d.color}-tint)`,
  };
  const cls = `sc-draw sc-draw--${d.kind}${selected ? ' is-selected' : ''}${d.locked ? ' is-locked' : ''}`;
  const text = textOf(d) ?? '';
  const edit = editing && (
    <InlineText
      value={text}
      multiline={d.kind === 'note' || d.kind === 'label'}
      label={`${KIND_LABEL[d.kind]} text`}
      onDone={onEditDone}
    />
  );
  const common = {
    role: 'button',
    tabIndex: tabStop ? 0 : -1,
    'aria-roledescription': 'drawing',
    'aria-label': drawingName(d),
    'aria-current': selected ? ('true' as const) : undefined,
    'data-draw-id': d.id,
    onKeyDown,
    onFocus: (e: { target: EventTarget; currentTarget: EventTarget }) => {
      if (e.target === e.currentTarget) onFocus();
    },
    onDoubleClick: () => {
      if (d.kind !== 'image' && !d.locked) onEdit();
    },
  };
  const lock = selected && d.locked && (
    <span className="sc-draw__lock" aria-hidden>
      <LockIcon size={12} />
    </span>
  );

  if (d.kind === 'boundary' || d.kind === 'flow') {
    const route: Point[] | undefined =
      d.kind === 'boundary'
        ? [
            [d.x1, d.y1],
            [d.x2, d.y2],
          ]
        : flowRoute(d, nodes)?.points;
    if (!route) return null;
    const box = boxAround(route);
    const ox = box.x - PAD;
    const oy = box.y - PAD;
    const local = route.map(([x, y]) => [x - ox, y - oy] as const);
    const first = local[0] ?? [0, 0];
    const second = local[1] ?? first;
    const last = local.at(-1) ?? first;
    const beforeLast = local.at(-2) ?? last;
    const flow = d.kind === 'flow';
    // The heads sit on the ends; the stroke stops under them so its round cap does not show.
    const drawn = flow
      ? [d.both ? shorten(first, second, 8) : first, ...local.slice(1, -1), shorten(last, beforeLast, 8)]
      : local;
    const path = flow
      ? roundedPath(drawn)
      : `M${String(first[0])} ${String(first[1])} L${String(last[0])} ${String(last[1])}`;
    // A flow's label sits on the line, halfway along it; a boundary's above its start.
    const mid = flow ? midpointAlong(local) : undefined;
    const style = {
      ...color,
      left: px(ox),
      top: px(oy),
      width: px(box.width + PAD * 2),
      height: px(box.height + PAD * 2),
    } as CSSProperties;
    return (
      <div {...common} className={cls} style={style}>
        <svg className="sc-draw__svg" width={box.width + PAD * 2} height={box.height + PAD * 2} aria-hidden>
          {selected && <path d={path} className="sc-draw__halo" />}
          <path d={path} className={`sc-draw__line${flow && !d.dashed ? '' : ' is-dashed'}`} />
          {flow && <polygon points={head(last, beforeLast)} className="sc-draw__head" />}
          {flow && d.both && <polygon points={head(first, second)} className="sc-draw__head" />}
          <path
            d={path}
            className="sc-draw__hit"
            onPointerDown={(e) => {
              onPointerDown(e as unknown as PointerEvent<HTMLElement>, 'body');
            }}
          />
        </svg>
        {(text || editing) && (
          <span
            className={`sc-draw__tag${mid ? ' sc-draw__tag--flow' : ''}`}
            style={
              mid
                ? { left: px(mid[0]), top: px(mid[1]) }
                : { left: px(Math.min(first[0], last[0])), top: px(Math.min(first[1], last[1]) - 6) }
            }
            onPointerDown={(e) => {
              onPointerDown(e, 'label');
            }}
          >
            {edit || text}
          </span>
        )}
        {lock}
      </div>
    );
  }

  const style = {
    ...color,
    left: px(d.x),
    top: px(d.y),
    width: px(d.width),
    height: px(d.height),
  } as CSSProperties;

  if (d.kind === 'area') {
    return (
      <div {...common} className={`${cls}${d.dashed ? ' is-dashed' : ''}`} style={style}>
        {(['n', 'e', 's', 'w'] as const).map((side) => (
          <span
            key={side}
            className={`sc-draw-area__edge sc-draw-area__edge--${side}`}
            onPointerDown={(e) => {
              onPointerDown(e, 'edge');
            }}
          />
        ))}
        <span
          className="hs-overline sc-draw-area__label"
          onPointerDown={(e) => {
            onPointerDown(e, 'label');
          }}
        >
          {edit || d.label || <span className="sc-draw__placeholder">Area</span>}
        </span>
        {lock}
      </div>
    );
  }

  const body =
    d.kind === 'image' ? (
      <img className="sc-draw-image__img" src={picture} alt="" draggable={false} />
    ) : d.kind === 'label' ? (
      edit || (
        <>
          <span className="sc-draw-label__text">{d.text || 'Label'}</span>
          {/* A real space between the two lines, so the text read matches the drawing's name. */}
          {d.detail && ' '}
          {d.detail && <span className="sc-draw-label__detail">{d.detail}</span>}
        </>
      )
    ) : (
      edit || (
        <span className="sc-draw-note__text">
          {d.text || <span className="sc-draw__placeholder">Note</span>}
        </span>
      )
    );
  return (
    <div
      {...common}
      className={cls}
      style={style}
      onPointerDown={(e) => {
        onPointerDown(e, 'body');
      }}
    >
      {body}
      {lock}
    </div>
  );
}
