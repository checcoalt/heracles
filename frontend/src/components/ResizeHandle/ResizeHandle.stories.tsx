import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { ResizeHandle } from './ResizeHandle';

/** A side panel and a main area, the handle between them, the width kept in state. */
function SidePanel({ side }: { side: 'start' | 'end' }) {
  const [width, setWidth] = useState(256);
  const panel = (
    <aside
      id={`panel-${side}`}
      style={{ width, flex: 'none', padding: 'var(--space-3)', background: 'var(--bg-surface)' }}
    >
      Node library, {width} px
    </aside>
  );
  const handle = (
    <ResizeHandle
      label="Resize the node library"
      controls={`panel-${side}`}
      axis="x"
      grow={side === 'start' ? 1 : -1}
      size={width}
      min={200}
      max={480}
      initial={256}
      onChange={setWidth}
    />
  );
  return (
    <div
      style={{
        display: 'flex',
        height: '16rem',
        border: 'var(--size-border-thin) solid var(--border-divider)',
      }}
    >
      {side === 'start' && panel}
      {side === 'start' && handle}
      <div style={{ flex: 1, padding: 'var(--space-3)' }}>Canvas</div>
      {side === 'end' && handle}
      {side === 'end' && panel}
    </div>
  );
}

/** A dock under the main area: dragging up makes it taller. */
function BottomDock() {
  const [height, setHeight] = useState(160);
  return (
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        height: '24rem',
        border: 'var(--size-border-thin) solid var(--border-divider)',
      }}
    >
      <div style={{ flex: 1, padding: 'var(--space-3)' }}>Canvas</div>
      <ResizeHandle
        label="Resize the terminal"
        controls="dock"
        axis="y"
        grow={-1}
        size={height}
        min={96}
        max={320}
        initial={160}
        onChange={setHeight}
      />
      <div
        id="dock"
        style={{ height, flex: 'none', padding: 'var(--space-3)', background: 'var(--bg-surface)' }}
      >
        Terminal, {height} px
      </div>
    </div>
  );
}

const meta = {
  title: 'Layout/ResizeHandle',
  component: ResizeHandle,
  args: {
    label: 'Resize',
    controls: 'x',
    axis: 'x',
    grow: 1,
    size: 0,
    min: 0,
    max: 0,
    initial: 0,
    onChange: () => undefined,
  },
} satisfies Meta<typeof ResizeHandle>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A panel on the left: drag the edge, or focus it and use the arrow keys. */
export const StartPanel: Story = { render: () => <SidePanel side="start" /> };
/** A panel on the right: moving left makes it wider. */
export const EndPanel: Story = { render: () => <SidePanel side="end" /> };
/** A dock at the bottom: moving up makes it taller. */
export const Dock: Story = { render: () => <BottomDock /> };
