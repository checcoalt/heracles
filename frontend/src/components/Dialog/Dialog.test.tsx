import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { Button } from '../Button';
import { Dialog } from './Dialog';

function renderDialog(props: { dirty?: boolean; busy?: boolean; onClose?: () => void }) {
  return render(
    <Dialog
      open
      title="Edit plc-1"
      onClose={props.onClose ?? (() => undefined)}
      dirty={props.dirty ?? false}
      busy={props.busy ?? false}
      footer={<Button label="Save node" />}
    >
      <input aria-label="Address" />
    </Dialog>,
  );
}

/** A page that mounts the dialog only while it is open, as many screens do. */
function Unmounting() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        onClick={() => {
          setOpen(true);
        }}
      >
        Delete
      </button>
      {open && (
        <Dialog
          open
          title="Delete plc-1?"
          onClose={() => {
            setOpen(false);
          }}
          footer={<Button label="Keep" />}
        >
          <input aria-label="Confirm" />
        </Dialog>
      )}
    </>
  );
}

describe('Dialog', () => {
  it('returns focus to its opener when the page unmounts it', async () => {
    render(<Unmounting />);
    const trigger = screen.getByRole('button', { name: 'Delete' });
    trigger.focus();
    await userEvent.click(trigger);
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Confirm' }));
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it('is named by its title and focuses the first field', () => {
    renderDialog({});
    expect(screen.getByRole('dialog', { name: 'Edit plc-1' })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Address' }));
  });

  it('closes on Esc when nothing changed', () => {
    const onClose = vi.fn();
    renderDialog({ onClose });
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('closes on a press of its backdrop, not on a selection dragged out nor a dismissed file chooser', () => {
    const onClose = vi.fn();
    renderDialog({ onClose });
    const dialog = screen.getByRole('dialog');
    const field = screen.getByRole('textbox', { name: 'Address' });
    fireEvent.pointerDown(field);
    fireEvent.click(dialog);
    fireEvent(field, new Event('cancel', { bubbles: true, cancelable: true }));
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.pointerDown(dialog);
    fireEvent.click(dialog);
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('asks before discarding changes, inside the same dialog', async () => {
    const onClose = vi.fn();
    renderDialog({ dirty: true, onClose });
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('alert').textContent).toContain('Discard your changes?');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Keep editing' }));
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('refuses to close while busy', async () => {
    const onClose = vi.fn();
    renderDialog({ busy: true, onClose });
    await userEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(onClose).not.toHaveBeenCalled();
  });

  it('offers Save and close in the guard when the consumer can save', async () => {
    const onSave = vi.fn();
    render(
      <Dialog
        open
        title="Edit plc-1"
        onClose={() => undefined}
        dirty
        dirtyName="plc-1"
        onSaveAndClose={onSave}
        footer={<Button label="Save node" />}
      >
        <input aria-label="Address" />
      </Dialog>,
    );
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
    expect(screen.getByText('Save your changes to plc-1 before closing?')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Save and close' }));
    expect(onSave).toHaveBeenCalledOnce();
  });

  it('takes a node as its title and is named by it', () => {
    render(
      <Dialog
        open
        title={
          <>
            <span>program.st</span> <span>edited</span>
          </>
        }
        onClose={() => undefined}
        footer={null}
      >
        <p>Body</p>
      </Dialog>,
    );
    expect(screen.getByRole('dialog', { name: 'program.st edited' })).toBeTruthy();
  });

  it('reports a close made by the browser, and asks first when there are changes', () => {
    const onClose = vi.fn();
    const { rerender } = render(
      <Dialog open title="Edit plc-1" onClose={onClose} footer={null}>
        <input aria-label="Address" />
      </Dialog>,
    );
    fireEvent(screen.getByRole('dialog'), new Event('close'));
    expect(onClose).toHaveBeenCalledOnce();
    rerender(
      <Dialog open title="Edit plc-1" onClose={onClose} dirty footer={null}>
        <input aria-label="Address" />
      </Dialog>,
    );
    fireEvent(screen.getByRole('dialog', { hidden: true }), new Event('close'));
    expect(onClose).toHaveBeenCalledOnce();
    expect(screen.getByText('Discard your changes?')).toBeTruthy();
  });
});
