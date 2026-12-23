import { useRef, type CSSProperties, type KeyboardEvent } from 'react';
import { Button, Menu, type MenuEntry } from '../../../components';
import { FitIcon, ImageIcon, LockIcon, MoreIcon, StyleIcon, TrashIcon, UnlockIcon } from '../../../icons';
import { ANNOTATION_COLORS, COLOR_LABEL, KIND_LABEL, type AnnotationColor, type Drawing } from './types';

export interface DrawingBarProps {
  drawing: Drawing;
  /** The images of src/files, by path. */
  images: readonly string[];
  /** Whether Fit to nodes has nodes to wrap; without any the button is not shown. */
  canFit: boolean;
  canForward: boolean;
  canBack: boolean;
  onChange: (patch: Partial<Drawing>) => void;
  onFit: () => void;
  onForward: () => void;
  onBack: () => void;
  onEdit: () => void;
  onDelete: () => void;
}

/** The six annotation colors as a radio group: one tab stop, arrows move and choose. */
function Swatches({ value, onChange }: { value: AnnotationColor; onChange: (c: AnnotationColor) => void }) {
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const onKey = (e: KeyboardEvent, i: number) => {
    const step =
      e.key === 'ArrowRight' || e.key === 'ArrowDown'
        ? 1
        : e.key === 'ArrowLeft' || e.key === 'ArrowUp'
          ? -1
          : 0;
    if (step === 0) return;
    e.preventDefault();
    const n = ANNOTATION_COLORS.length;
    const next = (i + step + n) % n;
    const c = ANNOTATION_COLORS[next];
    if (c) onChange(c);
    refs.current[next]?.focus();
  };
  return (
    <div className="sc-draw-swatches" role="radiogroup" aria-label="Color">
      {ANNOTATION_COLORS.map((c, i) => (
        <button
          key={c}
          ref={(el) => {
            refs.current[i] = el;
          }}
          type="button"
          role="radio"
          aria-checked={c === value}
          aria-label={COLOR_LABEL[c]}
          title={COLOR_LABEL[c]}
          tabIndex={c === value ? 0 : -1}
          className="sc-draw-swatch"
          style={{ '--sc-swatch': `var(--annotation-${c}-fg)` } as CSSProperties}
          onClick={() => {
            onChange(c);
          }}
          onKeyDown={(e) => {
            onKey(e, i);
          }}
        />
      ))}
    </div>
  );
}

/**
 * The small bar above a selected drawing: its color, a Style menu (the edge of areas and flows,
 * a flow's arrow heads), the image shown (images), Fit to nodes (areas), Lock in place, a More menu with the
 * order and the text, and Delete. A locked drawing says so in place of Delete.
 */
export function DrawingBar({
  drawing: d,
  images,
  canFit,
  canForward,
  canBack,
  onChange,
  onFit,
  onForward,
  onBack,
  onEdit,
  onDelete,
}: DrawingBarProps) {
  const kind = KIND_LABEL[d.kind].toLowerCase();
  const plural = `${kind}s`;
  const more: MenuEntry[] = [
    ...(d.kind === 'image'
      ? []
      : [
          {
            kind: 'item' as const,
            label: 'Edit text',
            shortcut: 'Enter',
            onSelect: onEdit,
            ...(d.locked ? { disabledReason: `Unlock the ${kind} to edit it.` } : {}),
          },
          { kind: 'separator' as const },
        ]),
    {
      kind: 'item',
      label: 'Bring forward',
      shortcut: ']',
      onSelect: onForward,
      ...(canForward ? {} : { disabledReason: `Already in front of the other ${plural}.` }),
    },
    {
      kind: 'item',
      label: 'Send back',
      shortcut: '[',
      onSelect: onBack,
      ...(canBack ? {} : { disabledReason: `Already behind the other ${plural}.` }),
    },
  ];
  return (
    <div
      className="sc-draw-bar"
      role="toolbar"
      aria-label={`${KIND_LABEL[d.kind]} tools`}
      onPointerDown={(e) => {
        e.stopPropagation();
      }}
    >
      {d.kind === 'image' ? (
        <Menu
          label="Image"
          icon={ImageIcon}
          variant="ghost"

          entries={images.map((path) => ({
            kind: 'check' as const,
            label: path,
            checked: path === d.path,
            onChange: () => {
              onChange({ path, alt: path });
            },
          }))}
        />
      ) : (
        <Swatches
          value={d.color}
          onChange={(color) => {
            onChange({ color });
          }}
        />
      )}
      {(d.kind === 'area' || d.kind === 'flow') && (
        <Menu
          label="Style"
          icon={StyleIcon}
          variant="ghost"

          entries={[
            { kind: 'group', label: 'Edge' },
            {
              kind: 'check',
              label: 'Solid',
              checked: !d.dashed,
              onChange: () => {
                onChange({ dashed: false });
              },
            },
            {
              kind: 'check',
              label: 'Dashed',
              checked: d.dashed === true,
              onChange: () => {
                onChange({ dashed: true });
              },
            },
            ...(d.kind === 'flow'
              ? [
                  { kind: 'group' as const, label: 'Arrow heads' },
                  {
                    kind: 'check' as const,
                    label: 'One way',
                    checked: !d.both,
                    onChange: () => {
                      onChange({ both: false });
                    },
                  },
                  {
                    kind: 'check' as const,
                    label: 'Both ways',
                    checked: d.both === true,
                    onChange: () => {
                      onChange({ both: true });
                    },
                  },
                ]
              : []),
          ]}
        />
      )}
      <span className="sc-draw-bar__sep" aria-hidden />
      {d.kind === 'area' && canFit && !d.locked && (
        <Button label="Fit to nodes" icon={FitIcon} iconOnly variant="ghost" onClick={onFit} />
      )}
      <Button
        label={d.locked ? 'Unlock' : 'Lock in place'}
        icon={d.locked ? UnlockIcon : LockIcon}
        iconOnly
        variant="ghost"

        aria-pressed={d.locked === true}
        onClick={() => {
          onChange({ locked: !d.locked });
        }}
      />
      <Menu label="More" icon={MoreIcon} iconOnly variant="ghost" entries={more} />
      {d.locked ? (
        <span className="sc-draw-bar__note">Locked: unlock to move, resize or delete it.</span>
      ) : (
        <Button label="Delete" icon={TrashIcon} iconOnly variant="ghost" onClick={onDelete} />
      )}
    </div>
  );
}
