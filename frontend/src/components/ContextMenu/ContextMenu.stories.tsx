import type { Meta, StoryObj } from '@storybook/react';
import { useState, type KeyboardEvent, type MouseEvent } from 'react';
import { CopyIcon, SettingsIcon, TrashIcon } from '../../icons';
import type { MenuEntry } from '../Menu';
import { isContextMenuKey, useContextMenu, type ContextMenuSpec } from './ContextMenu';

/** A small canvas with a node, a link and the background, each with its own context menu. */
function Canvas() {
  const ctx = useContextMenu();
  const [last, setLast] = useState('Nothing chosen yet.');
  const pick = (what: string) => () => {
    setLast(what);
  };
  /** Opens a target's menu at the pointer, or at its bottom-left from the keyboard. */
  const target = (spec: () => ContextMenuSpec) => ({
    onContextMenu: (e: MouseEvent<HTMLElement>) => {
      e.preventDefault();
      e.stopPropagation();
      ctx.openAt(spec(), { x: e.clientX, y: e.clientY }, e.currentTarget);
    },
    onKeyDown: (e: KeyboardEvent<HTMLElement>) => {
      if (!isContextMenuKey(e)) return;
      e.preventDefault();
      e.stopPropagation();
      const r = e.currentTarget.getBoundingClientRect();
      ctx.openAt(spec(), { x: r.left, y: r.bottom }, e.currentTarget);
    },
  });
  const nodeEntries: MenuEntry[] = [
    {
      kind: 'item',
      label: 'Configure',
      icon: SettingsIcon,
      shortcut: 'Enter',
      onSelect: pick('Configure plc-1'),
    },
    { kind: 'item', label: 'Duplicate', shortcut: 'Ctrl+D', onSelect: pick('Duplicate plc-1') },
    { kind: 'item', label: 'Copy', icon: CopyIcon, shortcut: 'Ctrl+C', onSelect: pick('Copy plc-1') },
    {
      kind: 'item',
      label: 'Logs',
      disabledReason: 'Deploy the scenario to read its logs.',
      onSelect: pick('Logs'),
    },
    { kind: 'separator' },
    {
      kind: 'item',
      label: 'Delete',
      icon: TrashIcon,
      shortcut: 'Del',
      danger: true,
      onSelect: pick('Delete plc-1'),
    },
  ];
  const box = {
    padding: 'var(--space-3)',
    border: 'var(--size-border-thin) solid var(--border-divider)',
    borderRadius: 'var(--radius-md)',
    background: 'var(--bg-surface)',
  };
  return (
    <div>
      <div
        role="group"
        aria-label="Canvas"
        tabIndex={0}
        style={{
          ...box,
          background: 'var(--bg-canvas)',
          display: 'flex',
          gap: 'var(--space-6)',
          minHeight: '14rem',
        }}
        {...target(() => ({
          label: 'Canvas actions',
          entries: [
            { kind: 'item', label: 'Paste here', shortcut: 'Ctrl+V', onSelect: pick('Paste') },
            { kind: 'item', label: 'Add node here', shortcut: 'N', onSelect: pick('Add node') },
            { kind: 'item', label: 'Select all', shortcut: 'Ctrl+A', onSelect: pick('Select all') },
            { kind: 'item', label: 'Fit', shortcut: 'Ctrl+1', onSelect: pick('Fit') },
          ],
        }))}
      >
        <button
          type="button"
          style={{ ...box, height: 'fit-content', color: 'var(--text-primary)', font: 'inherit' }}
          {...target(() => ({ label: 'Actions for plc-1', entries: nodeEntries }))}
        >
          plc-1
        </button>
        <button
          type="button"
          style={{ ...box, height: 'fit-content', color: 'var(--text-primary)', font: 'inherit' }}
          {...target(() => ({
            label: 'Actions for the link from plc-1 to sw-1',
            title: 'Ethernet, plc-1 eth1 to sw-1 eth2',
            entries: [
              {
                kind: 'item',
                label: 'Delete link',
                icon: TrashIcon,
                danger: true,
                onSelect: pick('Delete link'),
              },
            ],
          }))}
        >
          Link plc-1 to sw-1
        </button>
      </div>
      <p role="status">{last}</p>
      {ctx.menu}
    </div>
  );
}

const meta = {
  title: 'Overlays/ContextMenu',
  component: Canvas,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Canvas>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Right click a target, or focus it and press the Menu key or Shift+F10. */
export const Default: Story = {};
