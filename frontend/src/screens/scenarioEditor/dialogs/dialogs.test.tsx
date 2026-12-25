import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { SAMPLE_MODEL } from '../canvas/sampleModel';
import { clock, contentWords } from './canvasCounts';
import {
  ClearCanvasDialog,
  DownloadLogsDialog,
  ResetNodeDialog,
  ShortcutsDialog,
  SvgDialog,
} from './OtherDialogs';
import { RestoreDialog, SnapshotDialog } from './SnapshotDialogs';
import { newestFirst, nextSnapshotName, snapshotNameError, type Snapshot } from './snapshots';
import { PLANT } from '../topology/sampleTopology';
import { canvasSvg } from './svgExport';

const SNAPS: Snapshot[] = [
  { name: 'clean-install', taken: new Date(2026, 11, 13, 17, 40), sizeBytes: 1_100_000_000 },
  { name: 'before-attack', taken: new Date(2026, 11, 14, 10, 12), sizeBytes: 1_400_000_000 },
];

describe('snapshot names', () => {
  it('refuses what QEMU would refuse or misread', () => {
    expect(snapshotNameError('before-attack')).toBeUndefined();
    expect(snapshotNameError('')).toBe('Enter a name.');
    expect(snapshotNameError('12')).toMatch(/snapshot id/);
    expect(snapshotNameError('"x')).toMatch(/letters, digits/);
    expect(snapshotNameError('a b')).toMatch(/letters, digits/);
  });

  it('picks a free default name and sorts the newest first', () => {
    expect(nextSnapshotName([{ ...SNAPS[0], name: 'snapshot-1' } as Snapshot])).toBe('snapshot-2');
    expect(newestFirst(SNAPS).map((s) => s.name)).toEqual(['before-attack', 'clean-install']);
  });
});

describe('counts', () => {
  it('words what the canvas holds and formats a clock', () => {
    expect(contentWords({ nodes: [], links: [], buses: [], drawings: [] })).toBe('nothing');
    expect(contentWords(SAMPLE_MODEL)).toMatch(/^\d+ nodes, \d+ links and \d+ drawings$/);
    expect(clock(42)).toBe('00:42');
    expect(clock(725)).toBe('12:05');
  });
});

describe('canvasSvg', () => {
  it('draws every node and link with the given colors', () => {
    const svg = canvasSvg(SAMPLE_MODEL, { drawings: true }, (t) => `var(--${t})`);
    expect(svg.startsWith('<svg xmlns="http://www.w3.org/2000/svg"')).toBe(true);
    for (const n of SAMPLE_MODEL.nodes) expect(svg).toContain(`>${n.node.name}</text>`);
    expect(svg).toContain('stroke="var(--canvas-ethernet)"');
    expect(svg).toContain('fill="var(--bg-canvas)"');
  });

  it('draws the signal wires, and the pictures it is given', () => {
    const image = {
      id: 'i',
      kind: 'image',
      color: 'neutral',
      alt: '',
      x: 0,
      y: 0,
      width: 80,
      height: 40,
    } as const;
    const model = {
      ...SAMPLE_MODEL,
      nodes: [...SAMPLE_MODEL.nodes, { node: PLANT, x: 20, y: 700 }],
      drawings: [
        { ...image, path: 'a.png' },
        { ...image, path: 'lost.png' },
      ],
    };
    const pictures = { 'a.png': 'data:image/png;base64,AA==' };
    const svg = canvasSvg(model, { drawings: true, pictures }, (t) => `var(--${t})`);
    // One wire each way between the plant and the PLC.
    expect(svg.match(/stroke-dasharray="1 4"/g)).toHaveLength(2);
    expect(svg.match(/<image href="[^"]*"/g)).toEqual(['<image href="data:image/png;base64,AA=="']);
  });

  it('leaves the drawings out when asked, and escapes text', () => {
    const model = {
      ...SAMPLE_MODEL,
      nodes: SAMPLE_MODEL.nodes.map((n, i) => (i === 0 ? { ...n, node: { ...n.node, type: 'A & <B>' } } : n)),
    };
    const svg = canvasSvg(model, { drawings: false }, () => '#000');
    expect(svg).toContain('A &amp; &lt;B&gt;');
    expect(svg).not.toContain('<marker');
  });
});

describe('SnapshotDialog', () => {
  it('takes a snapshot, warning about an existing name', async () => {
    const user = userEvent.setup();
    const onTake = vi.fn(() => Promise.resolve());
    const onClose = vi.fn();
    render(<SnapshotDialog node="hmi-1" snapshots={SNAPS} onTake={onTake} onClose={onClose} />);
    const name = screen.getByRole('textbox', { name: 'Name', hidden: true });
    await user.clear(name);
    await user.type(name, 'before-attack');
    expect(screen.getByText('Replaces the snapshot with the same name.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Take snapshot', hidden: true }));
    expect(onTake).toHaveBeenCalledWith('before-attack');
    expect(onClose).toHaveBeenCalled();
  });

  it('proposes a free name once the list arrives', () => {
    const props = { node: 'hmi-1', onTake: () => Promise.resolve(), onClose: () => undefined };
    const { rerender } = render(<SnapshotDialog {...props} snapshots={undefined} />);
    const first = { name: 'snapshot-1', taken: new Date(0), sizeBytes: 1 };
    rerender(<SnapshotDialog {...props} snapshots={[first]} />);
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Name', hidden: true }).value).toBe(
      'snapshot-2',
    );
  });

  it('shows the backend refusal under the name', async () => {
    const user = userEvent.setup();
    render(
      <SnapshotDialog
        node="hmi-1"
        snapshots={[]}
        onTake={() => Promise.reject(new Error('the VM is not running'))}
        onClose={() => undefined}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Take snapshot', hidden: true }));
    expect(await screen.findByText('the VM is not running')).toBeTruthy();
  });
});

describe('RestoreDialog', () => {
  it('restores the latest snapshot by default', async () => {
    const user = userEvent.setup();
    const onRestore = vi.fn(() => Promise.resolve());
    render(
      <RestoreDialog
        node="hmi-1"
        snapshots={SNAPS}
        onRestore={onRestore}
        onTakeSnapshot={() => undefined}
        onClose={() => undefined}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Restore', hidden: true }));
    expect(onRestore).toHaveBeenCalledWith('before-attack');
  });

  it('offers Take snapshot when there is none', async () => {
    const user = userEvent.setup();
    const onTake = vi.fn();
    render(
      <RestoreDialog
        node="hmi-1"
        snapshots={[]}
        onRestore={() => Promise.resolve()}
        onTakeSnapshot={onTake}
        onClose={() => undefined}
      />,
    );
    expect(screen.getByText('No snapshots yet')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Take snapshot', hidden: true }));
    expect(onTake).toHaveBeenCalled();
  });
});

describe('the other dialogs', () => {
  it('downloads the last lines of a log', async () => {
    const user = userEvent.setup();
    const onDownload = vi.fn();
    render(<DownloadLogsDialog node="plc-1" onDownload={onDownload} onClose={() => undefined} />);
    await user.click(screen.getByRole('radio', { name: 'Last 1,000 lines', hidden: true }));
    await user.click(screen.getByRole('button', { name: 'Download', hidden: true }));
    expect(onDownload).toHaveBeenCalledWith(1000);
  });

  it('saves the SVG with the choices made', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(<SvgDialog onSave={onSave} onClose={() => undefined} />);
    await user.click(screen.getByRole('radio', { name: /As on screen/, hidden: true }));
    await user.click(screen.getByRole('checkbox', { name: 'Include drawings', hidden: true }));
    await user.click(screen.getByRole('button', { name: 'Save SVG', hidden: true }));
    expect(onSave).toHaveBeenCalledWith({ scope: 'all', colors: 'screen', drawings: false });
  });

  it('says what resetting a node erases, and resets it only once confirmed', async () => {
    const user = userEvent.setup();
    const onReset = vi.fn();
    render(<ResetNodeDialog node="plc-1" onReset={onReset} onClose={() => undefined} />);
    expect(screen.getByRole('dialog', { name: 'Reset plc-1?' })).toBeTruthy();
    expect(screen.getByText(/What it wrote is erased/)).toBeTruthy();
    expect(onReset).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Reset node', hidden: true }));
    expect(onReset).toHaveBeenCalled();
  });

  it('says what clearing removes', async () => {
    const user = userEvent.setup();
    const onClear = vi.fn();
    render(
      <ClearCanvasDialog scenario="swat-s1" what="3 nodes" onClear={onClear} onClose={() => undefined} />,
    );
    expect(screen.getByText('Removes 3 nodes. Undo brings them back.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear canvas', hidden: true }));
    expect(onClear).toHaveBeenCalled();
  });
});

describe('ShortcutsDialog', () => {
  it('lists the keys by where they work, the drawing tools included', async () => {
    const onClose = vi.fn();
    render(<ShortcutsDialog onClose={onClose} />);
    const dialog = screen.getByRole('dialog', { name: 'Keyboard shortcuts' });
    for (const group of ['Editor', 'Canvas', 'Drawings', 'Terminal'])
      expect(within(dialog).getByRole('region', { name: group })).toBeTruthy();
    expect(within(dialog).getByText('Show or hide the terminal')).toBeTruthy();
    expect(within(dialog).getByText('Area tool')).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Done' }));
    expect(onClose).toHaveBeenCalled();
  });
});
