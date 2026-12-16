import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { Button } from '../Button';
import { TextField } from '../TextField';
import { Dialog } from './Dialog';

const meta = {
  title: 'Overlays/Dialog',
  component: Dialog,
  args: {
    open: true,
    title: 'Delete dam-testbed?',
    size: 'sm',
    onClose: () => undefined,
    footer: null,
    children: null,
  },
  argTypes: { footer: { control: false }, children: { control: false } },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof Dialog>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A confirmation: focus starts on Cancel, the destructive action is last. */
export const Confirm: Story = {
  render: function Render(args) {
    const [open, setOpen] = useState(true);
    return (
      <>
        <Button
          label="Open"
          onClick={() => {
            setOpen(true);
          }}
        />
        <Dialog
          {...args}
          open={open}
          onClose={() => {
            setOpen(false);
          }}
          footer={
            <>
              <Button
                label="Cancel"
                variant="ghost"
                data-autofocus
                onClick={() => {
                  setOpen(false);
                }}
              />
              <Button
                label="Delete scenario"
                variant="danger"
                onClick={() => {
                  setOpen(false);
                }}
              />
            </>
          }
        >
          <p>The scenario, its 36 nodes and its captures are deleted. This cannot be undone.</p>
        </Dialog>
      </>
    );
  },
};

/** A form with unsaved changes: closing shows the guard. */
export const Dirty: Story = {
  args: { title: 'Edit plc-1', size: 'md' },
  render: function Render(args) {
    const [open, setOpen] = useState(true);
    const [value, setValue] = useState('10.0.1.20');
    return (
      <>
        <Button
          label="Open"
          onClick={() => {
            setOpen(true);
          }}
        />
        <Dialog
          {...args}
          open={open}
          dirty={value !== '10.0.1.10'}
          dirtyName="plc-1"
          onClose={() => {
            setOpen(false);
          }}
          footer={(close) => (
            <>
              <Button label="Cancel" variant="ghost" onClick={close} />
              <Button
                label="Save node"
                variant="primary"
                onClick={() => {
                  setOpen(false);
                }}
              />
            </>
          )}
        >
          <TextField
            label="Address of eth0"
            mono
            value={value}
            onChange={(e) => {
              setValue(e.target.value);
            }}
          />
        </Dialog>
      </>
    );
  },
};

/**
 * Unsaved changes with a save path: closing offers Save and close as the main action of the guard;
 * the dialog saves (busy) and closes.
 */
export const SaveAndClose: Story = {
  args: { title: 'Edit plc-1', size: 'md' },
  render: function Render(args) {
    const [open, setOpen] = useState(true);
    const [value, setValue] = useState('10.0.1.20');
    const [saving, setSaving] = useState(false);
    const save = () => {
      setSaving(true);
      window.setTimeout(() => {
        setSaving(false);
        setOpen(false);
      }, 800);
    };
    return (
      <>
        <Button
          label="Open"
          onClick={() => {
            setOpen(true);
          }}
        />
        <Dialog
          {...args}
          open={open}
          dirty={value !== '10.0.1.10'}
          dirtyName="plc-1"
          busy={saving}
          busyNote="Saving plc-1."
          onSaveAndClose={save}
          onClose={() => {
            setOpen(false);
          }}
          footer={(close) => (
            <>
              <Button label="Cancel" variant="ghost" onClick={close} />
              <Button label="Save node" variant="primary" busy={saving} onClick={save} />
            </>
          )}
        >
          <TextField
            label="Address of eth0"
            mono
            value={value}
            onChange={(e) => {
              setValue(e.target.value);
            }}
          />
        </Dialog>
      </>
    );
  },
};

/** A title that carries a mark: a file name with its unsaved-changes dot. */
export const RichTitle: Story = {
  args: {
    size: 'md',
    title: (
      <>
        <span style={{ fontFamily: 'var(--type-data-family)' }}>src/files/plc/program.st</span>
        <span
          aria-label="unsaved changes"
          style={{ color: 'var(--accent-fg)', marginLeft: 'var(--space-2)' }}
        >
          *
        </span>
      </>
    ),
    footer: <Button label="Close" />,
    children: <p>The editor body.</p>,
  },
};

/** Saving: Esc and the backdrop are refused, the note says what happens. */
export const Busy: Story = {
  args: {
    title: 'Edit plc-1',
    size: 'md',
    busy: true,
    busyNote: 'Saving. The dialog closes when the node is saved.',
  },
  render: (args) => (
    <Dialog
      {...args}
      footer={
        <>
          <Button label="Cancel" variant="ghost" />
          <Button label="Save node" variant="primary" busy />
        </>
      }
    >
      <TextField label="Address of eth0" mono defaultValue="10.0.1.20" />
    </Dialog>
  ),
};

/** Long content: only the body scrolls; title and buttons stay. */
export const LongContent: Story = {
  args: { title: 'Import report', size: 'lg' },
  render: (args) => (
    <Dialog {...args} footer={<Button label="Close" variant="primary" />}>
      {Array.from({ length: 30 }, (_, i) => (
        <p key={i}>{`node-${String(i + 1)}: imported with its interfaces, signals and settings.`}</p>
      ))}
    </Dialog>
  ),
};
