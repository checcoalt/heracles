import { stepZoom } from './canvas/viewport';
import { useViewport, type ViewportStore } from './canvas/viewportStore';
import { Button, Menu, type MenuEntry } from '../../components';
import {
  DrawIcon,
  FitIcon,
  PlusIcon,
  RedoIcon,
  UndoIcon,
  ViewIcon,
  ZoomInIcon,
  ZoomOutIcon,
} from '../../icons';

/** The view options of the View menu. */
export interface ViewOptions {
  grid: boolean;
  minimap: boolean;
  legend: boolean;
  resources: boolean;
  locked: boolean;
}

export interface CanvasBarProps {
  libraryOpen: boolean;
  onToggleLibrary: () => void;
  /** Hides the labels of Add node, Draw and View, for narrow editors. */
  compact: boolean;
  /** The view whose zoom the bar shows. */
  viewport: ViewportStore;
  /** Zooms to a percentage. */
  onZoom: (zoom: number) => void;
  onFit: () => void;
  onUndo: () => void;
  onRedo: () => void;
  /** What Undo and Redo would do: "Undo move of plc-1"; absent when there is nothing to undo or redo. */
  undoLabel?: string | undefined;
  redoLabel?: string | undefined;
  /** Why nothing can change now: Undo and Redo say it. */
  locked?: string | undefined;
  view: ViewOptions;
  onViewChange: (view: ViewOptions) => void;
  /** The Draw menu's entries: the annotation shapes. */
  draw: readonly MenuEntry[];
}

/** The next zoom step above (`dir` 1) or below (-1) `zoom`, in percent, on the engine's steps. */
function nextZoom(zoom: number, dir: 1 | -1): number {
  return Math.round(stepZoom(zoom / 100, dir) * 100);
}

/**
 * The canvas's tools, floating at the bottom of the canvas: Add node (the library's toggle), undo
 * and redo, zoom, fit, the Draw menu and the View menu.
 */
export function CanvasBar({
  libraryOpen,
  onToggleLibrary,
  compact,
  viewport,
  onZoom,
  onFit,
  onUndo,
  onRedo,
  undoLabel,
  redoLabel,
  locked,
  view,
  onViewChange,
  draw,
}: CanvasBarProps) {
  const zoom = useViewport(viewport, (v) => Math.round(v.zoom * 100));
  const check = (key: keyof ViewOptions, label: string): MenuEntry => ({
    kind: 'check',
    label,
    checked: view[key],
    onChange: (on) => {
      onViewChange({ ...view, [key]: on });
    },
  });
  return (
    <div className="sc-ed-canvasbar" role="group" aria-label="Canvas tools">
      <Button
        label="Add node"
        icon={PlusIcon}
        iconOnly={compact}
        variant="ghost"
        size="sm"
        aria-pressed={libraryOpen}
        aria-keyshortcuts="N"
        onClick={onToggleLibrary}
      />
      <span className="sc-ed-canvasbar__sep" aria-hidden />
      <Button
        label={locked ? `Undo is off. ${locked}` : (undoLabel ?? 'Nothing to undo')}
        icon={UndoIcon}
        iconOnly
        variant="ghost"
        size="sm"
        aria-keyshortcuts="Control+Z"
        onClick={onUndo}
      />
      <Button
        label={locked ? `Redo is off. ${locked}` : (redoLabel ?? 'Nothing to redo')}
        icon={RedoIcon}
        iconOnly
        variant="ghost"
        size="sm"
        aria-keyshortcuts="Control+Shift+Z"
        onClick={onRedo}
      />
      <span className="sc-ed-canvasbar__sep" aria-hidden />
      <Button
        label="Zoom out"
        icon={ZoomOutIcon}
        iconOnly
        variant="ghost"
        size="sm"
        onClick={() => {
          onZoom(nextZoom(zoom, -1));
        }}
      />
      <Button
        label={`${String(zoom)}%`}
        aria-label={`Zoom ${String(zoom)}%, reset to 100%`}
        variant="ghost"
        size="sm"
        className="sc-ed-canvasbar__zoom"
        onClick={() => {
          onZoom(100);
        }}
      />
      <Button
        label="Zoom in"
        icon={ZoomInIcon}
        iconOnly
        variant="ghost"
        size="sm"
        onClick={() => {
          onZoom(nextZoom(zoom, 1));
        }}
      />
      <Button label="Fit to content" icon={FitIcon} iconOnly variant="ghost" size="sm" onClick={onFit} />
      <span className="sc-ed-canvasbar__sep" aria-hidden />
      <Menu label="Draw" icon={DrawIcon} iconOnly={compact} variant="ghost" size="sm" entries={draw} />
      <Menu
        label="View"
        icon={ViewIcon}
        iconOnly={compact}
        variant="ghost"
        size="sm"
        entries={[
          check('grid', 'Grid'),
          check('minimap', 'Minimap'),
          check('legend', 'Link legend'),
          check('resources', 'Host resources'),
          { kind: 'separator' },
          check('locked', 'Lock canvas'),
        ]}
      />
    </div>
  );
}
