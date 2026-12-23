import { Button, Dialog } from '../../components';
import { count } from '../../format/plural';

export interface LeaveDialogProps {
  open: boolean;
  /** How many changes are not saved, when the page counts them. */
  changes?: number;
  /** What the changes belong to, as the sentence names it: "DVWA", "the settings". */
  subject: string;
  onStay: () => void;
  /** Drops the changes and leaves. */
  onDiscard: () => void;
  /** Saves and leaves; without it the dialog offers only to stay or to discard. */
  onSave?: () => void;
  /** The save is running. */
  busy?: boolean;
}

/** Asks before leaving a page with unsaved changes, in the same words on every page. */
export function LeaveDialog({
  open,
  changes,
  subject,
  onStay,
  onDiscard,
  onSave,
  busy = false,
}: LeaveDialogProps) {
  return (
    <Dialog
      open={open}
      onClose={onStay}
      title="Leave without saving?"
      size="sm"
      busy={busy}
      footer={
        <>
          <Button label="Keep editing" data-autofocus onClick={onStay} />
          <Button label="Discard changes" variant="danger" onClick={onDiscard} />
          {onSave && <Button label="Save and leave" variant="primary" busy={busy} onClick={onSave} />}
        </>
      }
    >
      <p>
        {changes === undefined ? 'Your last changes' : count(changes, 'change')} to {subject}{' '}
        {changes === 1 ? 'is' : 'are'} not saved.
      </p>
    </Dialog>
  );
}
