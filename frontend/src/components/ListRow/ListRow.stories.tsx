import type { Meta, StoryObj } from '@storybook/react';
import { CpuIcon, DeployIcon } from '../../icons';
import { Button } from '../Button';
import { Menu } from '../Menu';
import { StatusBadge } from '../StatusBadge';
import { List, ListRow, ListRowSkeleton, type ListRowProps } from './ListRow';

const ROW: ListRowProps = {
  title: 'Modbus lab',
  href: '#modbus-lab',
  icon: CpuIcon,
  meta: 'modbus-lab',
  description: 'One PLC, one HMI and a Modbus TCP fuzzer.',
  data: '5 nodes, 4 links',
  status: <StatusBadge status="stopped" collapsible />,
  time: '3 days ago',
  actions: (
    <>
      <Button label="Deploy" icon={DeployIcon} size="sm" />
      <Menu
        label="Actions for Modbus lab"
        iconOnly
        variant="ghost"
        size="sm"
        entries={[{ kind: 'item', label: 'Deploy' }]}
      />
    </>
  ),
};

/** Three rows in a box of the given width. */
function Rows({ width, ...row }: ListRowProps & { width?: string }) {
  return (
    <div style={{ width: width ?? '100%' }}>
      <List label="Scenarios">
        <ListRow {...row} />
        <ListRow
          {...row}
          title="Long description"
          description={`${row.description ?? ''} ${row.description ?? ''} ${row.description ?? ''}`}
        />
        <ListRow
          {...row}
          title="Failed"
          detail="Router r2 did not start: port 179 is in use."
          detailTone="danger"
          status={<StatusBadge status="failed" collapsible />}
        />
        <ListRow
          {...row}
          title="Needs work"
          detail="VMware disk (vmdk) is not a format QEMU boots here. Convert it to qcow2."
          detailTone="warning"
        />
      </List>
    </div>
  );
}

const meta = {
  title: 'Data/ListRow',
  component: Rows,
  args: ROW,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Rows>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Wide: Story = {};

export const Medium: Story = { args: { width: '52rem' } };

export const Narrow: Story = { args: { width: '40rem' } };

export const Compact: Story = { args: { width: '24rem' } };

/** Shown only when loading takes longer than about a second. */
export const Loading: Story = {
  render: () => (
    <List label="Scenarios">
      <ListRowSkeleton />
      <ListRowSkeleton />
      <ListRowSkeleton />
    </List>
  ),
};
