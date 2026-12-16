import { useState } from 'react';
import { Banner, Button, Dialog, focusFirstError, IconPicker, Textarea } from '../../../components';
import { useNameAndId } from './identity';
import { errorMessage } from '../../../format/errorMessage';
import { NameAndIdFields } from './NameAndIdFields';

export interface NewScenarioDialogProps {
  open: boolean;
  onClose: () => void;
  /** Ids already in use. */
  taken: ReadonlySet<string>;
  /** Creates the scenario; a rejection is shown in the dialog, which stays open. */
  onCreated: (s: { id: string; name: string; description: string; icon: string }) => Promise<void>;
}

/**
 * New scenario: name, id (suggested by the name, fixed once created), description and icon. It
 * always starts empty; a tutorial's "Try it yourself" creates from a template without this dialog.
 * The server's refusal shows as a banner at the top.
 */
export function NewScenarioDialog({ open, onClose, taken, onCreated }: NewScenarioDialogProps) {
  const ident = useNameAndId(taken);
  const [description, setDescription] = useState('');
  const [icon, setIcon] = useState('');
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const dirty = ident.name !== '' || description !== '' || icon !== '';

  const submit = async () => {
    setFailure(undefined);
    if (!ident.validate()) {
      focusFirstError();
      return;
    }
    setBusy(true);
    setFailure(undefined);
    try {
      await onCreated({ id: ident.id, name: ident.name.trim(), description, icon });
    } catch (e) {
      setFailure(errorMessage(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="New scenario"
      dirty={dirty}
      busy={busy}
      busyNote="Creating the scenario."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          <Button label="Create scenario" variant="primary" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not create ${ident.id}`} live>
          {failure}
        </Banner>
      )}
      <NameAndIdFields
        ident={ident}
        namePlaceholder="Water treatment, stage 2"
        idHint="The scenario's folder name. It cannot change after creation."
      />
      <Textarea
        label="Description"
        optional
        value={description}
        limit={280}
        hint="What the scenario models and what it is for."
        onChange={(e) => {
          setDescription(e.target.value);
        }}
      />
      <IconPicker label="Icon" value={icon} onChange={setIcon} />
    </Dialog>
  );
}
