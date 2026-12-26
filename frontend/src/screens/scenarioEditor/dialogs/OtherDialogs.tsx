import { useState, type ReactNode } from 'react';
import { Button, Checkbox, Dialog, Kbd, RadioGroup } from '../../../components';
import { TOOLS } from '../drawings/types';
import './dialogs.css';

export interface DownloadLogsDialogProps {
  node: string;
  /** All lines (undefined) or the last `tail` lines. */
  onDownload: (tail: number | undefined) => void;
  onClose: () => void;
}

/** Downloads a node's log: all lines by default, or only the last ones. */
export function DownloadLogsDialog({ node, onDownload, onClose }: DownloadLogsDialogProps) {
  const [tail, setTail] = useState('all');
  return (
    <Dialog
      open
      size="sm"
      title={`Download logs of ${node}`}
      onClose={onClose}
      footer={(requestClose) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={requestClose} />
          <Button
            label="Download"
            variant="primary"
            onClick={() => {
              onDownload(tail === 'all' ? undefined : Number(tail));
              onClose();
            }}
          />
        </>
      )}
    >
      <p className="sc-dlg__text">
        Saves the container log as <span className="sc-dlg__mono">{node}.log</span>.
      </p>
      <RadioGroup
        legend="Lines"
        value={tail}
        onChange={setTail}
        options={[
          { value: 'all', label: 'All lines' },
          { value: '10000', label: 'Last 10,000 lines' },
          { value: '1000', label: 'Last 1,000 lines' },
        ]}
      />
    </Dialog>
  );
}

/** What Save canvas as SVG draws. */
export interface SvgChoice {
  scope: 'all' | 'visible';
  colors: 'light' | 'screen';
  drawings: boolean;
}

export interface SvgDialogProps {
  onSave: (choice: SvgChoice) => void;
  onClose: () => void;
}

/** Saves the canvas as an SVG: the whole topology in light colors by default, drawings included. */
export function SvgDialog({ onSave, onClose }: SvgDialogProps) {
  const [scope, setScope] = useState<SvgChoice['scope']>('all');
  const [colors, setColors] = useState<SvgChoice['colors']>('light');
  const [drawings, setDrawings] = useState(true);
  return (
    <Dialog
      open
      size="sm"
      title="Save canvas as SVG"
      onClose={onClose}
      footer={(requestClose) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={requestClose} />
          <Button
            label="Save SVG"
            variant="primary"
            onClick={() => {
              onSave({ scope, colors, drawings });
              onClose();
            }}
          />
        </>
      )}
    >
      <div className="sc-dlg__stack">
        <RadioGroup
          legend="What"
          value={scope}
          onChange={(v) => {
            setScope(v === 'visible' ? 'visible' : 'all');
          }}
          options={[
            {
              value: 'all',
              label: 'The whole topology',
              description: 'every node, link and drawing, with a margin',
            },
            { value: 'visible', label: 'The visible part', description: 'what the editor shows now' },
          ]}
        />
        <RadioGroup
          legend="Colors"
          value={colors}
          onChange={(v) => {
            setColors(v === 'screen' ? 'screen' : 'light');
          }}
          options={[
            {
              value: 'light',
              label: 'Light, for documents',
              description: 'prints well and reads on white pages',
            },
            { value: 'screen', label: 'As on screen', description: 'the current theme' },
          ]}
        />
        <Checkbox
          label="Include drawings"
          checked={drawings}
          onChange={(e) => {
            setDrawings(e.target.checked);
          }}
        />
      </div>
    </Dialog>
  );
}

/** Asks before something is lost: what `children` says goes when the user confirms. */
function ConfirmDialog({
  title,
  confirm,
  onConfirm,
  onClose,
  children,
}: {
  title: string;
  confirm: string;
  onConfirm: () => void;
  onClose: () => void;
  children: ReactNode;
}) {
  return (
    <Dialog
      open
      size="sm"
      title={title}
      onClose={onClose}
      footer={(requestClose) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={requestClose} autoFocus />
          <Button
            label={confirm}
            variant="danger"
            onClick={() => {
              onConfirm();
              onClose();
            }}
          />
        </>
      )}
    >
      <p className="sc-dlg__text">{children}</p>
    </Dialog>
  );
}

export interface ResetNodeDialogProps {
  node: string;
  onReset: () => void;
  onClose: () => void;
}

/** Confirms resetting a node, saying what is lost. */
export function ResetNodeDialog({ node, onReset, onClose }: ResetNodeDialogProps) {
  return (
    <ConfirmDialog title={`Reset ${node}?`} confirm="Reset node" onConfirm={onReset} onClose={onClose}>
      The node starts again from its image while the others go on. What it wrote is erased: only a recorded
      run keeps a copy, of the files the scenario had copied into it and of an AI actor&apos;s workspace.
    </ConfirmDialog>
  );
}

export interface RestartVMDialogProps {
  node: string;
  onRestart: () => void;
  onClose: () => void;
}

/** Confirms restarting a VM, saying what is lost; any other node keeps its files and is not asked about. */
export function RestartVMDialog({ node, onRestart, onClose }: RestartVMDialogProps) {
  return (
    <ConfirmDialog title={`Restart ${node}?`} confirm="Restart node" onConfirm={onRestart} onClose={onClose}>
      The VM starts again from its image while the others go on. What it wrote to its disk and its snapshots
      are lost.
    </ConfirmDialog>
  );
}

export interface ClearCanvasDialogProps {
  scenario: string;
  /** "12 nodes, 15 links and 6 drawings". */
  what: string;
  onClear: () => void;
  onClose: () => void;
}

/** Confirms clearing the canvas, saying what goes; Undo brings it back. */
export function ClearCanvasDialog({ scenario, what, onClear, onClose }: ClearCanvasDialogProps) {
  return (
    <ConfirmDialog
      title={`Clear the canvas of ${scenario}?`}
      confirm="Clear canvas"
      onConfirm={onClear}
      onClose={onClose}
    >
      Removes {what}. Undo brings them back.
    </ConfirmDialog>
  );
}

/** One shortcut: the keys pressed together, and what they do. */
interface Shortcut {
  keys: readonly string[];
  what: string;
}

/** The editor's keys by where they work, as its handlers read them. */
const SHORTCUTS: readonly { title: string; keys: readonly Shortcut[] }[] = [
  {
    title: 'Editor',
    keys: [
      { keys: ['Mod', 'J'], what: 'Show or hide the terminal' },
      { keys: ['N'], what: 'Show or hide the node library' },
      { keys: ['?'], what: 'Show these shortcuts' },
    ],
  },
  {
    title: 'Canvas',
    keys: [
      { keys: ['Mod', 'Z'], what: 'Undo' },
      { keys: ['Mod', 'Shift', 'Z'], what: 'Redo' },
      { keys: ['Mod', 'A'], what: 'Select everything' },
      { keys: ['Mod', 'C'], what: 'Copy the selection' },
      { keys: ['Mod', 'V'], what: 'Paste' },
      { keys: ['Mod', 'D'], what: 'Duplicate the selection' },
      { keys: ['Delete'], what: 'Delete the selection or the selected link' },
      { keys: ['ArrowRight'], what: 'Move the node in focus; with Shift, five times farther' },
      { keys: ['Alt', 'ArrowRight'], what: 'Go to the nearest node that way' },
      { keys: ['PageDown'], what: 'Go to the next node or drawing; Page Up, the previous' },
      { keys: ['Home'], what: 'Go to the first node or drawing; End, the last' },
      { keys: ['L'], what: 'Link the node in focus from its first free port' },
      { keys: ['Enter'], what: 'Open the settings of the selected link' },
      { keys: ['Space'], what: 'Hold and drag to pan' },
      { keys: ['='], what: 'Zoom canvas in; - zooms out' },
      { keys: ['0'], what: 'Zoom canvas to 100%' },
      { keys: ['1'], what: 'Fit the topology in view' },
      { keys: ['Esc'], what: 'Clear the selection' },
    ],
  },
  {
    title: 'Drawings',
    keys: [
      ...TOOLS.map((t) => ({ keys: [t.key], what: `${t.label} tool` })),
      { keys: [']'], what: 'Bring the drawing forward; [ sends it back' },
      { keys: ['F2'], what: 'Edit the text of the drawing' },
    ],
  },
  {
    title: 'Terminal',
    keys: [{ keys: ['Mod', 'F'], what: 'Search the log' }],
  },
];

/** The keyboard shortcuts of the editor, by where they work. */
export function ShortcutsDialog({ onClose }: { onClose: () => void }) {
  return (
    <Dialog
      open
      size="md"
      title="Keyboard shortcuts"
      onClose={onClose}
      footer={(requestClose) => <Button label="Done" onClick={requestClose} autoFocus />}
    >
      <div className="sc-dlg__stack">
        {SHORTCUTS.map((g) => (
          <section key={g.title} aria-label={g.title}>
            <h3 className="sc-dlg__sub">{g.title}</h3>
            <dl className="sc-dlg__keys">
              {g.keys.map((k) => (
                <div key={k.what} className="sc-dlg__key">
                  <dt>
                    <Kbd keys={k.keys} />
                  </dt>
                  <dd>{k.what}</dd>
                </div>
              ))}
            </dl>
          </section>
        ))}
      </div>
    </Dialog>
  );
}
