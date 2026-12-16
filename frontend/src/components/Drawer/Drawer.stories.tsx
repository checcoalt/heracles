import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { EditIcon } from '../../icons';
import { Button } from '../Button';
import { StatusBadge } from '../StatusBadge';
import { Drawer, Pane } from './Drawer';

/** A button that opens the drawer, which starts open. */
function Demo({ dirty = false }: { dirty?: boolean }) {
  const [open, setOpen] = useState(true);
  return (
    <>
      <Button
        label="Edit plc-1"
        icon={EditIcon}
        onClick={() => {
          setOpen(true);
        }}
      />
      <Drawer
        open={open}
        onClose={() => {
          setOpen(false);
        }}
        title="plc-1"
        meta={
          <>
            <StatusBadge status="running" plain />
            <span>OpenPLC 3.1</span>
          </>
        }
        dirty={dirty}
        dirtyName="plc-1"
        footer={(close) => (
          <>
            <Button label="Cancel" onClick={close} />
            <Button label="Save" variant="primary" />
          </>
        )}
      >
        <p>eth0 on control-net, 10.0.1.10/24.</p>
      </Drawer>
    </>
  );
}

const meta = {
  title: 'Overlays/Drawer',
  component: Demo,
} satisfies Meta<typeof Demo>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Open: Story = {};
export const WithChanges: Story = { args: { dirty: true } };
/** On wide windows the same content can sit beside the page. */
export const AsPane: Story = {
  render: () => (
    <div style={{ display: 'flex', justifyContent: 'space-between', minHeight: '16rem' }}>
      <p>The list stays usable.</p>
      <Pane title="plc-1" meta={<StatusBadge status="running" plain />} onClose={() => undefined}>
        <p>eth0 on control-net, 10.0.1.10/24.</p>
      </Pane>
    </div>
  ),
};
/** A narrow Pane against the start edge, such as a library of node types beside a canvas. */
export const NarrowPaneAtStart: Story = {
  render: () => (
    <div style={{ display: 'flex', minHeight: '16rem' }}>
      <Pane title="Node library" side="start" size="narrow" onClose={() => undefined}>
        <p>OpenPLC, Modbus PLC, Router.</p>
      </Pane>
      <p>The canvas stays usable.</p>
    </div>
  ),
};
