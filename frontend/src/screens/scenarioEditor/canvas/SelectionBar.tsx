import { Button, Menu, type MenuEntry } from '../../../components';
import { AlignIcon, AreaIcon, DuplicateIcon, TrashIcon } from '../../../icons';
import { px } from '../px';
import type { AlignHow, Axis } from './align';
import { selectionLabel } from './selection';
import type { CanvasApi } from './useCanvas';
import { toView } from './viewport';
import { useViewport } from './viewportStore';

/** The actions of a selection of two nodes or more, over its top-left corner as the view moves. */
export function SelectionBar({
  canvas,
  onNotice,
}: {
  canvas: CanvasApi;
  onNotice: ((text: string) => void) | undefined;
}) {
  const { selection } = canvas;
  const boxes = canvas.items
    .filter((i) => i.kind === 'node' && selection.nodes.includes(i.id))
    .map((i) => i.box);
  const viewport = useViewport(canvas.viewport, (v) => v);
  if (boxes.length < 2) return null;
  const [left, top] = toView(
    viewport,
    Math.min(...boxes.map((b) => b.x)),
    Math.min(...boxes.map((b) => b.y)),
  );

  const alignEntry = (how: AlignHow): MenuEntry => ({
    kind: 'item',
    label: `Align ${how}`,
    onSelect: () => {
      canvas.align(how);
    },
  });
  const distributeEntry = (axis: Axis, label: string): MenuEntry => ({
    kind: 'item',
    label,
    onSelect: () => {
      canvas.distribute(axis);
    },
    ...(selection.nodes.length < 3 && { disabledReason: 'Needs three nodes or more.' }),
  });

  return (
    <div
      className="sc-canvas__bar"
      role="toolbar"
      aria-label="Selection"
      style={{ left: px(Math.max(left, 8)), top: px(Math.max(top - 52, 8)) }}
    >
      <span className="sc-canvas__count">{selectionLabel(selection)}</span>
      <span className="sc-canvas__sep" aria-hidden />
      <Menu
        label="Align"
        icon={AlignIcon}
        variant="ghost"
        size="sm"
        entries={[
          alignEntry('left'),
          alignEntry('center'),
          alignEntry('right'),
          { kind: 'separator' },
          alignEntry('top'),
          alignEntry('middle'),
          alignEntry('bottom'),
          { kind: 'separator' },
          distributeEntry('horizontal', 'Distribute horizontally'),
          distributeEntry('vertical', 'Distribute vertically'),
        ]}
      />
      <Button label="Wrap in area" icon={AreaIcon} variant="ghost" size="sm" onClick={canvas.wrapInArea} />
      <Button
        label="Duplicate"
        icon={DuplicateIcon}
        iconOnly
        variant="ghost"
        size="sm"
        onClick={() => {
          const text = canvas.duplicate();
          if (text) onNotice?.(text);
        }}
      />
      <Button
        label="Delete"
        icon={TrashIcon}
        iconOnly
        variant="ghost"
        size="sm"
        onClick={() => {
          canvas.deleteSelection();
        }}
      />
    </div>
  );
}
