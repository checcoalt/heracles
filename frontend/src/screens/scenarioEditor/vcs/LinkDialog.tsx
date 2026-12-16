import { useState } from 'react';
import { Banner, Button, Dialog } from '../../../components';
import {
  GitHubRepositoryFields,
  LocalRepositoryFields,
} from '../../../features/scenarios/dialogs/RepositoryFields';
import type {
  LocalSource,
  RemoteSource,
  RepositoryBrowse,
} from '../../../features/scenarios/dialogs/repositories';
import { errorMessage } from '../../../format/errorMessage';

export type LinkDialogProps = {
  browse: RepositoryBrowse;
  onCancel: () => void;
  /** Called once the link succeeded. */
  onLinked: () => void;
} & (
  | { to: 'local'; onLink: (source: LocalSource) => Promise<void> | void }
  | { to: 'github'; onLink: (source: RemoteSource) => Promise<void> | void }
);

/**
 * Links the scenario to a repository: a local one on the backend's machine, or one on GitHub.
 * The folder must hold these very sources, or none: anything else is refused and nothing changes.
 */
export function LinkDialog(props: LinkDialogProps) {
  const { browse, onCancel, onLinked } = props;
  const [local, setLocal] = useState<LocalSource>();
  const [remote, setRemote] = useState<RemoteSource>();
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string>();
  const ready = props.to === 'local' ? local !== undefined : remote !== undefined;

  const link = async () => {
    setBusy(true);
    setRefusal(undefined);
    try {
      if (props.to === 'local' && local) await props.onLink(local);
      if (props.to === 'github' && remote) await props.onLink(remote);
      onLinked();
    } catch (e) {
      setRefusal(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open
      title={props.to === 'local' ? 'Link to a local repository' : 'Link to GitHub'}
      busy={busy}
      busyNote="Copying the branch's history."
      onClose={onCancel}
      footer={(close) => (
        <>
          <Button label="Cancel" onClick={close} />
          <Button
            label="Link"
            variant="primary"
            busy={busy}
            {...(ready ? {} : { disabledReason: 'Find the repository and pick a folder first.' })}
            onClick={() => void link()}
          />
        </>
      )}
    >
      <p>
        The branch&apos;s history is copied into the scenario. The folder must hold these same sources, or
        nothing yet: then your first commit adds them.
      </p>
      {refusal && (
        <Banner tone="danger" live title="The scenario was not linked.">
          {refusal}
        </Banner>
      )}
      {props.to === 'local' ? (
        <LocalRepositoryFields mode="link" browse={browse} onChange={setLocal} />
      ) : (
        <GitHubRepositoryFields mode="link" browse={browse} onChange={setRemote} />
      )}
    </Dialog>
  );
}
