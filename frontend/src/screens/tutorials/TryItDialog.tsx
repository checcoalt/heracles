import { useState } from 'react';
import { Banner, Button, Dialog, focusFirstError } from '../../components';
import { idFromName, useNameAndId } from '../../features/scenarios/dialogs/identity';
import { freeScenario } from './catalog';
import type { TutorialTemplate } from './types';
import { NameAndIdFields } from '../../features/scenarios/dialogs/NameAndIdFields';

export interface TryItDialogProps {
  open: boolean;
  onClose: () => void;
  template: TutorialTemplate;
  /** Ids already in use among the user's scenarios. */
  taken: ReadonlySet<string>;
  /** Creates the scenario from the template; rejects with the server's reason. */
  create: (s: { id: string; name: string; templateId: string }) => Promise<void>;
  /** The scenario exists: the page opens it. */
  onCreated: (id: string) => void;
}

/**
 * Try it yourself: a scenario from the chapter's template, under a name made free first
 * ("Closing the Loop 2" when the first copy exists). The id follows the name until edited, and
 * both are checked on blur and on submit.
 */
export function TryItDialog({ open, onClose, template, taken, create, onCreated }: TryItDialogProps) {
  // The id the name suggests, so the proposed name and id always agree.
  const free = freeScenario(template.name, idFromName(template.name), taken);
  const ident = useNameAndId(taken, free.name);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();

  const submit = async () => {
    setFailure(undefined);
    if (!ident.validate()) {
      focusFirstError();
      return;
    }
    setBusy(true);
    try {
      await create({ id: ident.id, name: ident.name.trim(), templateId: template.id });
      onCreated(ident.id);
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Try ${template.name}`}
      busy={busy}
      busyNote="Creating the scenario from the template."
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" onClick={close} />
          <Button label="Create and open" variant="primary" busy={busy} onClick={() => void submit()} />
        </>
      )}
    >
      {failure && (
        <Banner tone="danger" title={`Could not create ${ident.id}`} live>
          {failure}
        </Banner>
      )}
      <p>
        A new scenario with the chapter&apos;s {template.nodes} nodes opens in the editor. Your other
        scenarios are not touched.
      </p>
      <NameAndIdFields ident={ident} idHint="The scenario's folder name. It cannot change after creation." />
    </Dialog>
  );
}
