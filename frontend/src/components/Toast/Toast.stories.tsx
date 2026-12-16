import type { Meta, StoryObj } from '@storybook/react';
import { LogIcon, UndoIcon } from '../../icons';
import { Button } from '../Button';
import { useToast, ToastProvider } from './ToastProvider';

/** Buttons that raise each kind of toast. */
function Triggers() {
  const toast = useToast();
  return (
    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 'var(--space-3)' }}>
      <Button
        label="Save"
        onClick={() => {
          toast({ tone: 'success', text: 'Saved plc-1.' });
        }}
      />
      <Button
        label="Delete links"
        onClick={() => {
          toast({
            text: 'Deleted 3 links.',
            action: { label: 'Undo', icon: UndoIcon, onClick: () => undefined },
          });
        }}
      />
      <Button
        label="Fail a deploy"
        onClick={() => {
          toast({
            tone: 'danger',
            text: 'Deploy of dam-testbed failed.',
            detail: 'plc-3: image openplc:3.2 not found. Build it, then deploy again.',
            action: { label: 'Show log', icon: LogIcon, onClick: () => undefined },
          });
        }}
      />
    </div>
  );
}

const meta = {
  title: 'Feedback/Toast',
  component: ToastProvider,
  args: { children: <Triggers /> },
  argTypes: { children: { control: false } },
  parameters: { ownToasts: true },
} satisfies Meta<typeof ToastProvider>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Confirmations leave after 6 seconds; errors and toasts with an action stay. */
export const Live: Story = {};
/** The user's setting: every toast stays until closed. */
export const KeepAll: Story = { args: { keepAll: true } };
